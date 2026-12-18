package maintenance

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Read the tag, file identity, raw substitute name and timestamp from the
// link itself. os.Readlink on Windows drops the namespace prefix recorded by Python.
func bundleLink(path string) (object, bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, false, err
	}
	handle, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, false, err
	}
	defer windows.CloseHandle(handle)
	return readBundleLink(handle)
}

func readBundleLink(handle windows.Handle) (object, bool, error) {
	var st windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &st); err != nil {
		return nil, false, err
	}
	var id struct {
		Volume uint64
		ID     [16]byte
	}
	if err := windows.GetFileInformationByHandleEx(handle, 18, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id))); err != nil {
		return nil, false, err
	}
	for i := 0; i < 8; i++ {
		id.ID[i], id.ID[15-i] = id.ID[15-i], id.ID[i]
	}
	ino := new(big.Int).SetBytes(id.ID[:])
	if ino.Sign() == 0 {
		return nil, false, errors.New("bundle_filesystem_identity_unavailable")
	}
	buf := make([]byte, 16<<10)
	var n uint32
	if err := windows.DeviceIoControl(handle, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return nil, false, err
	}
	if n < 16 {
		return nil, false, errors.New("bundle_reference_pointer_unknown")
	}
	var start int
	switch binary.LittleEndian.Uint32(buf) {
	case 0xa0000003:
		start = 16
	case 0xa000000c:
		start = 20
	default:
		return nil, false, errors.New("bundle_reference_pointer_unknown")
	}
	offset := int(binary.LittleEndian.Uint16(buf[8:]))
	size := int(binary.LittleEndian.Uint16(buf[10:]))
	if size == 0 || (offset|size)&1 != 0 || start+offset+size > int(n) {
		return nil, false, errors.New("bundle_reference_pointer_unknown")
	}
	sub := buf[start+offset : start+offset+size]
	characters := make([]uint16, len(sub)/2)
	for i := range characters {
		characters[i] = binary.LittleEndian.Uint16(sub[2*i:])
	}
	target := string(utf16.Decode(characters))
	if strings.HasPrefix(target, `\??\`) {
		target = `\\?\` + target[4:]
	}
	if strings.ContainsRune(target, 0) {
		return nil, false, syscall.EINVAL
	}
	isDirectory := st.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	return object{"identity": []any{id.Volume, json.Number(ino.String())}, "mtime_ns": st.LastWriteTime.Nanoseconds(), "target": target, "directory": isDirectory}, binary.LittleEndian.Uint32(buf) == 0xa000000c, nil
}
