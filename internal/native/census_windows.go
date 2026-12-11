//go:build windows

package native

import (
	"errors"
	"golang.org/x/sys/windows"
	"strings"
	"unsafe"
)

// desktopClosure reads image names only. The presence of a supported client
// with an unproven profile keeps the operation unknown for this store.
func desktopClosure() error { return desktopClosureExcept(0) }

// A child is eligible for exclusion only while Ratel holds its process and
// the approved executable, after checking both file identity and contents.
func desktopClosureExcept(ownedPID int) error {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(h, &entry); err == nil; err = windows.Process32Next(h, &entry) {
		if ownedPID > 0 && entry.ProcessID == uint32(ownedPID) {
			continue
		}
		switch strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])) {
		case "codex.exe", "cindy.exe", "chatgpt.exe":
			return errors.New("a supported client is running and its physical profile could not be established")
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil
	}
	return err
}
