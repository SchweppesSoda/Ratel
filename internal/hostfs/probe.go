// Package hostfs performs bounded, metadata-only inspection of local files.
package hostfs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"
)

type IdentityInfo struct {
	Device    uint64
	File      string
	Links     uint64
	Allocated int64
}

// SameObject compares physical keys, excluding mutable link and allocation
// counts. A missing observation cannot establish an identity.
func (id IdentityInfo) SameObject(other IdentityInfo) bool {
	return id.File != "" && id.File == other.File && id.Device == other.Device
}

// DirectoryIdentity captures the physical directory now. On Windows a saved
// FileInfo may resolve its path only when SameFile is first called.
func DirectoryIdentity(path string) (IdentityInfo, error) {
	v := NewProbe().Inspect(path, "directory identity", "dir")
	if v.Status == "missing" {
		return IdentityInfo{}, os.ErrNotExist
	}
	if v.Info != nil {
		if id, ok := Identity(path, v.Info); ok {
			return id, nil
		}
	}
	return IdentityInfo{}, errors.New("directory identity unavailable")
}

type Observation struct {
	Status string
	Info   os.FileInfo
}
type Issue struct {
	Probe string  `json:"probe"`
	Code  string  `json:"code"`
	Path  *string `json:"path"`
}
type Probe struct {
	cache  map[string]Observation
	seen   map[string]bool
	Issues []Issue
	Lstat  func(string) (os.FileInfo, error)
}

func NewProbe() *Probe {
	return &Probe{cache: map[string]Observation{}, seen: map[string]bool{}, Issues: []Issue{}, Lstat: os.Lstat}
}
func (p *Probe) Count() int { return len(p.cache) }
func (p *Probe) Warn(label, code, path string) {
	key := label + "\x00" + code + "\x00" + path
	if p.seen[key] || len(p.Issues) >= 4096 {
		return
	}
	p.seen[key] = true
	var ptr *string
	if path != "" {
		ptr = &path
	}
	p.Issues = append(p.Issues, Issue{label, code, ptr})
}

// Local validates the original spelling before Clean can erase a traversal.
func Local(raw string) string {
	if raw == "" || len([]rune(raw)) > 4096 || !utf8.ValidString(raw) || !filepath.IsAbs(raw) {
		return ""
	}
	for _, c := range raw {
		if c < 32 {
			return ""
		}
	}
	if strings.HasPrefix(raw, "//") {
		return ""
	}
	tail := raw
	if runtime.GOOS == "windows" {
		tail = strings.ReplaceAll(tail, "/", "\\")
		tail = strings.TrimPrefix(tail, "\\\\?\\")
		if len(tail) < 3 || tail[1:3] != ":\\" || !(tail[0] >= 'A' && tail[0] <= 'Z' || tail[0] >= 'a' && tail[0] <= 'z') {
			return ""
		}
		tail = tail[3:]
	}
	parts := strings.Split(tail, string(filepath.Separator))
	count := 1
	for _, s := range parts {
		if s == "" || s == "." {
			continue
		}
		count++
		if s == ".." || count > 64 {
			return ""
		}
		if runtime.GOOS == "windows" && (strings.ContainsAny(s, ":*?\"<>|") || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || !filepath.IsLocal(s)) {
			return ""
		}
	}
	return filepath.Clean(raw)
}
func (p *Probe) Entry(path string) Observation {
	if v, ok := p.cache[path]; ok {
		return v
	}
	if len(p.cache) >= 4096 {
		return Observation{Status: "path_budget_exceeded"}
	}
	parent := filepath.Dir(path)
	if parent != path {
		v := p.Entry(parent)
		if v.Status != "present" {
			return Observation{Status: v.Status}
		}
		if !v.Info.IsDir() {
			return Observation{Status: "unexpected_type"}
		}
	} else if !localDrive(path) {
		return Observation{Status: "nonlocal_drive"}
	}
	if len(p.cache) >= 4096 {
		return Observation{Status: "path_budget_exceeded"}
	}
	info, err := p.Lstat(path)
	var v Observation
	switch {
	case errors.Is(err, os.ErrNotExist):
		v.Status = "missing"
	case err != nil:
		v.Status = "unreadable"
	case redirected(info):
		v.Status = "redirected"
	default:
		v = Observation{"present", info}
	}
	p.cache[path] = v
	return v
}
func (p *Probe) Inspect(path, label, kind string) Observation {
	if Local(path) == "" {
		p.Warn(label, "nonlocal_or_opaque_path", "")
		return Observation{Status: "nonlocal_or_opaque_path"}
	}
	v := p.Entry(path)
	if v.Info != nil && ((kind == "dir" && !v.Info.IsDir()) || (kind == "file" && !v.Info.Mode().IsRegular())) {
		v = Observation{Status: "unexpected_type"}
	}
	if v.Status != "present" && v.Status != "missing" {
		p.Warn(label, v.Status, path)
	}
	return v
}
func (p *Probe) Children(path, label string, limit int) []string {
	v := p.Inspect(path, label, "dir")
	if v.Info == nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		p.Warn(label, "enumeration_failed", path)
		return nil
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !opened.IsDir() || !os.SameFile(v.Info, opened) {
		p.Warn(label, "directory_changed", path)
		return nil
	}
	names, err := f.Readdirnames(limit + 1)
	after, e := p.Lstat(path)
	if err != nil && err != io.EOF || e != nil {
		p.Warn(label, "enumeration_failed", path)
		return nil
	}
	if redirected(after) || !os.SameFile(opened, after) || !v.Info.ModTime().Equal(after.ModTime()) {
		p.Warn(label, "directory_changed", path)
		return nil
	}
	if len(names) > limit {
		p.Warn(label, "directory_budget_exceeded", path)
		return nil
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a == b {
			return names[i] < names[j]
		}
		return a < b
	})
	for i, name := range names {
		names[i] = filepath.Join(path, name)
	}
	return names
}
func (p *Probe) Link(path, label string) (string, bool) {
	if Local(path) == "" || p.Entry(path).Status != "redirected" {
		return "", false
	}
	if p.Entry(filepath.Dir(path)).Status != "present" {
		p.Warn(label, "redirected", path)
		return "", true
	}
	raw, e := os.Readlink(path)
	if e != nil {
		p.Warn(label, "unreadable_redirect", path)
		return "", true
	}
	if runtime.GOOS == "windows" {
		raw = strings.TrimPrefix(raw, "\\\\?\\")
	}
	target := Local(raw)
	if target == "" {
		p.Warn(label, "unproven_redirect_target", path)
	}
	return target, true
}
