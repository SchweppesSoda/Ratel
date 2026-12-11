//go:build windows

package skillmgr

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var infoEx = kernel.NewProc("GetFileInformationByHandleEx")
var lockEx = kernel.NewProc("LockFileEx")
var moveEx = kernel.NewProc("MoveFileExW")
var finalPath = kernel.NewProc("GetFinalPathNameByHandleW")

func physicalPath(path string) (string, error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return "", e
	}
	h, e := syscall.CreateFile(p, 0x80, 7, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if e != nil {
		return "", e
	}
	defer syscall.CloseHandle(h)
	var buf [32768]uint16
	n, _, err := finalPath.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if n == 0 {
		return "", err
	}
	if n >= uintptr(len(buf)) {
		return "", fmt.Errorf("resolved path too long: %s", path)
	}
	raw := syscall.UTF16ToString(buf[:n])
	if strings.HasPrefix(raw, "\\\\?\\UNC\\") {
		return "\\\\" + raw[8:], nil
	}
	return strings.TrimPrefix(raw, "\\\\?\\"), nil
}
func pathID(path string, st os.FileInfo) (uint64, *big.Int, string, uint32, error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return 0, nil, "", 0, e
	}
	h, e := syscall.CreateFile(p, 0x80, 7, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return 0, nil, "", 0, e
	}
	defer syscall.CloseHandle(h)
	var id struct {
		Vol uint64
		ID  [16]byte
	}
	r, _, err := infoEx.Call(uintptr(h), 18, uintptr(unsafe.Pointer(&id)), unsafe.Sizeof(id))
	if r == 0 {
		return 0, nil, "", 0, err
	}
	for i, j := 0, 15; i < j; i, j = i+1, j-1 {
		id.ID[i], id.ID[j] = id.ID[j], id.ID[i]
	}
	kind := "file"
	mode := uint32(0100000) | uint32(st.Mode().Perm())
	if st.IsDir() {
		kind = "directory"
		mode = 0040000 | uint32(st.Mode().Perm())
	}
	if st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		var attr struct{ Flags, Tag uint32 }
		r, _, err = infoEx.Call(uintptr(h), 9, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr))
		if r == 0 {
			return 0, nil, "", 0, err
		}
		switch attr.Tag {
		case 0xa0000003:
			kind = "junction"
			mode = 0040777
		case 0xa000000c:
			kind = "symlink"
			mode = 0120777
		default:
			kind = "reparse"
		}
	} else if st.Mode()&os.ModeIrregular != 0 {
		kind = "reparse"
	} else if !st.Mode().IsRegular() && !st.IsDir() {
		kind = "other"
	}
	if kind == "file" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".exe", ".com", ".bat", ".cmd":
			mode |= 0111
		}
	}
	return id.Vol, new(big.Int).SetBytes(id.ID[:]), kind, mode, nil
}
func lockFile(f *os.File) error {
	var ov syscall.Overlapped
	r, _, e := lockEx.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if r == 0 {
		return e
	}
	return nil
}
func replaceFile(from, to string) error {
	a, e := syscall.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	b, e := syscall.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	// A concurrent journal reader can briefly obstruct a replacement even
	// when it permits delete sharing. Retry the publication only while both
	// original file identities are still present, never the deployment step.
	before, e := fingerprint(to)
	if e != nil {
		return e
	}
	temp, e := fingerprint(from)
	if e != nil {
		return e
	}
	for attempt := 0; ; attempt++ {
		r, _, err := moveEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 9)
		if r != 0 {
			return nil
		}
		if attempt >= 4 || err != syscall.ERROR_ACCESS_DENIED && err != syscall.Errno(32) {
			return err
		}
		time.Sleep((1 << attempt) * 5 * time.Millisecond)
		current, check := fingerprint(to)
		staged, checkTemp := fingerprint(from)
		if check != nil || checkTemp != nil || !same(current, before) || !same(temp, staged) {
			return err
		}
	}
}
