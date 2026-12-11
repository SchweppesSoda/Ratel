package hostfs

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessCommandContains tests bounded writer indicators through one process handle.
// Only the match leaves this function. Neither the command line nor the image path
// is exposed to the caller or the operation log.
func ProcessCommandContains(h windows.Handle, indicators []string) (bool, error) {
	const capacity = 128 << 10
	buf := make([]byte, capacity)
	var used uint32
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), capacity, &used); err != nil {
		return false, err
	}
	if used < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) || used > capacity {
		return false, errors.New("process command unavailable")
	}
	u := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
	base, start := uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(u.Buffer))
	if u.Buffer == nil || u.Length == 0 || u.Length%2 != 0 || u.Length > u.MaximumLength || start < base || start-base > uintptr(used) || uintptr(u.Length) > uintptr(used)-(start-base) {
		return false, errors.New("process command unverified")
	}
	command := strings.ToLower(strings.ReplaceAll(u.String(), "\\", "/"))
	runtime.KeepAlive(buf)
	for _, s := range indicators {
		if s != "" && strings.Contains(command, s) {
			return true, nil
		}
	}
	return false, nil
}
