//go:build linux || darwin

package skillmgr

import (
	"math/big"
	"os"
	"path/filepath"
	"syscall"
)

func pathID(path string, st os.FileInfo) (uint64, *big.Int, string, uint32, error) {
	raw := st.Sys().(*syscall.Stat_t)
	kind := "other"
	switch {
	case st.IsDir():
		kind = "directory"
	case st.Mode().IsRegular():
		kind = "file"
	case st.Mode()&os.ModeSymlink != 0:
		kind = "symlink"
	}
	return uint64(raw.Dev), new(big.Int).SetUint64(uint64(raw.Ino)), kind, uint32(raw.Mode), nil
}
func lockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func replaceFile(from, to string) error {
	if e := os.Rename(from, to); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(to))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func physicalPath(p string) (string, error) { return filepath.EvalSymlinks(p) }
