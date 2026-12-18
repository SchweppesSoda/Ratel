//go:build darwin || linux

package legacy

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func lockOS(f *os.File) error   { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func unlockOS(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
func singleLink(f *os.File) (bool, error) {
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false, errors.New("unknown file identity")
	}
	return s.Nlink == 1, nil
}
func reparse(info os.FileInfo) bool           { return info.Mode()&os.ModeSymlink != 0 }
func storagePath(path string) (string, error) { return filepath.EvalSymlinks(path) }
func routeSpelling(s string) string           { return s }
func syncDir(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func replaceJournal(root *os.Root, _ string, from, to string) error { return root.Rename(from, to) }
