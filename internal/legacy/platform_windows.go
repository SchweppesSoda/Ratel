//go:build windows

package legacy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel     = syscall.NewLazyDLL("kernel32.dll")
	lockFile   = kernel.NewProc("LockFileEx")
	unlockFile = kernel.NewProc("UnlockFileEx")
	finalPath  = kernel.NewProc("GetFinalPathNameByHandleW")
	mapString  = kernel.NewProc("LCMapStringEx")
)

func lockOS(f *os.File) error {
	var off syscall.Overlapped
	ok, _, err := lockFile.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&off)))
	if ok == 0 {
		return err
	}
	return nil
}
func unlockOS(f *os.File) error {
	var off syscall.Overlapped
	ok, _, err := unlockFile.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&off)))
	if ok == 0 {
		return err
	}
	return nil
}
func singleLink(f *os.File) (bool, error) {
	var info syscall.ByHandleFileInformation
	err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info)
	return info.NumberOfLinks == 1, err
}
func reparse(info os.FileInfo) bool {
	raw, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || raw.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
func storagePath(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var buf [32768]uint16
	n, _, e := finalPath.Call(f.Fd(), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if n == 0 {
		return "", e
	}
	if n >= uintptr(len(buf)) {
		return "", fmt.Errorf("store path exceeds Windows maximum")
	}
	name := syscall.UTF16ToString(buf[:n])
	if !strings.HasPrefix(name, "\\\\?\\") || strings.HasPrefix(name, "\\\\?\\UNC\\") {
		return "", fmt.Errorf("store requires a local drive locator: %s", path)
	}
	return strings.TrimPrefix(name, "\\\\?\\"), nil
}

// Match CPython ntpath.normcase, including the Windows invariant locale's
// Unicode mapping. Go's Unicode case table can differ from the host NLS data.
func routeSpelling(s string) string {
	src, err := syscall.UTF16FromString(strings.ReplaceAll(s, "/", "\\"))
	if err != nil || len(src) < 2 {
		return ""
	}
	var invariant uint16
	ptr := uintptr(unsafe.Pointer(&src[0]))
	n, _, _ := mapString.Call(uintptr(unsafe.Pointer(&invariant)), 0x100, ptr, uintptr(len(src)-1), 0, 0, 0, 0, 0)
	if n == 0 {
		return ""
	}
	dst := make([]uint16, n)
	n, _, _ = mapString.Call(uintptr(unsafe.Pointer(&invariant)), 0x100, ptr, uintptr(len(src)-1), uintptr(unsafe.Pointer(&dst[0])), n, 0, 0, 0)
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(dst[:n])
}
func syncDir(dir string) error { return nil } // Python's directory fsync is POSIX-only.

// FenceDirectory holds the complete parent namespace during this operation.
// Some Windows filesystems reject relative FileRenameInfo with ERROR_INVALID_HANDLE.
func replaceJournal(_ *os.Root, parent, from, to string) error {
	return os.Rename(filepath.Join(parent, from), filepath.Join(parent, to))
}
