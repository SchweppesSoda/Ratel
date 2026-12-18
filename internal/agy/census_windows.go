package agy

import (
	"os"
	"path/filepath"
	"strings"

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
	binary := strings.ToLower(filepath.Base(a.runtime))
	return hostfs.InspectProcessImages(failure("writer_census_unverified"), func(pid uint32, name string) error {
		if pid == uint32(os.Getpid()) {
			return nil
		}
		if name == binary || name == "agy" || name == "agy.exe" || name == "antigravity" || name == "antigravity.exe" || name == "agy_acp_server.exe" || name == "localharness_external.exe" {
			return failure("writer_running")
		}
		if strings.HasPrefix(name, "t3 code") || strings.HasPrefix(name, "t3code") || strings.HasPrefix(name, "paseo") {
			return failure("frontend_writer_running")
		}
		switch name {
		case "node", "node.exe", "bun", "bun.exe", "deno", "deno.exe", "electron", "electron.exe":
			return genericWriter(pid, roots)
		}
		return nil
	})
}
