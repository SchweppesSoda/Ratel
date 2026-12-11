package agy

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
	"golang.org/x/sys/windows"
)

type fileLease struct {
	f       *os.File
	release func()
	proof   object
}

func (l *fileLease) close() error {
	if l == nil {
		return nil
	}
	var e error
	if l.f != nil {
		e = l.f.Close()
		l.f = nil
	}
	if l.release != nil {
		l.release()
		l.release = nil
	}
	return e
}
func openLease(root string, proof object, access, share uint32) (*fileLease, error) {
	rel := asText(proof["path"])
	if !relative(rel) || hostfs.Local(root) == "" {
		return nil, failure("scope_invalid")
	}
	path := join(root, filepath.FromSlash(rel))
	release, e := hostfs.FenceDirectory(filepath.Dir(path))
	if e != nil {
		return nil, failure("file_lease_unavailable")
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		release()
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		release()
		return nil, failure("file_lease_unavailable")
	}
	l := &fileLease{os.NewFile(uintptr(h), path), release, proof}
	if e = maintenance.VerifyHeldFile(l.f, proof); e != nil {
		l.close()
		return nil, failure("file_lease_identity_changed")
	}
	return l, nil
}
func readLease(f *os.File, limit int64) ([]byte, error) {
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > limit {
		return nil, failure("file_lease_unverified")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return nil, e
	}
	b, e := io.ReadAll(io.LimitReader(f, st.Size()+1))
	if e != nil || int64(len(b)) != st.Size() {
		return nil, failure("file_lease_unverified")
	}
	return b, nil
}
func writeLease(f *os.File, body []byte) error {
	return writeObserved(f, body, nil)
}
func writeObserved(f *os.File, body []byte, observed func() error) error {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	n, e := f.Write(body)
	if n > 0 && observed != nil {
		if err := observed(); err != nil {
			return err
		}
	}
	if e != nil || n != len(body) {
		return failure("shared_write_unverified")
	}
	if e = f.Truncate(int64(len(body))); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	actual, e := readLease(f, maxFile)
	if e != nil || contentTag(actual) != contentTag(body) {
		return failure("shared_write_unverified")
	}
	return nil
}
func removeEmpty(root string, proof object) error {
	rel := asText(proof["path"])
	if !relative(rel) {
		return failure("scope_invalid")
	}
	path := join(root, filepath.FromSlash(rel))
	unlock, e := hostfs.FenceDirectory(filepath.Dir(path))
	if e != nil {
		return failure("directory_lease_unavailable")
	}
	defer unlock()
	known := hostfs.NewProbe().Inspect(path, "Antigravity", "dir")
	if known.Info == nil {
		return failure("directory_lease_unavailable")
	}
	frozen, entries, e := namesIn(root, rel)
	if e != nil || len(entries) != 0 || !equal(frozen["identity"], proof["identity"]) {
		return failure("artifact_directory_changed")
	}
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	h, e := windows.CreateFile(ptr, windows.GENERIC_READ|windows.DELETE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return failure("directory_lease_unavailable")
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var info windows.ByHandleFileInformation
	st, e := f.Stat()
	if e != nil || !os.SameFile(known.Info, st) || !st.IsDir() || windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return failure("artifact_directory_changed")
	}
	yes := uint32(1)
	if e = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&yes)), uint32(unsafe.Sizeof(yes))); e != nil {
		return failure("directory_disposition_failed")
	}
	return nil
}
func dropAll(leases []*fileLease) error {
	var e error
	for i := len(leases) - 1; i >= 0; i-- {
		e = errors.Join(e, leases[i].close())
	}
	return e
}
