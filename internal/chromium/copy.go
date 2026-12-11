// Package chromium qualifies Chromium storage on independent private copies.
// A helper process is never given the source store path.
package chromium

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

//go:embed assets/*
var assets embed.FS

type Endpoints struct{ Node, LevelRuntime, ElectronRuntime, Temporary string }
type Receipt struct {
	BeforeSHA256        string
	ExpectedAfterSHA256 string
	Selected            int
	Records             int
	PrivateCopyVerified bool
}

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var idPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")
var levelFile = regexp.MustCompile("^(CURRENT|LOCK|LOG([.]old)?|MANIFEST-[0-9]+|[0-9]+[.](ldb|sst|log))$")
var errChanged = errors.New("chromium snapshot changed")
var errLayout = errors.New("chromium storage layout unqualified")

type member struct {
	Size   int64
	SHA256 string
}
type proof struct {
	member
	Device   uint64
	ID       string
	Modified int64
}

func directory(path string) (os.FileInfo, error) {
	item := hostfs.NewProbe().Inspect(path, "chromium", "dir")
	if item.Info == nil {
		return nil, errLayout
	}
	return item.Info, nil
}

// A newly created destination is optional. External hardlinks, redirected
// parents and names rebound during the read fail before a helper is started.
func ordinary(src, dst string, limit int64) (proof, error) {
	var p proof
	before := hostfs.NewProbe().Inspect(src, "chromium", "file").Info
	if before == nil || before.Size() > limit {
		return p, errLayout
	}
	identity, ok := hostfs.Identity(src, before)
	if !ok || identity.Links != 1 {
		return p, errLayout
	}
	in, e := os.Open(src)
	if e != nil {
		return p, e
	}
	defer in.Close()
	opened, e := in.Stat()
	if e != nil || !os.SameFile(before, opened) {
		return p, errChanged
	}
	hash := sha256.New()
	var out io.Writer = hash
	if dst != "" {
		if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
			return p, e
		}
		f, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return p, e
		}
		defer f.Close()
		out = io.MultiWriter(hash, f)
	}
	count, e := io.Copy(out, io.LimitReader(in, before.Size()+1))
	if e != nil || count != before.Size() {
		return p, errChanged
	}
	after := hostfs.NewProbe().Inspect(src, "chromium", "file").Info
	if after == nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || after.Size() != count {
		return p, errChanged
	}
	final, ok := hostfs.Identity(src, after)
	if !ok || identity != final {
		return p, errChanged
	}
	return proof{member{count, hex.EncodeToString(hash.Sum(nil))}, identity.Device, identity.File, before.ModTime().UnixNano()}, nil
}

type family struct {
	RootDevice uint64
	RootFile   string
	Files      map[string]proof
}

func snapshot(src, dest string) (family, error) {
	var result family
	root, e := directory(src)
	if e != nil {
		return result, e
	}
	id, ok := hostfs.Identity(src, root)
	if !ok {
		return result, errLayout
	}
	result = family{id.Device, id.File, map[string]proof{}}
	probe := hostfs.NewProbe()
	list := probe.Children(src, "chromium", 4096)
	if len(probe.Issues) > 0 {
		return result, errLayout
	}
	const budget int64 = 512 << 20
	var used int64
	for _, path := range list {
		name := filepath.Base(path)
		if !levelFile.MatchString(name) {
			return result, errLayout
		}
		dst := ""
		if dest != "" {
			dst = filepath.Join(dest, name)
		}
		f, e := ordinary(path, dst, budget-used)
		if e != nil {
			return result, e
		}
		used += f.Size
		result.Files[name] = f
	}
	if _, ok := result.Files["CURRENT"]; !ok {
		return result, errLayout
	}
	end, e := directory(src)
	if e != nil || !os.SameFile(root, end) || !root.ModTime().Equal(end.ModTime()) {
		return result, errChanged
	}
	return result, nil
}

func equalsSource(src string, before family) error {
	after, e := snapshot(src, "")
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(before, after) {
		return errChanged
	}
	return nil
}
func within(path, dir string) bool {
	r, e := filepath.Rel(dir, path)
	return e == nil && (r == "." || filepath.IsLocal(r))
}
func privateTemp(config Endpoints, source string) (string, error) {
	if _, e := directory(config.Temporary); e != nil {
		return "", e
	}
	for _, r := range []string{source, config.LevelRuntime, config.ElectronRuntime, filepath.Dir(config.Node)} {
		if r != "" && within(config.Temporary, r) {
			return "", errLayout
		}
	}
	stage, e := os.MkdirTemp(config.Temporary, "ratel-chromium-")
	if e != nil {
		return "", e
	}
	names, e := assets.ReadDir("assets")
	if e != nil {
		return "", e
	}
	for _, entry := range names {
		if !strings.HasSuffix(entry.Name(), ".cjs") {
			continue
		}
		raw, e := assets.ReadFile("assets/" + entry.Name())
		if e != nil {
			return "", e
		}
		if e = os.WriteFile(filepath.Join(stage, entry.Name()), raw, 0600); e != nil {
			return "", e
		}
	}
	return stage, nil
}
func copyRuntime(root, dest string, files map[string]member) error {
	if _, e := directory(root); e != nil {
		return e
	}
	for name, want := range files {
		rel := filepath.FromSlash(name)
		if !filepath.IsLocal(rel) {
			return errLayout
		}
		target := filepath.Join(dest, rel)
		got, e := ordinary(filepath.Join(root, rel), target, want.Size)
		if e != nil || got.member != want {
			return errors.New("chromium runtime member unverified")
		}
	}
	return nil
}
func fixed[T any](name string) (T, error) {
	var config T
	raw, e := assets.ReadFile("assets/" + name)
	if e == nil {
		e = json.Unmarshal(raw, &config)
	}
	return config, e
}
