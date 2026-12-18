package skillmgr

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
)

func createLink(src, dst string) error {
	// A mount point reparse buffer contains two UTF-16 names with their own
	// NUL terminators. Set it on the previously nonexistent directory only.
	if !filepath.IsAbs(src) || strings.HasPrefix(src, `\\`) {
		return fmt.Errorf("unsupported junction source %s", src)
	}
	sub := utf16.Encode([]rune(`\??\` + src))
	printName := utf16.Encode([]rune(src))
	chars := append(append(append(sub, 0), printName...), 0)
	n := 16 + 2*len(chars)
	if n > 16384 {
		return fmt.Errorf("junction target path too long")
	}
	buf := make([]byte, n)
	binary.LittleEndian.PutUint32(buf, 0xa0000003)
	binary.LittleEndian.PutUint16(buf[4:], uint16(n-8))
	binary.LittleEndian.PutUint16(buf[10:], uint16(2*len(sub)))
	binary.LittleEndian.PutUint16(buf[12:], uint16(2*(len(sub)+1)))
	binary.LittleEndian.PutUint16(buf[14:], uint16(2*len(printName)))
	for i, c := range chars {
		binary.LittleEndian.PutUint16(buf[16+2*i:], c)
	}
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	p, e := syscall.UTF16PtrFromString(dst)
	if e != nil {
		return e
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(h)
	var returned uint32
	return syscall.DeviceIoControl(h, 0x900a4, &buf[0], uint32(len(buf)), nil, 0, &returned, nil)
}
