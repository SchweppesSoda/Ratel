package agy

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PinRecoveryDirectory creates an owner/SYSTEM-only directory and pins its identity.
// Existing shared backup parents are admitted only after handle-based ACL validation.
func PinRecoveryDirectory(path string, allowExisting bool) (*os.File, error) {
	a, e := newRecoveryACL()
	if e != nil {
		return nil, e
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	e = windows.CreateDirectory(p, secureAttributes(a.directory))
	if e != nil && !(allowExisting && e == windows.ERROR_ALREADY_EXISTS) {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.READ_CONTROL|windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	var st windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &st) != nil || st.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || st.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || a.verify(h, true) != nil {
		windows.CloseHandle(h)
		return nil, failure("recovery_acl_unqualified")
	}
	return os.NewFile(uintptr(h), path), nil
}

// NewRecoveryImage opens an exclusive, write-through file with verified private ACL
// before the caller writes any original data. The held handle supports exact disposal.
func NewRecoveryImage(path string) (*os.File, error) {
	a, e := newRecoveryACL()
	if e != nil {
		return nil, e
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL|windows.DELETE, windows.FILE_SHARE_READ, secureAttributes(a.file), windows.CREATE_NEW, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_WRITE_THROUGH, 0)
	if e != nil {
		return nil, e
	}
	if e = a.verify(h, false); e != nil {
		windows.CloseHandle(h)
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}

// DiscardRecoveryHandle marks exactly the already-held object for deletion on close.
func DiscardRecoveryHandle(f *os.File) error {
	disposition := byte(1)
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&disposition)), 1)
}
