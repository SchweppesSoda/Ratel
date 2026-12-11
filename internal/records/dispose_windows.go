//go:build windows

package records

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const nativeDisposal = true

var disposition = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

type pinnedNode struct {
	spec   nativeNode
	handle *os.File
}

func pinNode(n nativeNode) (*pinnedNode, error) {
	info, exists, e := observe(n.path, "")
	if e != nil || !exists || info.IsDir() != n.directory {
		return nil, errors.New("approved node is missing or has changed type")
	}
	p, e := syscall.UTF16PtrFromString(n.path)
	if e != nil {
		return nil, e
	}
	// Without DELETE or WRITE sharing the approved file cannot be replaced
	// or modified while the digest and delete disposition are checked.
	const deleteRight = 0x00010000
	access := uint32(0x80 | deleteRight)
	if !n.directory {
		access |= syscall.GENERIC_READ
	}
	handle, e := syscall.CreateFile(p, access, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(handle), n.path)
	if f == nil {
		syscall.CloseHandle(handle)
		return nil, errors.New("failed to retain session handle")
	}
	fail := func(e error) (*pinnedNode, error) { f.Close(); return nil, e }
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		return fail(errors.New("approved identity changed before handle acquisition"))
	}
	id, ok := hostfs.Identity(n.path, opened)
	if !ok || !n.directory && id.Links != 1 {
		return fail(errors.New("approved node has an unqualified identity or another hardlink"))
	}
	mode, ctime, attr := unixMeta(opened)
	observed := doc{"dev": id.Device, "ino": json.Number(id.File), "mode": mode, "size": opened.Size(), "mtime_ns": opened.ModTime().UnixNano(), "ctime_ns": ctime, "file_attributes": attr}
	if hashJSON(observed) != hashJSON(n.stat) {
		return fail(errors.New("held session node differs from approved file metadata"))
	}
	if !n.directory {
		h := sha256.New()
		if _, e = io.Copy(h, f); e != nil {
			return fail(e)
		}
		if hex.EncodeToString(h.Sum(nil)) != n.digest {
			return fail(errors.New("held session content differs from approval"))
		}
	}
	return &pinnedNode{n, f}, nil
}
func (p *pinnedNode) close() error {
	if p.handle == nil {
		return nil
	}
	f := p.handle
	p.handle = nil
	return f.Close()
}
func (p *pinnedNode) remove() error {
	if p.handle == nil {
		return errors.New("session handle is closed")
	}
	// FILE_DISPOSITION_INFO uses a BOOLEAN. Windows refuses a nonempty
	// directory, so a new neighboring entry can never be erased recursively.
	value := byte(1)
	ok, _, e := disposition.Call(p.handle.Fd(), 4, uintptr(unsafe.Pointer(&value)), 1)
	if ok == 0 {
		return fmt.Errorf("native session disposition was refused: %w", e)
	}
	return p.close()
}
