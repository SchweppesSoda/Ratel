// Command ratel-dist builds self-contained platform archives from the checkout.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/cli"
)

type member struct {
	source, name string
	executable   bool
}

//go:embed resources.txt
var resourceList string

func assets() ([]member, error) {
	files := []member{
		{"LICENSE", "LICENSE", false}, {"docs/windows-guide.md", "README.md", false},
		{"tools/ratel-dist/THIRD-PARTY-NOTICES.txt", "THIRD-PARTY-NOTICES.txt", false},
		{"internal/skillmgr/client-model.schema.json", "share/ratel/schemas/client-model.schema.json", false},
		{"config/skill-targets.yaml", "share/ratel/config/skill-targets.yaml", false},
		{"tools/go-shell/ratel.ps1", "shell/ratel.ps1", false}, {"tools/go-shell/ratel.sh", "shell/ratel.sh", true},
	}
	for _, name := range strings.Fields(resourceList) {
		info, e := os.Lstat(name)
		if e != nil {
			return nil, e
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("non-regular resource %s", name)
		}
		files = append(files, member{name, "share/ratel/" + name, false})
	}
	return files, nil
}

func archive(w io.Writer, target string, entries []member) error {
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	write := func(dest io.Writer, path string) error {
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = io.Copy(dest, f)
		return e
	}
	stamp := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if target == "windows" {
		z := zip.NewWriter(w)
		for _, m := range entries {
			h := &zip.FileHeader{Name: m.name, Method: zip.Deflate, Modified: stamp}
			h.SetMode(0644)
			if m.executable {
				h.SetMode(0755)
			}
			dest, e := z.CreateHeader(h)
			if e != nil {
				return e
			}
			if e = write(dest, m.source); e != nil {
				return e
			}
		}
		return z.Close()
	}
	g := gzip.NewWriter(w)
	t := tar.NewWriter(g)
	for _, m := range entries {
		st, e := os.Stat(m.source)
		if e != nil {
			return e
		}
		mode := int64(0644)
		if m.executable {
			mode = 0755
		}
		if e = t.WriteHeader(&tar.Header{Name: m.name, Size: st.Size(), Mode: mode, ModTime: stamp}); e != nil {
			return e
		}
		if e = write(t, m.source); e != nil {
			return e
		}
	}
	if e := t.Close(); e != nil {
		return e
	}
	return g.Close()
}
func build(out, goTool, targets string) error {
	files, e := assets()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(out, 0755); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(out, ".staging-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	var sums []string
	var names []string
	for _, target := range strings.Split(targets, ",") {
		family, arch, ok := strings.Cut(target, "/")
		if !ok || !slices.Contains([]string{"windows/amd64", "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}, target) {
			return fmt.Errorf("unsupported target %q", target)
		}
		entry, ext := "ratel", ".tar.gz"
		if family == "windows" {
			entry += ".exe"
			ext = ".zip"
		}
		bin := filepath.Join(stage, entry)
		cmd := exec.Command(goTool, "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", bin, "./cmd/ratel")
		cmd.Env = append(os.Environ(), "GOOS="+family, "GOARCH="+arch, "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOWORK=off")
		cmd.Stderr = os.Stderr
		if e = cmd.Run(); e != nil {
			return e
		}
		name := "ratel-" + cli.Version + "-" + family + "-" + arch + ext
		f, e := os.OpenFile(filepath.Join(stage, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return e
		}
		hash := sha256.New()
		members := append(slices.Clone(files), member{bin, entry, true})
		e = archive(io.MultiWriter(f, hash), family, members)
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		sums = append(sums, hex.EncodeToString(hash.Sum(nil))+"  "+name)
		names = append(names, name)
		fmt.Println(name)
	}
	sort.Strings(sums)
	if e = os.WriteFile(filepath.Join(stage, "SHA256SUMS"), []byte(strings.Join(sums, "\n")+"\n"), 0644); e != nil {
		return e
	}
	for _, n := range append(names, "SHA256SUMS") {
		if _, e = os.Lstat(filepath.Join(out, n)); !os.IsNotExist(e) {
			return fmt.Errorf("output already exists or is inaccessible: %s", n)
		}
	}
	for _, n := range append(names, "SHA256SUMS") {
		if e = os.Rename(filepath.Join(stage, n), filepath.Join(out, n)); e != nil {
			return e
		}
	}
	return nil
}
func main() {
	out := flag.String("out", "", "output directory for new archives")
	goTool := flag.String("go", "go", "Go executable")
	targets := flag.String("targets", "windows/amd64", "comma-separated OS/architecture pairs")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "-out is required")
		os.Exit(2)
	}
	if e := build(*out, *goTool, *targets); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
