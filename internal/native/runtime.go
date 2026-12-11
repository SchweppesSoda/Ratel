package native

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

func runtimeDigest(path string) (string, error) {
	h := sha256.New()
	_, e := readFile(path, func(r io.Reader) error {
		n, e := io.Copy(h, io.LimitReader(r, (512<<20)+1))
		if n > 512<<20 {
			return errors.New("native runtime budget exceeded")
		}
		return e
	})
	if e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
