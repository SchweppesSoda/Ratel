package maintenance

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

// Registry ownership is independent of a process's image name. A stale PID is
// harmless only when the OS confirms it has no process object.
func workBuddyClosed(root string) error {
	unknown := errors.New("workbuddy_writer_coverage_unknown")
	running := errors.New("workbuddy_writer_running")
	entries, err := names(root, "sessions")
	if err != nil {
		return unknown
	}
	r := review{p: profile{client: "workbuddy", root: root}}
	for _, name := range entries {
		if !strings.HasSuffix(name, ".json") {
			return unknown
		}
		row, e := r.objectFile("sessions/"+name, 128<<10)
		pid, ok := integer(row["pid"])
		if e != nil || !ok || pid <= 0 || pid > 1<<32-1 {
			return unknown
		}
		h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if e == nil {
			windows.CloseHandle(h)
			return running
		}
		if !errors.Is(e, windows.ERROR_INVALID_PARAMETER) {
			return unknown
		}
	}
	indicators := []string{"/workbuddy/", "/workbuddy-host-cli/", "/editor-sdk-supervisor/", "workbuddy-editor-sdk-supervisor", strings.ToLower(filepath.ToSlash(root))}
	return inspectProcesses(unknown, func(pid uint32, name string) error {
		switch name {
		case "workbuddy.exe", "workbuddy-app.exe", "workbuddy-cli.exe", "editor-sdk-supervisor.exe", "workbuddy-editor-sdk-supervisor.exe", "workbuddyupdateservice.exe", "workbuddysharetarget.exe":
			return running
		case "node.exe", "bun.exe", "deno.exe", "python.exe", "pythonw.exe", "electron.exe", "sandbox-center.exe", "sandbox-cli.exe", "sandbox-cli-gc.exe", "editor_sdk.exe", "genie.exe", "genie-cli.exe":
			owned, err := runtimeMatches(pid, name, indicators)
			if err != nil {
				return unknown
			}
			if owned {
				return running
			}
		}
		return nil
	})
}

func (o *operation) executeCrashGroup(closed func(string) error) (object, error) {
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		return nil, errors.New("workbuddy_crash_transaction_unavailable")
	}
	defer tx.Close()
	return legacy.ExecuteMaintenanceGroup(o.root, o.doc, tx, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		held := newLeases()
		held.queue = tx
		return o.executeHeld(mark, closed, held)
	})
}

// Stage the exact queue before marking any file disposed. The external view
// remains the original tree during revalidation, even after staging removals.
func (l *leases) prepareCrashQueue(o *operation) error {
	parent, err := checked(o.root, "logs")
	if err != nil {
		return err
	}
	release, err := hostfs.FenceDirectory(parent)
	if err != nil {
		return err
	}
	l.parents[parent] = release
	if err = o.wbDirectories(); err != nil {
		return err
	}
	if l.queue == nil {
		return errors.New("workbuddy_crash_transaction_unavailable")
	}
	dir := filepath.Join(parent, "Crash-Log")
	if err = l.queue.FreezeNames(dir); err != nil {
		return errors.New("workbuddy_crash_membership_lease_failed")
	}
	return o.wbDirectories()
}
