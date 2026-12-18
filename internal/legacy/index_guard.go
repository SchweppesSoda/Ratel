package legacy

import (
	"errors"
	"os"
	"path/filepath"
)

// The original Python index writer locks byte zero at this location after
// the store mutation lock. Other operation families keep its optional guard.
func (s store) withIndexGate(required bool, fn func() error) error {
	path := filepath.Join(s.control, "legacy-index.lock")
	if required {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e == nil {
			if _, e = f.Write([]byte{0}); e == nil {
				e = f.Sync()
			}
			closed := f.Close()
			if e != nil {
				return e
			}
			if closed != nil {
				return closed
			}
			if e = syncDir(s.control); e != nil {
				return e
			}
		} else if !errors.Is(e, os.ErrExist) {
			return e
		}
	}
	return withLock(path, required, fn)
}
