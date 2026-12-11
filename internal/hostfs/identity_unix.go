//go:build linux || darwin

package hostfs

import (
	"os"
	"strconv"
	"syscall"
)

func Identity(path string, info os.FileInfo) (IdentityInfo, bool) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Ino == 0 || s.Nlink == 0 {
		return IdentityInfo{}, false
	}
	return IdentityInfo{uint64(s.Dev), strconv.FormatUint(s.Ino, 10), uint64(s.Nlink), int64(s.Blocks) * 512}, true
}
func localDrive(root string) bool      { return true }
func redirected(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
