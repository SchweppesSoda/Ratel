package maintenance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

func runtimeMatches(pid uint32, name string, indicators []string) (bool, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var image [32768]uint16
	size := uint32(len(image))
	if err := windows.QueryFullProcessImageName(h, 0, &image[0], &size); err != nil {
		return false, err
	}
	if size == 0 || !strings.EqualFold(filepath.Base(windows.UTF16ToString(image[:size])), name) {
		return false, errors.New("process image changed")
	}
	executable := strings.ToLower(filepath.ToSlash(windows.UTF16ToString(image[:size])))
	for _, indicator := range indicators {
		if strings.Contains(executable, indicator) {
			return true, nil
		}
	}
	return hostfs.ProcessCommandContains(h, indicators)
}

func t3MaintenanceClosed(root string) error {
	unverified := errors.New("t3code_writer_census_unverified")
	running := errors.New("t3code_writer_running")
	indicators := []string{"t3code", strings.ToLower(filepath.ToSlash(root))}
	return inspectProcesses(unverified, func(pid uint32, name string) error {
		if strings.HasPrefix(name, "t3 code") || strings.HasPrefix(name, "t3code") {
			return running
		}
		switch name {
		case "node", "node.exe", "bun", "bun.exe", "deno", "deno.exe", "electron", "electron.exe":
			match, e := runtimeMatches(pid, name, indicators)
			if e != nil {
				return unverified
			}
			if match {
				return running
			}
		}
		return nil
	})
}

func inspectProcesses(unverified error, check func(uint32, string) error) error {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return unverified
	}
	defer windows.CloseHandle(h)
	var row windows.ProcessEntry32
	row.Size = uint32(unsafe.Sizeof(row))
	count := 0
	for err = windows.Process32First(h, &row); err == nil; err = windows.Process32Next(h, &row) {
		count++
		if count > 10000 {
			return unverified
		}
		if row.ProcessID == uint32(os.Getpid()) {
			continue
		}
		name := strings.ToLower(windows.UTF16ToString(row.ExeFile[:]))
		if name == "" {
			return unverified
		}
		if e := check(row.ProcessID, name); e != nil {
			return e
		}
	}
	if count == 0 || !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return unverified
	}
	return nil
}
