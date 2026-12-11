package hostfs

import (
	"os"

	"golang.org/x/sys/windows"
)

// OpenDirectoryListing reads names through the same transaction and handle
// that proves the directory identity. A second, non-transacted path lookup
// may see a different namespace while nested directories are enlisted.
func (t *FileTransaction) OpenDirectoryListing(path string) (*os.File, error) {
	return t.open(path, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, nil)
}
