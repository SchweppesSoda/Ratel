package legacy

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var validID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
var errRecoveryLock = errors.New("another process owns the recovery lock")

func operationID(s string) bool {
	return validID.MatchString(s) && filepath.IsLocal(s)
}
func local(path string) bool {
	return filepath.IsAbs(path) && !strings.HasPrefix(path, "//") && !strings.HasPrefix(path, "\\\\")
}
func dirPath(path string) error {
	if !local(path) {
		return fmt.Errorf("expected local absolute recovery path: %s", path)
	}
	for cur := filepath.Clean(path); ; cur = filepath.Dir(cur) {
		info, e := os.Lstat(cur)
		if e != nil {
			return e
		}
		if !info.IsDir() || reparse(info) {
			return fmt.Errorf("linked or invalid recovery directory: %s", cur)
		}
		if cur == filepath.Dir(cur) {
			return nil
		}
	}
}
func existing(path string) (bool, error) {
	_, e := os.Lstat(path)
	if errors.Is(e, fs.ErrNotExist) {
		return false, nil
	}
	return e == nil, e
}
func checkedFile(path string, flags int) (*os.File, error) {
	if e := dirPath(filepath.Dir(path)); e != nil {
		return nil, e
	}
	before, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !before.Mode().IsRegular() || reparse(before) {
		return nil, fmt.Errorf("journal path is not a regular file: %s", path)
	}
	f, e := os.OpenFile(path, flags, 0)
	if e != nil {
		return nil, e
	}
	opened, e := f.Stat()
	if e == nil {
		if !os.SameFile(before, opened) {
			e = fmt.Errorf("recovery file changed during open: %s", path)
		} else {
			one, err := singleLink(f)
			if err != nil {
				e = err
			} else if !one {
				e = fmt.Errorf("recovery file has multiple hard links: %s", path)
			}
		}
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
func sameOpened(path string, f *os.File) error {
	after, e := os.Lstat(path)
	if e != nil {
		return e
	}
	held, e := f.Stat()
	if e != nil {
		return e
	}
	if !os.SameFile(after, held) || reparse(after) || !after.Mode().IsRegular() {
		return fmt.Errorf("recovery file identity changed: %s", path)
	}
	one, e := singleLink(f)
	if e != nil {
		return e
	}
	if !one {
		return fmt.Errorf("recovery file link count changed: %s", path)
	}
	return nil
}
func readFile(path string) ([]byte, error) {
	f, e := checkedFile(path, os.O_RDONLY)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return nil, e
	}
	b, e := io.ReadAll(f)
	if e != nil {
		return nil, e
	}
	after, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(b)) != after.Size() {
		return nil, fmt.Errorf("recovery file changed during read: %s", path)
	}
	if e = sameOpened(path, f); e != nil {
		return nil, e
	}
	return b, nil
}
func readDoc(path string) (doc, error) {
	data, e := readFile(path)
	if e != nil {
		return nil, e
	}
	v, e := decode(data)
	if e != nil {
		return nil, e
	}
	if m := obj(v); m != nil {
		return m, nil
	}
	return nil, fmt.Errorf("expected a JSON object in %s", path)
}

var goModule = regexp.MustCompile("(?m)^module[ \\t]+github\\.com/SchweppesSoda/Ratel[ \\t]*\\r?$")
var pythonProject = regexp.MustCompile("(?m)^name[ \\t]*=[ \\t]*\"(?:ratel-agent-manager|local-agent-manager)\"[ \\t]*\\r?$")

func checkout() (string, error) {
	p := os.Getenv("RATEL_CHECKOUT")
	if p == "" {
		binary, e := os.Executable()
		if e != nil {
			return "", e
		}
		// A relocated binary cannot identify another installation by its CWD.
		p = filepath.Dir(binary)
		state, e := existing(filepath.Join(p, ".agent-manager-state"))
		if e != nil || !state {
			return "", errors.New("cannot locate the authoritative checkout; set RATEL_CHECKOUT to its absolute directory")
		}
	}
	if !local(p) || filepath.Clean(p) != p {
		return "", fmt.Errorf("RATEL_CHECKOUT must be a canonical absolute directory: %s", p)
	}
	if e := dirPath(p); e != nil {
		return "", e
	}
	for _, marker := range []struct {
		name    string
		pattern *regexp.Regexp
	}{{"go.mod", goModule}, {"pyproject.toml", pythonProject}} {
		data, e := readFile(filepath.Join(p, marker.name))
		if e != nil {
			if errors.Is(e, fs.ErrNotExist) {
				continue
			}
			return "", e
		}
		if marker.pattern.Match(data) {
			return p, nil
		}
	}
	return "", fmt.Errorf("cannot establish Ratel project identity at %s", p)
}

type store struct {
	root, base, control, operations               string
	rootIdentity, checkoutIdentity, stateIdentity hostfs.IdentityInfo
}

// Windows can defer FileInfo's file ID lookup until SameFile is called.
// Capture the object now, before the installation can be switched in place.
func directoryIdentity(path string) (hostfs.IdentityInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return hostfs.IdentityInfo{}, err
	}
	if info.IsDir() && !reparse(info) {
		if id, ok := hostfs.Identity(path, info); ok {
			return id, nil
		}
	}
	return hostfs.IdentityInfo{}, fmt.Errorf("cannot identify recovery directory: %s", path)
}

func partition(root string) string { return hashBytes([]byte(routeSpelling(root)))[:32] }
func storageID(root string) string { return "storage-" + hashBytes([]byte(root))[:16] }
func contained(a, b string) bool {
	s, e := filepath.Rel(a, b)
	return e == nil && (s == "." || filepath.IsLocal(s))
}
func physicalRoot(path string) (string, error) {
	if path == "" {
		return "", errors.New("missing physical store root")
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\") {
		h, e := os.UserHomeDir()
		if e != nil {
			return "", e
		}
		path = filepath.Join(h, strings.TrimLeft(path[1:], "\\/"))
	}
	path, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	if !local(path) {
		return "", fmt.Errorf("expected a local store: %s", path)
	}
	p, e := storagePath(path)
	if e != nil {
		return "", e
	}
	if e = dirPath(p); e != nil {
		return "", e
	}
	return p, nil
}
func locate(path string) (store, error) {
	var s store
	root, e := physicalRoot(path)
	if e != nil {
		return s, e
	}
	co, e := checkout()
	if e != nil {
		return s, e
	}
	base := filepath.Join(co, ".agent-manager-state")
	if contained(base, root) || contained(root, base) {
		return s, errors.New("recovery metadata and the physical store overlap")
	}
	if routeSpelling(root) == "" {
		return s, errors.New("cannot canonicalize store path with the host case mapping")
	}
	control := filepath.Join(base, partition(root), ".local-agent-manager")
	s.rootIdentity, e = directoryIdentity(root)
	if e != nil {
		return s, e
	}
	s.checkoutIdentity, e = directoryIdentity(co)
	if e != nil {
		return s, e
	}
	s.stateIdentity, e = directoryIdentity(base)
	if e != nil && !errors.Is(e, fs.ErrNotExist) {
		return s, e
	}
	s.root, s.base, s.control, s.operations = root, base, control, filepath.Join(control, "operations")
	return s, nil
}
func (s store) checkBinding() error {
	rec, e := readDoc(filepath.Join(filepath.Dir(s.control), "store.json"))
	if e != nil {
		return e
	}
	if len(rec) != 2 || text(rec["schema_version"]) != "lam.state-store.v1" || text(rec["root"]) != s.root {
		return fmt.Errorf("manager state binding differs from physical store %s", s.root)
	}
	return nil
}
func (s store) checkDomains() error {
	for _, check := range []struct {
		path string
		want hostfs.IdentityInfo
	}{{s.root, s.rootIdentity}, {filepath.Dir(s.base), s.checkoutIdentity}, {s.base, s.stateIdentity}} {
		if check.want.File == "" {
			continue // A fresh checkout has no state directory yet.
		}
		current, err := directoryIdentity(check.path)
		if err != nil {
			return err
		}
		if current.Device != check.want.Device || current.File != check.want.File {
			return fmt.Errorf("recovery directory identity changed: %s", check.path)
		}
	}
	legacy := filepath.Join(s.root, ".local-agent-manager")
	yes, e := existing(legacy)
	if e != nil {
		return e
	}
	if yes {
		return fmt.Errorf("historical control directory %s conflicts with %s", legacy, s.control)
	}
	ok, e := existing(s.base)
	if e != nil || !ok {
		return e
	}
	if e = dirPath(s.base); e != nil {
		return e
	}
	entries, e := os.ReadDir(s.base)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if entry.Name() == filepath.Base(filepath.Dir(s.control)) || has(entry.Name(), "plans", "handoffs") {
			continue
		}
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		sibling := filepath.Join(s.base, entry.Name())
		if e = dirPath(sibling); e != nil {
			return e
		}
		rec, e := readDoc(filepath.Join(sibling, "store.json"))
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		path := text(rec["root"])
		if path == "" {
			return fmt.Errorf("invalid store binding at %s", sibling)
		}
		if !local(path) {
			return fmt.Errorf("invalid physical store locator in %s", sibling)
		}
		same, e := storagePath(path)
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		if routeSpelling(same) == routeSpelling(s.root) {
			return fmt.Errorf("duplicate state controls for %s: %s and %s", s.root, s.control, sibling)
		}
	}
	return nil
}
func withLock(path string, required bool, fn func() error) (err error) {
	f, e := checkedFile(path, os.O_RDWR)
	if !required && errors.Is(e, fs.ErrNotExist) {
		return fn()
	}
	if e != nil {
		return e
	}
	defer f.Close()
	if e = lockOS(f); e != nil {
		return fmt.Errorf("%w %s: %w", errRecoveryLock, path, e)
	}
	defer func() {
		if e := sameOpened(path, f); err == nil {
			err = e
		}
		if e := unlockOS(f); err == nil {
			err = e
		}
	}()
	if e = sameOpened(path, f); e != nil {
		return e
	}
	return fn()
}

// The callback may observe a missing control without creating state. It must
// treat that observation as an empty snapshot: it does not hold a write lock.
func (s store) locked(fn func(held bool) error) error {
	if e := s.checkDomains(); e != nil {
		return e
	}
	ok, e := existing(s.control)
	if e != nil {
		return e
	}
	if !ok {
		// An incomplete partition cannot be treated as an empty installation.
		part, e := existing(filepath.Dir(s.control))
		if e != nil {
			return e
		}
		if part {
			return fmt.Errorf("missing control directory in existing partition %s", filepath.Dir(s.control))
		}
		return fn(false)
	}
	if e = dirPath(s.operations); e != nil {
		return e
	}
	return withLock(filepath.Join(s.operations, ".mutation.lock"), true, func() error {
		if e = s.checkDomains(); e != nil {
			return e
		}
		if e = s.checkBinding(); e != nil {
			return e
		}
		return withLock(filepath.Join(s.control, "legacy-index.lock"), false, func() error { return fn(true) })
	})
}
