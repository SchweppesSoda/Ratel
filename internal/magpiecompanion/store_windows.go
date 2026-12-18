package magpiecompanion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

// Store keeps content only in memory. Its proof contains physical identities,
// namespace and content digests, never configuration or transcript bytes.
type Store struct {
	Root          string
	Before, After string
	Dirs          []any
	changes       map[string][]byte
	objects       map[string]revision
}

func (s *Store) digest(after bool) string {
	facts := map[string]any{}
	for p, r := range s.objects {
		if !r.present {
			continue
		}
		data := r.digest
		if after {
			if b, change := s.changes[p]; change {
				if b == nil {
					continue
				}
				data = sum(b)
			}
		}
		if r.dir {
			members := []string{}
			for _, name := range r.entries {
				if b, change := s.changes[filepath.Join(p, name)]; after && change && b == nil {
					continue
				}
				members = append(members, name)
			}
			raw, _ := json.Marshal(members)
			data = sum(raw)
		}
		facts[p] = []any{r.dir, r.device, r.file, data}
	}
	b, _ := json.Marshal(facts)
	return sum(b)
}

func approvedDir(p string, r revision) obj {
	return obj{"path": p, "identity": []any{r.device, json.Number(r.file)}}
}

func Inspect(config, cache string, records []Record, paths []string) ([]*Store, map[string]int, error) {
	s := selection{config: config, cache: cache, records: records, changes: map[string][]byte{}}
	counts, err := s.scan(paths)
	if err != nil {
		return nil, nil, err
	}
	// The trash/sessions lease also changes its immediate parent's clock.
	if _, err = s.fs.names(filepath.Join(config, "trash")); err != nil {
		return nil, nil, err
	}
	// Retained shards, recordings and trash remain witnesses, even when the
	// selected identities are absent on a subsequent cold inspection.
	for _, p := range []string{filepath.Join(cache, "calls-v15"), filepath.Join(cache, "codex-windows"), filepath.Join(config, "gateway-conversations"), filepath.Join(config, "trash", "sessions")} {
		if s.fs.known[p].present {
			if err = s.fs.tree(p); err != nil {
				return nil, nil, err
			}
		}
	}
	if len(s.fs.known) > maxEntries {
		return nil, nil, fail("entry_budget_exceeded")
	}
	var total int64
	for _, r := range s.fs.known {
		total += r.size
	}
	if total > maxBytes {
		return nil, nil, fail("record_budget_exceeded")
	}
	if err = s.fs.check(); err != nil {
		return nil, nil, err
	}
	stores := []*Store{}
	for _, root := range []string{config, cache} {
		st := &Store{Root: root, changes: map[string][]byte{}, objects: map[string]revision{}}
		parent := filepath.Dir(root)
		if parent == root {
			return nil, nil, invalidFile
		}
		info := hostfs.NewProbe().Inspect(parent, "Magpie parent", "dir")
		if info.Info == nil {
			return nil, nil, invalidFile
		}
		id, ok := hostfs.Identity(parent, info.Info)
		if !ok {
			return nil, nil, invalidFile
		}
		st.Dirs = []any{approvedDir(parent, revision{device: id.Device, file: id.File})}
		var dirs []string
		for p, r := range s.fs.known {
			if !within(p, root) || root == config && within(p, cache) {
				continue
			}
			st.objects[p] = r
			if r.present && r.dir {
				dirs = append(dirs, p)
			}
			if b, ok := s.changes[p]; ok {
				st.changes[p] = b
				continue
			}
			for q := filepath.Dir(p); q != root && within(q, root); q = filepath.Dir(q) {
				if b, ok := s.changes[q]; ok && b == nil {
					st.changes[p] = nil
					break
				}
			}
		}
		slices.Sort(dirs)
		for _, p := range dirs {
			st.Dirs = append(st.Dirs, approvedDir(p, st.objects[p]))
		}
		st.Before, st.After = st.digest(false), st.digest(true)
		stores = append(stores, st)
	}
	return stores, counts, nil
}

func (s *Store) Proof() obj {
	return obj{"root": s.Root, "before_sha256": s.Before, "after_sha256": s.After, "approved_directory_metadata": s.Dirs, "changed_objects": len(s.changes)}
}

func magpieHeld(f *os.File, want revision) error {
	id, ok := hostfs.OpenIdentity(f)
	if !ok || id.File != want.file || id.Device != want.device || !want.dir && id.Links != 1 || hostfs.CheckStreams(f, want.dir) != nil {
		return invalidFile
	}
	if want.dir {
		return nil
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, want.size+1))
	if err != nil || n != want.size || hex.EncodeToString(h.Sum(nil)) != want.digest {
		return invalidFile
	}
	return nil
}

func magpieWrite(f *os.File, b []byte, want revision) error {
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if n, err := f.Write(b); err != nil || n != len(b) {
		return errors.Join(err, io.ErrShortWrite)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	want.size, want.digest = int64(len(b)), sum(b)
	return magpieHeld(f, want)
}

func (s *Store) Stage(tx *hostfs.FileTransaction, start func() error) error {
	var err error
	if len(s.changes) == 0 {
		return fail("empty_scope")
	}
	if err = start(); err != nil {
		return err
	}
	paths := make([]string, 0, len(s.objects))
	for p, r := range s.objects {
		if r.present {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		r := s.objects[p]
		if !r.dir {
			continue
		}
		if err = tx.FreezeNames(p); err != nil {
			return err
		}
		dir, err := tx.OpenDirectoryListing(p)
		if err != nil {
			return err
		}
		check := magpieHeld(dir, r)
		// This exact listing also covers every missing source under the
		// directory. Check before leasing each of its descendant directories.
		names, listErr := dir.Readdirnames(maxEntries + 1)
		if errors.Is(listErr, io.EOF) {
			listErr = nil
		}
		if err = errors.Join(check, listErr, dir.Close()); err != nil {
			return err
		}
		slices.Sort(names)
		if !slices.Equal(names, r.entries) {
			return fail("directory_membership_changed")
		}
	}
	slices.Reverse(paths)
	for _, p := range paths {
		r := s.objects[p]
		b, change := s.changes[p]
		if r.dir {
			if change {
				if err = tx.RemoveDirectory(p); err != nil {
					return err
				}
			}
			continue
		}
		f, err := tx.Open(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
		if err != nil {
			return err
		}
		check := magpieHeld(f, r)
		if check == nil && change && b != nil {
			check = magpieWrite(f, b, r)
		}
		if err = errors.Join(check, f.Close()); err != nil {
			return err
		}
		if change && b == nil {
			if err = tx.Remove(p); err != nil {
				return err
			}
		}
	}
	return nil
}
