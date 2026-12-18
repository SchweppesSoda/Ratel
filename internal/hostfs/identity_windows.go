package hostfs

import (
	"math/big"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var driveType = kernel32.NewProc("GetDriveTypeW")
var fileInfoEx = kernel32.NewProc("GetFileInformationByHandleEx")

// FinalPath returns the normalized DOS name with its namespace prefix intact.
// Keep the same handle on a long-path retry. Each caller owns its UNC policy.
func FinalPath(h syscall.Handle) (string, error) {
	for _, size := range [...]uint32{windows.MAX_PATH, 32768} {
		buf := make([]uint16, size)
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(h), &buf[0], size, 0)
		if err != nil {
			return "", err
		}
		// The required size includes the terminator, a successful length excludes it.
		if n < size {
			return windows.UTF16ToString(buf[:n]), nil
		}
	}
	return "", windows.ERROR_FILENAME_EXCED_RANGE
}

func localDrive(root string) bool {
	path, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return false
	}
	t, _, _ := driveType.Call(uintptr(unsafe.Pointer(path)))
	return t == 2 || t == 3 || t == 5 || t == 6
}
func redirected(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&os.ModeSymlink != 0 || (ok && s.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0)
}

// Match CPython os.stat on modern Windows volumes: the volume serial number
// is 64 bits and FileIdInfo exposes a little-endian 128-bit opaque file ID.
func Identity(path string, info os.FileInfo) (IdentityInfo, bool) {
	// The path can be replaced between Lstat and CreateFile. Neither
	// observation may identify a reparse point.
	if info != nil && redirected(info) {
		return IdentityInfo{}, false
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return IdentityInfo{}, false
	}
	h, err := syscall.CreateFile(p, 0x80, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return IdentityInfo{}, false
	}
	defer syscall.CloseHandle(h)
	return handleIdentity(h, info)
}

// OpenIdentity inspects the object enlisted by a transaction, even when its
// name in the caller's ordinary filesystem view still denotes the old tree.
func OpenIdentity(f *os.File) (IdentityInfo, bool) {
	return handleIdentity(syscall.Handle(f.Fd()), nil)
}

func handleIdentity(h syscall.Handle, observed os.FileInfo) (IdentityInfo, bool) {
	var basic syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &basic) != nil || basic.NumberOfLinks == 0 || basic.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return IdentityInfo{}, false
	}
	if observed != nil && observed.IsDir() != (basic.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0) {
		return IdentityInfo{}, false
	}
	var id struct {
		Volume uint64
		File   [16]byte
	}
	if n, _, _ := fileInfoEx.Call(uintptr(h), 18, uintptr(unsafe.Pointer(&id)), unsafe.Sizeof(id)); n == 0 {
		return IdentityInfo{}, false
	}
	number := FileIDNumber(id.File)
	if number == "0" {
		return IdentityInfo{}, false
	}
	return IdentityInfo{id.Volume, number, uint64(basic.NumberOfLinks), -1}, true
}

// FileIDNumber converts a Windows FILE_ID_128 to the decimal journal spelling.
func FileIDNumber(id [16]byte) string {
	for i := 0; i < 8; i++ {
		id[i], id[15-i] = id[15-i], id[i]
	}
	return new(big.Int).SetBytes(id[:]).String()
}
