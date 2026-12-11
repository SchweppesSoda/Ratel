package skillmgr

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func digest(v any) (string, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return "", e
	}
	return hashBytes(b), nil
}
func fingerprint(p string) (document, error) {
	out := document{"path": norm(p), "kind": "missing"}
	st, e := os.Lstat(p)
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	dev, id, kind, mode, e := pathID(p, st)
	if e != nil {
		return nil, e
	}
	out["kind"] = kind
	out["device"] = dev
	out["inode"] = id
	out["mode"] = mode
	out["size"] = st.Size()
	out["mtimeNs"] = st.ModTime().UnixNano()
	if kind == "symlink" || kind == "junction" {
		s, e := os.Readlink(p)
		if e != nil {
			return nil, e
		}
		if runtime.GOOS == "windows" && filepath.IsAbs(s) && !strings.HasPrefix(s, `\\?\`) {
			s = `\\?\` + s
		}
		out["link"] = s
	}
	return out, nil
}
func identity(p string) (document, error) {
	f, e := fingerprint(p)
	if e != nil {
		return nil, e
	}
	physical := p
	if f["kind"] != "missing" {
		physical, e = resolve(p)
		if e != nil {
			return nil, e
		}
	}
	id := document{"kind": f["kind"], "physical": physical}
	if f["kind"] != "missing" {
		id["device"] = f["device"]
		id["inode"] = f["inode"]
	}
	if t, ok := f["link"]; ok {
		id["rawTarget"] = t
	}
	return id, nil
}
func plainAncestors(p string) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("expected an absolute path: %s", p)
	}
	parent := filepath.Dir(p)
	if parent != p {
		if e := plainAncestors(parent); e != nil {
			return e
		}
	}
	st, e := os.Lstat(p)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !st.IsDir() || st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("path traverses a non-directory or redirected ancestor: %s", p)
	}
	return nil
}
