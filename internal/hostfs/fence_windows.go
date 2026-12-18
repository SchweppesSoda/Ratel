package hostfs

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// OpenReadLease denies writes and replacement. Callers still need to
// qualify the object and protect its parent namespace separately.
func OpenReadLease(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// FenceDirectory pins each component against rename while named Windows APIs
// access files. Attribute-only handles do not enforce rename sharing checks.
func FenceDirectory(dir string) (func(), error) {
	if Local(dir) == "" {
		return nil, errors.New("unsafe output directory")
	}
	var names []string
	for p := dir; ; p = filepath.Dir(p) {
		names = append(names, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	slices.Reverse(names)
	var opened []*os.File
	closeAll := func() {
		for _, f := range opened {
			f.Close()
		}
	}
	for _, p := range names {
		before := NewProbe().Inspect(p, "directory fence", "dir")
		if before.Info == nil {
			closeAll()
			return nil, errors.New("directory fence unavailable")
		}
		path, e := syscall.UTF16PtrFromString(p)
		if e != nil {
			closeAll()
			return nil, e
		}
		h, e := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if e != nil {
			closeAll()
			return nil, e
		}
		f := os.NewFile(uintptr(h), p)
		opened = append(opened, f)
		var info syscall.ByHandleFileInformation
		if e = syscall.GetFileInformationByHandle(h, &info); e != nil || info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			closeAll()
			return nil, errors.New("directory fence redirected")
		}
		st, e := f.Stat()
		if e != nil || !st.IsDir() || !os.SameFile(before.Info, st) {
			closeAll()
			return nil, errors.New("directory fence changed")
		}
	}
	return closeAll, nil
}

func publishClaim(root *os.Root, dir, tmp, name string) error {
	old, e := syscall.UTF16PtrFromString(filepath.Join(dir, tmp))
	if e != nil {
		return e
	}
	next, e := syscall.UTF16PtrFromString(filepath.Join(dir, name))
	if e != nil {
		return e
	}
	return syscall.MoveFile(old, next)
}
