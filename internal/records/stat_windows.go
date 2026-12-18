package records

import (
	"os"
	"syscall"
)

func unixMeta(info os.FileInfo) (mode uint32, ctime int64, attrs uint32) {
	data := info.Sys().(*syscall.Win32FileAttributeData)
	mode = uint32(info.Mode().Perm())
	if info.IsDir() {
		mode |= 0040000
	} else {
		mode |= 0100000
	}
	return mode, data.CreationTime.Nanoseconds(), data.FileAttributes
}
