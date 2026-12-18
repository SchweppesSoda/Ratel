package native

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CPython 3.12 exposes creation time on Windows lstat and NT change time
// on fstat. The original index and rollout fingerprints use fstat.
func aggregateFstat(f *os.File, id doc) error {
	var times struct {
		Created, Accessed, Written, Changed int64
		Attributes, Padding                 uint32
	}
	e := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&times)), uint32(unsafe.Sizeof(times)))
	if e == nil {
		id["ctime_ns"] = (times.Changed - 116444736000000000) * 100
	}
	return e
}

func aggregateSystemStat(i os.FileInfo) (uint64, int64, any, bool) {
	d, ok := i.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return 0, 0, nil, false
	}
	mode := uint64(0100666)
	if i.IsDir() {
		mode = 0040777
	}
	if d.FileAttributes&syscall.FILE_ATTRIBUTE_READONLY != 0 {
		mode &^= 0222
	}
	return mode, d.CreationTime.Nanoseconds(), d.FileAttributes, true
}
