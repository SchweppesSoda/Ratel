package hostfs

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DirectoryReader observes the leased namespace through the same transaction.
func (t *FileTransaction) DirectoryReader(path string) (*os.File, error) {
	return t.open(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, nil)
}

// ReserveDirectory claims the first missing path component without publishing
// a directory. Its parent clock is part of the approved transaction footprint.
func (t *FileTransaction) ReserveDirectory(path string) error {
	create := txKernel.NewProc("CreateDirectoryTransactedW")
	if err := create.Find(); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if ok, _, err := create.Call(0, uintptr(unsafe.Pointer(p)), 0, uintptr(t.h)); ok == 0 {
		return err
	}
	return t.RemoveDirectory(path)
}
