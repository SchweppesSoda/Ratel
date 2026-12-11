package agy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

// Read only a generic runtime's command line to distinguish configured frontend
// writers. The command is never returned, stored in a receipt or logged.
func genericWriter(pid uint32, guarded []string) error {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return failure("frontend_census_unverified")
	}
	defer windows.CloseHandle(h)
	matched, e := hostfs.ProcessCommandContains(h, guarded)
	if e != nil {
		return failure("frontend_census_unverified")
	}
	if matched {
		return failure("frontend_writer_running")
	}
	return nil
}
func windowsClosed(a approved) error {
	roots := []string{"t3code", "paseo"}
	guards, ok := objectsIn(a.plan["guard_sources"])
	if !ok {
		return failure("guard_source_changed")
	}
	for _, g := range guards {
		root := strings.ToLower(filepath.ToSlash(asText(g["root"])))
		if root == "" {
			return failure("frontend_census_unverified")
		}
		roots = append(roots, root)
	}
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return failure("writer_census_unverified")
	}
	defer windows.CloseHandle(h)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	count := 0
	binary := strings.ToLower(filepath.Base(a.runtime))
	for e = windows.Process32First(h, &entry); e == nil; e = windows.Process32Next(h, &entry) {
		count++
		if count > 10000 {
			return failure("writer_census_unverified")
		}
		if entry.ProcessID == uint32(os.Getpid()) {
			continue
		}
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if name == "" {
			return failure("writer_census_unverified")
		}
		if name == binary || name == "agy" || name == "agy.exe" || name == "antigravity" || name == "antigravity.exe" || name == "agy_acp_server.exe" || name == "localharness_external.exe" {
			return failure("writer_running")
		}
		if strings.HasPrefix(name, "t3 code") || strings.HasPrefix(name, "t3code") || strings.HasPrefix(name, "paseo") {
			return failure("frontend_writer_running")
		}
		switch name {
		case "node", "node.exe", "bun", "bun.exe", "deno", "deno.exe", "electron", "electron.exe":
			if err := genericWriter(entry.ProcessID, roots); err != nil {
				return err
			}
		}
	}
	if count == 0 || !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return failure("writer_census_unverified")
	}
	return nil
}
