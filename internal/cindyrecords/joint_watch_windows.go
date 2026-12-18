package cindyrecords

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

// The profile has an open-ended set of possible database and backup names.
// Arm a single, non-recursive request before enumerating those names. Even a
// transient rename, an overflow or a failed request invalidates the approval.
// A child Codex home can still create its own WAL and lock files.
type cindyNameWatch struct {
	dir   windows.Handle
	event windows.Overlapped
	buf   [4096]byte
	pin   runtime.Pinner
}

func watchCindyNames(root string) (*cindyNameWatch, error) {
	return watchCindyDirectory(root, false)
}

// For location-only approval a native row, title or rollout appearing
// anywhere in the selected Home invalidates the original negative scan.
func watchCindyDirectory(root string, native bool) (*cindyNameWatch, error) {
	path, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	dir, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	w := &cindyNameWatch{dir: dir}
	w.event.HEvent, err = windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(dir)
		return nil, err
	}
	w.pin.Pin(w)
	filter := uint32(windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME)
	if native {
		filter |= windows.FILE_NOTIFY_CHANGE_LAST_WRITE | windows.FILE_NOTIFY_CHANGE_SIZE
	}
	err = windows.ReadDirectoryChanges(dir, &w.buf[0], uint32(len(w.buf)), native,
		filter, nil, &w.event, 0)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		w.pin.Unpin()
		windows.CloseHandle(w.event.HEvent)
		windows.CloseHandle(dir)
		return nil, err
	}
	return w, nil
}

func (w *cindyNameWatch) check() error {
	if w == nil {
		return nil
	}
	var size uint32
	if !errors.Is(windows.GetOverlappedResult(w.dir, &w.event, &size, false), windows.ERROR_IO_INCOMPLETE) {
		return bad("cindy_joint_profile_membership_changed")
	}
	return nil
}

func (w *cindyNameWatch) close() {
	windows.CancelIoEx(w.dir, &w.event)
	var size uint32
	windows.GetOverlappedResult(w.dir, &w.event, &size, true)
	w.pin.Unpin()
	windows.CloseHandle(w.event.HEvent)
	windows.CloseHandle(w.dir)
}

// Pin the path up to the first absent component of the historical registry.
// Reserving that name also prevents creating a directory in its place.
func guardCindyRegistry(tx *hostfs.FileTransaction, root string, registry doc) (func(), error) {
	path := str(registry["path"])
	if path == "" {
		return hostfs.FenceDirectory(root)
	}
	for {
		parent := filepath.Dir(path)
		if parent == path {
			return nil, bad("cindy_joint_account_registry_unqualified")
		}
		if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
			path = parent
			continue
		} else if err != nil {
			return nil, err
		}
		release, err := hostfs.FenceDirectory(parent)
		if err != nil {
			return nil, err
		}
		if registry["absent"] == true {
			if err = tx.Reserve(path); err != nil {
				release()
				return nil, err
			}
		}
		return release, nil
	}
}
