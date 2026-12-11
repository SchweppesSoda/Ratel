//go:build darwin || linux

package skillmgr

import (
	"errors"
	"os"
	"syscall"
)

func retainedAccess(path string, rec document) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	raw := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() && raw.Nlink != 1 {
		return errors.New("retention requires a single-link object")
	}
	rec["uid"], rec["gid"] = raw.Uid, raw.Gid
	return nil
}
