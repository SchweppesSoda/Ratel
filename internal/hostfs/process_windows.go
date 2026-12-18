package hostfs

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// InspectProcessImages supplies only PIDs and lower-case basenames. Consumers
// decide which images matter and which (if any) process they own.
func InspectProcessImages(unverified error, check func(uint32, string) error) error {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return unverified
	}
	defer windows.CloseHandle(h)
	read := windows.Process32First
	return walkImages(unverified, func(row *windows.ProcessEntry32) error {
		err := read(h, row)
		read = windows.Process32Next
		return err
	}, check)
}

func walkImages(unverified error, next func(*windows.ProcessEntry32) error, check func(uint32, string) error) error {
	var row windows.ProcessEntry32
	row.Size = uint32(unsafe.Sizeof(row))
	for count := 0; ; count++ {
		err := next(&row)
		if count > 0 && errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil
		}
		if err != nil || count >= 10000 {
			return unverified
		}
		name := strings.ToLower(windows.UTF16ToString(row.ExeFile[:]))
		if name == "" {
			return unverified
		}
		if err := check(row.ProcessID, name); err != nil {
			return err
		}
	}
}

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
