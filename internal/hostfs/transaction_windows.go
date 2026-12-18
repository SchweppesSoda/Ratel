package hostfs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var txKernel = windows.NewLazySystemDLL("kernel32.dll")
var txKtm = windows.NewLazySystemDLL("ktmw32.dll")
var txMove = txKernel.NewProc("MoveFileTransactedW")
var txDelete = txKernel.NewProc("DeleteFileTransactedW")
var txRemoveDirectory = txKernel.NewProc("RemoveDirectoryTransactedW")
var txOpen = txKernel.NewProc("CreateFileTransactedW")
var txBegin = txKtm.NewProc("CreateTransaction")
var txCommit = txKtm.NewProc("CommitTransaction")
var txRollback = txKtm.NewProc("RollbackTransaction")

// FileTransaction pins a Windows namespace and publishes an exact set of
// changes. Close rolls back an uncommitted transaction.
type FileTransaction struct {
	h windows.Handle
	// CheckBeforeCommit runs after staging the journal and immediately before
	// publication, while the caller still holds its filesystem guards.
	CheckBeforeCommit func() error
}

func StartFileTransaction() (*FileTransaction, error) {
	for _, p := range []*windows.LazyProc{txMove, txDelete, txOpen, txBegin, txCommit, txRollback} {
		if e := p.Find(); e != nil {
			return nil, e
		}
	}
	h, _, e := txBegin.Call(0, 0, 0, 0, 0, 0, 0)
	if h == 0 || windows.Handle(h) == windows.InvalidHandle {
		return nil, e
	}
	return &FileTransaction{h: windows.Handle(h)}, nil
}
func (t *FileTransaction) Close() {
	if t.h != 0 {
		txRollback.Call(uintptr(t.h))
		windows.CloseHandle(t.h)
		t.h = 0
	}
}
func (t *FileTransaction) Commit() error {
	if t.CheckBeforeCommit != nil {
		if err := t.CheckBeforeCommit(); err != nil {
			return err
		}
	}
	ok, _, e := txCommit.Call(uintptr(t.h))
	if ok == 0 {
		return e
	}
	windows.CloseHandle(t.h)
	t.h = 0
	return nil
}
func (t *FileTransaction) move(a, b string) error {
	aa, e := windows.UTF16PtrFromString(a)
	if e != nil {
		return e
	}
	bb, e := windows.UTF16PtrFromString(b)
	if e != nil {
		return e
	}
	ok, _, e := txMove.Call(uintptr(unsafe.Pointer(aa)), uintptr(unsafe.Pointer(bb)), 0, 0, 0, uintptr(t.h))
	if ok == 0 {
		return e
	}
	return nil
}

// FreezeNames requires approval for the directory and its parent's timestamp
// changes, which NTFS can preserve even when the transaction is rolled back.
func (t *FileTransaction) FreezeNames(dir string) error {
	return t.FreezeNamesAfterWriter(dir, nil)
}

// A child process may still be releasing a descendant handle. Retry only
// the first rename, while the caller's name watch proves no intervening
// additions or removals. A failed move back always requires rollback.
func (t *FileTransaction) FreezeNamesAfterWriter(dir string, check func() error) error {
	var rnd [16]byte
	if _, e := rand.Read(rnd[:]); e != nil {
		return e
	}
	side := filepath.Join(filepath.Dir(dir), ".ratel-lease-"+hex.EncodeToString(rnd[:]))
	deadline := time.Now().Add(2 * time.Second)
	for {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		err := t.move(dir, side)
		if err == nil {
			return t.move(side, dir)
		}
		busy := errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
		if check == nil || !busy || time.Now().After(deadline) {
			return fmt.Errorf("could not hold original directory membership: %w", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// NewPrivateFile creates a transaction member readable only by its owner.
func (tx *FileTransaction) NewPrivateFile(path string) (*os.File, error) {
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return nil, e
	}
	sd, e := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if e != nil {
		return nil, e
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	return tx.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.CREATE_NEW, &sa)
}

func (t *FileTransaction) Open(path string, access, create uint32, security *windows.SecurityAttributes) (*os.File, error) {
	return t.open(path, access, 0, create, windows.FILE_FLAG_WRITE_THROUGH, security)
}

// OpenDirectory enlists the directory for deletion or rename before checking
// its ID. Share-delete lets the same transaction rename the bound object.
func (t *FileTransaction) OpenDirectory(path string) (*os.File, error) {
	return t.open(path, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, nil)
}

// ProtectReader permits revalidation reads but denies writers and replacement.
func (t *FileTransaction) ProtectReader(path string) (*os.File, error) {
	return t.open(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, windows.OPEN_EXISTING, 0, nil)
}

// OpenJournal permits observers to read the last committed checkpoint while
// denying concurrent writes and replacement of the journal file.
func (t *FileTransaction) OpenJournal(path string) (*os.File, error) {
	return t.open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, windows.OPEN_EXISTING, windows.FILE_FLAG_WRITE_THROUGH, nil)
}

func (t *FileTransaction) open(path string, access, share, create, flags uint32, security *windows.SecurityAttributes) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, _, e := txOpen.Call(uintptr(unsafe.Pointer(p)), uintptr(access), uintptr(share), uintptr(unsafe.Pointer(security)), uintptr(create), uintptr(flags|windows.FILE_FLAG_OPEN_REPARSE_POINT), 0, uintptr(t.h), 0, 0)
	if h == 0 || windows.Handle(h) == windows.InvalidHandle {
		return nil, e
	}
	return os.NewFile(h, path), nil
}
func (t *FileTransaction) Remove(path string) error {
	return t.remove(path, txDelete)
}

// RemoveDirectory fails if the transacted directory has any child left.
func (t *FileTransaction) RemoveDirectory(path string) error {
	if err := txRemoveDirectory.Find(); err != nil {
		return err
	}
	return t.remove(path, txRemoveDirectory)
}

func (t *FileTransaction) remove(path string, proc *windows.LazyProc) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	ok, _, e := proc.Call(uintptr(unsafe.Pointer(p)), uintptr(t.h))
	if ok == 0 {
		return e
	}
	return nil
}
func (t *FileTransaction) Reserve(path string) error {
	f, e := t.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.CREATE_NEW, nil)
	if e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return t.Remove(path)
}

// CheckStreams rejects data outside the unnamed stream covered by a digest.
func CheckStreams(f *os.File, dir bool) error {
	var stream [8192]uint64 // FileStreamInformation requires eight-byte alignment.
	err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileStreamInfo, (*byte)(unsafe.Pointer(&stream[0])), uint32(unsafe.Sizeof(stream)))
	if dir && errors.Is(err, windows.ERROR_HANDLE_EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	item := (*struct {
		Next, NameBytes  uint32
		Bytes, Allocated int64
		Name             [1]uint16
	})(unsafe.Pointer(&stream[0]))
	if item.Next == 0 && item.NameBytes <= 128 && item.NameBytes%2 == 0 {
		s := windows.UTF16ToString(unsafe.Slice(&item.Name[0], int(item.NameBytes/2)))
		if s == "::$DATA" || dir && s == "" {
			return nil
		}
	}
	return errors.New("alternate_stream_unqualified")
}
