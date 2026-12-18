package hostfs

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func openReplacementTemp(root *os.Root, name, src string, old os.FileInfo) (*os.File, error) {
	in, e := root.Open(filepath.Base(src))
	if e != nil {
		return nil, e
	}
	defer in.Close()
	actual, e := in.Stat()
	if e != nil || !os.SameFile(old, actual) {
		return nil, errors.New("replacement source changed")
	}
	parent, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer parent.Close()
	// sys/clonefile.h CLONE_ACL includes the source ACL in the new inode.
	const cloneACL = 0x0004
	if e = unix.Fclonefileat(int(in.Fd()), int(parent.Fd()), name, cloneACL); e != nil {
		return nil, e
	}
	clone, e := root.Lstat(name)
	if e != nil || !clone.Mode().IsRegular() || os.SameFile(old, clone) {
		return nil, errors.New("invalid replacement clone")
	}
	f, e := root.OpenFile(name, os.O_WRONLY, 0)
	if e == nil {
		pinned, err := f.Stat()
		if err == nil && os.SameFile(clone, pinned) {
			e = f.Truncate(0)
		} else {
			e = errors.New("replacement clone changed")
		}
		if e == nil {
			return f, nil
		}
		f.Close()
	}
	if now, err := root.Lstat(name); err == nil && os.SameFile(now, clone) {
		_ = root.Remove(name)
	}
	return nil, e
}
