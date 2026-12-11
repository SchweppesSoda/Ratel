package hostfs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func fileAttributes(f *os.File) (map[string][]byte, error) {
	fd := int(f.Fd())
	names := make([]byte, 65536)
	n, e := unix.Flistxattr(fd, names)
	if e != nil {
		return nil, e
	}
	r := map[string][]byte{}
	for _, name := range strings.Split(string(names[:n]), "\x00") {
		if name == "" {
			continue
		}
		data := make([]byte, 65536)
		count, err := unix.Fgetxattr(fd, name, data)
		if err != nil {
			return nil, err
		}
		r[name] = data[:count]
	}
	return r, nil
}

func openReplacementTemp(root *os.Root, name, src string, old os.FileInfo) (*os.File, error) {
	in, e := root.Open(filepath.Base(src))
	if e != nil {
		return nil, e
	}
	defer in.Close()
	orig, e := in.Stat()
	if e != nil || !os.SameFile(orig, old) {
		return nil, errors.New("replacement source changed")
	}
	attrs, e := fileAttributes(in)
	if e != nil {
		return nil, e
	}
	out, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	clone, e := out.Stat()
	if e != nil {
		out.Close()
		return nil, e
	}
	failed := func(err error) (*os.File, error) {
		out.Close()
		if now, er := root.Lstat(name); er == nil && os.SameFile(now, clone) {
			_ = root.Remove(name)
		}
		return nil, err
	}
	owner := orig.Sys().(*syscall.Stat_t)
	next := clone.Sys().(*syscall.Stat_t)
	if next.Uid != owner.Uid || next.Gid != owner.Gid {
		if e = out.Chown(int(owner.Uid), int(owner.Gid)); e != nil {
			return failed(e)
		}
	}
	defaults, e := fileAttributes(out)
	if e != nil {
		return failed(e)
	}
	for key := range defaults {
		if _, ok := attrs[key]; !ok {
			if e = unix.Fremovexattr(int(out.Fd()), key); e != nil {
				return failed(e)
			}
		}
	}
	for key, value := range attrs {
		if prior, ok := defaults[key]; ok && bytes.Equal(prior, value) {
			continue
		}
		if key != "system.posix_acl_access" && !strings.HasPrefix(key, "user.") {
			return failed(errors.New("unproven replacement file security attribute"))
		}
		if e = unix.Fsetxattr(int(out.Fd()), key, value, 0); e != nil {
			return failed(e)
		}
	}
	return out, nil
}
