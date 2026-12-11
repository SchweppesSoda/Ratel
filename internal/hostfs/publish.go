package hostfs

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// PublishNew creates a private preparation file in the selected directory.
// The final name is claimed atomically. An existing destination always wins.
// published distinguishes a failed verification from a failure before commit.
func PublishNew(path string, parent IdentityInfo, data []byte) (published bool, err error) {
	dir := filepath.Dir(path)
	matchesParent := func() bool {
		v := NewProbe().Inspect(dir, "output parent", "dir")
		if v.Info == nil {
			return false
		}
		id, ok := Identity(dir, v.Info)
		return ok && id.Device == parent.Device && id.File == parent.File
	}
	if Local(path) == "" || !matchesParent() {
		return false, errors.New("output parent changed")
	}
	release, err := FenceDirectory(dir)
	if err != nil {
		return false, err
	}
	defer release()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	observed, statErr := os.Stat(dir)
	if err != nil || statErr != nil || !os.SameFile(opened, observed) || !matchesParent() {
		return false, errors.New("output parent changed")
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return false, err
	}
	tmp := fmt.Sprintf(".ratel-%x.tmp", nonce)
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return false, err
	}
	tmpPath := filepath.Join(dir, tmp)
	id, ok := Identity(tmpPath, st)
	if !ok || id.Links != 1 {
		f.Close()
		return false, errors.New("output identity unavailable")
	}
	removeOwn := func() error {
		now, e := root.Lstat(tmp)
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil || !matchesParent() || !now.Mode().IsRegular() {
			return errors.New("preparation changed")
		}
		current, ok := Identity(tmpPath, now)
		if !ok || current.Device != id.Device || current.File != id.File {
			return errors.New("preparation changed")
		}
		return root.Remove(tmp)
	}
	defer func() {
		if e := removeOwn(); err == nil && e != nil {
			err = e
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	verify := func(name string) error {
		full := filepath.Join(dir, name)
		info := NewProbe().Inspect(full, "published file", "file").Info
		if info == nil || !matchesParent() {
			return errors.New("output namespace changed")
		}
		current, ok := Identity(full, info)
		if !ok || current.Device != id.Device || current.File != id.File {
			return errors.New("output changed")
		}
		raw, e := ReadMetadata(full, info, int64(len(data)))
		if e != nil || !bytes.Equal(raw, data) {
			return errors.New("output content changed")
		}
		return nil
	}
	if err = verify(tmp); err != nil {
		return false, err
	}
	if err = publishClaim(root, dir, tmp, filepath.Base(path)); err != nil {
		return false, err
	}
	if err = removeOwn(); err != nil {
		return true, err
	}
	return true, verify(filepath.Base(path))
}
