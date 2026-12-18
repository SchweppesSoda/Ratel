package native

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

type runtimeImage struct {
	path   string
	id     fileID
	digest string
}

func (r runtimeImage) wire() doc {
	return doc{"path": r.path, "sha256": r.digest, "device": r.id.Device, "file_id": r.id.Inode}
}

// Capture the identity and digest during the same pinned read.
func observeRuntime(path string) (runtimeImage, error) {
	h := sha256.New()
	id, e := readFile(path, func(r io.Reader) error {
		n, e := io.Copy(h, io.LimitReader(r, (512<<20)+1))
		if n > 512<<20 {
			return errors.New("native runtime budget exceeded")
		}
		return e
	})
	if e != nil {
		return runtimeImage{}, e
	}
	return runtimeImage{path, id, hex.EncodeToString(h.Sum(nil))}, nil
}
