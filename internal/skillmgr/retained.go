package skillmgr

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// A retained item must remain the same object after a no-replace rename.
// Hash relative names, content and file IDs, including empty directories.
// A link may be the selected item, never a route to data within a tree.
func retainedSnapshot(path string) (document, error) {
	if hostfs.Local(path) == "" || plainAncestors(filepath.Dir(path)) != nil {
		return nil, fmt.Errorf("unsafe retention path %s", path)
	}
	var root document
	members := map[string]document{}
	content := map[string]document{}
	var checked []stamp
	err := filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		dev, id, kind, _, err := pathID(p, st)
		if err != nil {
			return err
		}
		rec := document{"kind": kind, "device": dev, "inode": id, "mode": uint32(st.Mode()), "size": st.Size(), "mtimeNs": st.ModTime().UnixNano()}
		switch kind {
		case "file":
			h := sha256.New()
			if err = hostfs.CopyVerified(p, st, st.Size(), h); err != nil {
				return fmt.Errorf("retained file %s: %w", p, err)
			}
			rec["sha256"] = fmt.Sprintf("%x", h.Sum(nil))
		case "directory":
			if !d.IsDir() {
				return fmt.Errorf("directory changed while inventorying %s", p)
			}
		case "junction", "symlink":
			if path != p || d.IsDir() {
				return fmt.Errorf("unqualified linked retention member %s", p)
			}
			dest, err := os.Readlink(p)
			if err != nil {
				return err
			}
			rec["link"] = dest
		default:
			return fmt.Errorf("unqualified retention member %s", p)
		}
		if err := retainedAccess(p, rec); err != nil {
			return err
		}
		if path == p {
			root = rec
		} else {
			rel, err := filepath.Rel(path, p)
			if err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("member escapes retention root: %s", p)
			}
			members[filepath.ToSlash(rel)] = rec
			content[filepath.ToSlash(rel)] = document{"kind": kind, "sha256": rec["sha256"]}
		}
		checked = append(checked, stamp{p, st})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, entry := range checked {
		st, err := os.Lstat(entry.path)
		if err != nil || !stable(entry.info, st) {
			return nil, fmt.Errorf("retention member changed: %s", entry.path)
		}
	}
	if root == nil {
		return nil, errors.New("empty retention inventory")
	}
	if root["kind"] == "directory" {
		sum, err := digest(members)
		if err != nil {
			return nil, err
		}
		root["treeSha256"] = sum
		contentSum, err := digest(content)
		if err != nil {
			return nil, err
		}
		root["contentSha256"] = contentSum
		root["members"] = len(members)
	}
	return root, nil
}

// The extra evidence is deliberately part of the step's observed identity.
// An older reader that checks only path ownership will require manual review.
func retainedStepIdentity(step document) (document, error) {
	path, kind := textValue(step["path"]), textValue(step["action"])
	dst := textValue(step["retainedPath"])
	if dst == "" {
		if step["afterRootReplacement"] == true {
			if err := plainAncestors(filepath.Dir(path)); err != nil {
				return nil, err
			}
		}
		return stepIdentity(kind, path)
	}
	out := document{}
	original := object(step["retainedBefore"])
	if original == nil {
		return nil, errors.New("missing original retention fingerprint")
	}
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		if step["state"] != "pending" {
			return nil, fmt.Errorf("retained item missing: %s", dst)
		}
		seen, err := retainedSnapshot(path)
		if err != nil || !same(seen, original) {
			return nil, errors.New("retention source changed")
		}
		return document{"original": seen, "retained": nil}, nil
	}
	if step["state"] == "pending" {
		return nil, errors.New("pending retention destination is occupied")
	}
	backup, err := retainedSnapshot(dst)
	if err != nil || !same(backup, original) {
		return nil, fmt.Errorf("retained item changed: %s", dst)
	}
	out["retained"] = backup
	seen, err := identity(path)
	if err != nil {
		return nil, err
	}
	out["current"] = seen
	if src := textValue(step["retainedSource"]); src != "" {
		if !direct(path, src) {
			return nil, errors.New("replacement link no longer matches its source")
		}
		snap, err := retainedSnapshot(src)
		if err != nil {
			return nil, err
		}
		out["source"] = snap
	} else if kind == "REPLACE_TARGET_ROOT_LINK" || step["replacedRoot"] == true {
		if seen["kind"] != "directory" {
			return nil, errors.New("replacement root is no longer a directory")
		}
	} else if seen["kind"] != "missing" {
		return nil, errors.New("retained source path is occupied")
	}
	return out, nil
}
