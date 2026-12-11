package maintenance

import (
	"os"
	"syscall"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const isWindows = true

var queryFile = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileInformationByHandleEx")

func redirected(info os.FileInfo) bool {
	raw, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&os.ModeSymlink != 0 || ok && raw.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func allocation(path string, i os.FileInfo, id hostfs.IdentityInfo) *int64 {
	ptr, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil
	}
	h, e := syscall.CreateFile(ptr, 0x80, 7, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !opened.Mode().IsRegular() || !os.SameFile(opened, i) || opened.Size() != i.Size() || !opened.ModTime().Equal(i.ModTime()) {
		return nil
	}
	var buf struct {
		Allocation, End    int64
		Links              uint32
		Pending, Directory uint8
	}
	n, _, _ := queryFile.Call(uintptr(h), 1, uintptr(unsafe.Pointer(&buf)), unsafe.Sizeof(buf))
	if n == 0 || uint64(buf.Links) != id.Links || buf.Allocation < 0 {
		return nil
	}
	return &buf.Allocation
}
