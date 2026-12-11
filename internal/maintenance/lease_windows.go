package maintenance

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

type leases struct {
	handles map[string]*os.File
	parents map[string]func()
	queue   *hostfs.FileTransaction
	staged  map[string]bool
}

func newLeases() *leases {
	return &leases{handles: map[string]*os.File{}, parents: map[string]func(){}, staged: map[string]bool{}}
}
func (l *leases) close() error {
	var out error
	if l.queue != nil {
		l.queue.Close()
		l.queue = nil
	}
	for key, f := range l.handles {
		out = errors.Join(out, f.Close())
		delete(l.handles, key)
	}
	for key, release := range l.parents {
		release()
		delete(l.parents, key)
	}
	return out
}
func heldProof(f *os.File, want object) error {
	id, valid := hostfs.OpenIdentity(f)
	if !valid || id.Links != 1 || !eq(want["identity"], jsonID(id)) {
		return errors.New("held_file_evidence_changed")
	}
	if err := hostfs.CheckStreams(f, false); err != nil {
		return err
	}
	st, e := f.Stat()
	if e != nil {
		return e
	}
	size, ok := count(want["size"])
	mode, modOK := count(want["mode"])
	mtime, timeOK := count(want["mtime_ns"])
	if !st.Mode().IsRegular() || !ok || !modOK || !timeOK || size < 0 || size > byteBudget || size != st.Size() || int64(permissions(st)) != mode || st.ModTime().UnixNano() != mtime {
		return errors.New("held_file_evidence_changed")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	hash := sha256.New()
	if size > 0 {
		copied, e := io.Copy(hash, io.LimitReader(f, size+1))
		if e != nil {
			return e
		}
		if copied != size {
			return errors.New("held_file_evidence_changed")
		}
	}
	if value(want["sha256"]) != fmt.Sprintf("%x", hash.Sum(nil)) {
		return errors.New("held_file_evidence_changed")
	}
	after, e := f.Stat()
	if e != nil || after.Size() != st.Size() || after.ModTime() != st.ModTime() || after.Mode() != st.Mode() {
		return errors.New("held_file_evidence_changed")
	}
	return nil
}
func (l *leases) acquire(root string, proof object, remove bool) error {
	rel := value(proof["path"])
	path, e := checked(root, rel)
	if e != nil {
		return e
	}
	if l.handles[rel] != nil {
		return errors.New("duplicate_file_lease")
	}
	if remove && l.queue != nil && strings.HasPrefix(rel, wbCrashDir+"/") {
		return l.stageFile(path, proof)
	}
	dir := filepath.Dir(path)
	if l.parents[dir] == nil {
		release, e := hostfs.FenceDirectory(dir)
		if e != nil {
			return e
		}
		l.parents[dir] = release
	}
	if remove && l.queue != nil {
		return l.stageFile(path, proof)
	}
	ptr, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	access := uint32(syscall.GENERIC_READ)
	if remove {
		access |= 0x10000
	}
	handle, e := syscall.CreateFile(ptr, access, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(handle), path)
	l.handles[rel] = f
	return heldProof(f, proof)
}

func (l *leases) stageFile(path string, proof object) error {
	f, err := l.queue.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
	if err != nil {
		return err
	}
	if err = errors.Join(heldProof(f, proof), f.Close()); err != nil {
		return err
	}
	if err = l.queue.Remove(path); err != nil {
		return err
	}
	l.staged[value(proof["path"])] = true
	return nil
}

var setFileInfo = syscall.NewLazyDLL("kernel32").NewProc("SetFileInformationByHandle")

func (l *leases) dispose(proof object) error {
	if l.staged[value(proof["path"])] {
		return nil
	}
	f := l.handles[value(proof["path"])]
	if f == nil {
		return errors.New("held_file_evidence_changed")
	}
	if e := heldProof(f, proof); e != nil {
		return e
	}
	yes := uint32(1)
	n, _, e := setFileInfo.Call(f.Fd(), 4, uintptr(unsafe.Pointer(&yes)), unsafe.Sizeof(yes))
	if n == 0 {
		return e
	}
	return nil
}

var diskFree = syscall.NewLazyDLL("kernel32").NewProc("GetDiskFreeSpaceExW")

func freeBytes(path string) (int64, bool) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return 0, false
	}
	var free uint64
	n, _, _ := diskFree.Call(uintptr(unsafe.Pointer(p)), 0, 0, uintptr(unsafe.Pointer(&free)))
	return int64(free), n != 0
}
