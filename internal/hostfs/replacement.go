package hostfs

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

// NewReplacementFile opens a private sibling of a single-link ordinary file.
// Callers hold the parent fence and discard the staged file on failure.
func NewReplacementFile(root *os.Root, destination string) (*os.File, error) {
	if root == nil || Local(destination) == "" || filepath.Dir(destination) != root.Name() {
		return nil, errors.New("target is outside the replacement directory")
	}
	original := NewProbe().Inspect(destination, "replacement source", "file")
	if original.Info == nil {
		return nil, errors.New("replacement source is unverified")
	}
	id, ok := Identity(destination, original.Info)
	if !ok || id.Links != 1 {
		return nil, errors.New("replacement source has unverified aliases")
	}
	return openReplacementTemp(root, ".ratel-write-"+rand.Text(), destination, original.Info)
}

// WriteReplacementFile stages bytes with the original access controls. The
// caller holds the parent fence, closes the file, and revalidates the frozen
// source before calling CommitReplacementFile.
func WriteReplacementFile(tmp *os.File, destination string, mode os.FileMode, data []byte) error {
	if e := copyAccess(tmp, destination); e != nil {
		return e
	}
	if _, e := tmp.Write(data); e != nil {
		return e
	}
	if e := finishMode(tmp, mode); e != nil {
		return e
	}
	return tmp.Sync()
}

func CommitReplacementFile(root *os.Root, dir, from, to string) error {
	if root == nil || dir != root.Name() || filepath.Base(from) != from || filepath.Base(to) != to || !filepath.IsLocal(from) || !filepath.IsLocal(to) || from == "." || to == "." || from == to {
		return errors.New("replacement must use two distinct names in the fenced directory")
	}
	if e := replace(root, dir, from, to); e != nil {
		return e
	}
	return syncDirectory(root)
}
