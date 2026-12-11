package maintenance

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type object = map[string]any
type profile struct{ client, root, discoveryError string }
type fileKey struct {
	device uint64
	number string
}

const entryBudget = 20000
const byteBudget = 512 << 20
const smallBudget = 16 << 20

var errFrozen = errors.New("FrozenFilesError")
var errValue = errors.New("ValueError")

func keyOf(id hostfs.IdentityInfo) fileKey { return fileKey{id.Device, id.File} }
func jsonID(id hostfs.IdentityInfo) []any  { return []any{id.Device, json.Number(id.File)} }
func sortedSet(values []string) []string {
	sortValues := append([]string{}, values...)
	sort.Strings(sortValues)
	out := []string{}
	for _, s := range sortValues {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}
func contains(ss []string, value string) bool {
	for _, s := range ss {
		if s == value {
			return true
		}
	}
	return false
}
func errorName(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "FileNotFoundError"
	case errors.Is(err, os.ErrPermission):
		return "PermissionError"
	case errors.Is(err, errFrozen):
		return "FrozenFilesError"
	case errors.Is(err, errValue):
		return "ValueError"
	default:
		return "OSError"
	}
}

func reasonFor(err error, kind string) string {
	if isWindows {
		switch {
		case errors.Is(err, syscall.Errno(32)):
			return "file_sharing_violation"
		case errors.Is(err, syscall.Errno(33)):
			return "file_lock_violation"
		}
	}
	if errors.Is(err, os.ErrPermission) {
		return "file_access_denied"
	}
	return kind + "_format_or_access_unverified"
}

func checkedRoot(raw string) (string, error) {
	if raw == "~" || strings.HasPrefix(raw, "~/") || (isWindows && strings.HasPrefix(raw, "~\\")) {
		if home, err := os.UserHomeDir(); err == nil {
			raw = filepath.Join(home, strings.TrimPrefix(raw[1:], string(filepath.Separator)))
		}
	}
	root := hostfs.Local(raw)
	if root == "" {
		return "", errFrozen
	}
	// Validate the ancestor chain before observing the final name.
	obs := hostfs.NewProbe().Inspect(root, "maintenance", "dir")
	switch obs.Status {
	case "present":
		return root, nil
	case "missing":
		return "", os.ErrNotExist
	case "unreadable":
		return "", os.ErrPermission
	default:
		return "", errFrozen
	}
}

func validRelative(rel string) bool {
	if rel == "" || strings.ContainsAny(rel, ":\\") || strings.IndexFunc(rel, unicode.IsControl) >= 0 {
		return false
	}
	for _, name := range strings.Split(rel, "/") {
		if name == "" || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			return false
		}
		base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
		if contains([]string{"CON", "PRN", "AUX", "NUL"}, base) || (len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9') {
			return false
		}
	}
	return true
}

func checked(root, rel string) (string, error) {
	if !validRelative(rel) {
		return "", errFrozen
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	p := hostfs.NewProbe().Entry(filepath.Dir(path))
	switch p.Status {
	case "present":
		if !p.Info.IsDir() {
			return "", errFrozen
		}
	case "missing":
	case "unreadable":
		return "", os.ErrPermission
	default:
		return "", errFrozen
	}
	return path, nil
}

func plain(path string) (os.FileInfo, hostfs.IdentityInfo, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, hostfs.IdentityInfo{}, e
	}
	if redirected(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, hostfs.IdentityInfo{}, errFrozen
	}
	id, ok := hostfs.Identity(path, info)
	if !ok || (!info.IsDir() && id.Links != 1) {
		return nil, hostfs.IdentityInfo{}, errFrozen
	}
	return info, id, nil
}

// Open and recheck the directory before exposing any of its child names.
func readNames(path string, limit int) ([]string, bool, error) {
	before, _, e := plain(path)
	if e != nil {
		return nil, false, e
	}
	if !before.IsDir() {
		return nil, false, errFrozen
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, false, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil {
		return nil, false, e
	}
	if !os.SameFile(before, opened) {
		return nil, false, errFrozen
	}
	names, e := f.Readdirnames(limit + 1)
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, false, e
	}
	after, e := os.Lstat(path)
	if e != nil {
		return nil, false, e
	}
	if redirected(after) || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		return nil, false, errFrozen
	}
	if len(names) > limit {
		return names[:limit], true, nil
	}
	return names, false, nil
}

func names(root, rel string) ([]string, error) {
	path := root
	if rel != "" {
		var e error
		path, e = checked(root, rel)
		if e != nil {
			return nil, e
		}
	}
	entries, overflow, e := readNames(path, entryBudget)
	if errors.Is(e, os.ErrNotExist) {
		return []string{}, nil
	}
	if e != nil {
		return nil, e
	}
	if overflow {
		return nil, errFrozen
	}
	sort.Strings(entries)
	return append([]string{}, entries...), nil
}

func observed(root, rel string) bool {
	p, e := checked(root, rel)
	if e != nil {
		return false
	}
	_, e = os.Lstat(p)
	return e == nil
}
func read(root, rel string, limit int64) ([]byte, error) {
	p, e := checked(root, rel)
	if e != nil {
		return nil, e
	}
	i, _, e := plain(p)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() || i.Size() > limit {
		return nil, errFrozen
	}
	return hostfs.ReadMetadata(p, i, limit)
}
func metadata(root, rel string) (int, int64, error) {
	pending := []string{rel}
	var n, visited int
	var size int64
	for len(pending) > 0 {
		last := len(pending) - 1
		name := pending[last]
		pending = pending[:last]
		visited++
		p, e := checked(root, name)
		if e != nil {
			return 0, 0, e
		}
		i, _, e := plain(p)
		if e != nil {
			return 0, 0, e
		}
		if i.IsDir() {
			ss, e := names(root, name)
			if e != nil {
				return 0, 0, e
			}
			for _, s := range ss {
				pending = append(pending, name+"/"+s)
			}
		} else {
			n++
			size += i.Size()
		}
		if visited+len(pending) > entryBudget || strings.Count(name, "/") > 128 {
			return 0, 0, errFrozen
		}
	}
	return n, size, nil
}
func measure(root, rel, category, decision, reason string) object {
	o := object{"path": rel, "category": category, "decision": decision, "reason": reason, "file_count": nil, "logical_bytes": nil, "allocated_bytes": nil}
	n, b, e := metadata(root, rel)
	if e != nil {
		o["decision"] = "unqualified"
		o["reason"] = "unreadable_linked_or_budgeted"
	} else {
		o["file_count"] = n
		o["logical_bytes"] = b
	}
	return o
}
