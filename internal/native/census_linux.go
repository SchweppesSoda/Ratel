//go:build linux

package native

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Qualify named desktop processes within the current visible PID namespace.
// Unreadable user processes and restricted procfs mounts leave closure unknown.
func desktopClosure() error { return desktopClosureExcept(0) }

// A child is eligible for exclusion only while Ratel holds its process and
// the approved executable, after checking both file identity and contents.
func desktopClosureExcept(ownedPID int) error {
	var fs unix.Statfs_t
	if e := unix.Statfs("/proc", &fs); e != nil || uint64(fs.Type) != unix.PROC_SUPER_MAGIC {
		return errors.New("process filesystem is unavailable")
	}
	mounts, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return e
	}
	unrestricted := false
	for _, line := range strings.Split(string(mounts), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 8 && fields[4] == "/proc" && strings.Contains(line, " - proc ") && !strings.Contains(line, "hidepid=") {
			unrestricted = true
			break
		}
	}
	if !unrestricted {
		return errors.New("process visibility cannot be established")
	}
	dirs, e := os.ReadDir("/proc")
	if e != nil {
		return e
	}
	for _, entry := range dirs {
		if _, e = strconv.ParseUint(entry.Name(), 10, 32); e != nil {
			continue
		}
		if ownedPID > 0 && entry.Name() == strconv.Itoa(ownedPID) {
			continue
		}
		root := filepath.Join("/proc", entry.Name())
		name, e := os.ReadFile(filepath.Join(root, "comm"))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return errors.New("a process name is unreadable")
		}
		image, err := os.Readlink(filepath.Join(root, "exe"))
		if err != nil {
			if !os.IsNotExist(err) {
				return errors.New("a process image is unreadable")
			}
			status, err := os.ReadFile(filepath.Join(root, "status"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			kernel := false
			for _, line := range strings.Split(string(status), "\n") {
				if strings.HasPrefix(line, "Kthread:") {
					kernel = strings.TrimSpace(strings.TrimPrefix(line, "Kthread:")) == "1"
				}
				if strings.HasPrefix(line, "State:") && strings.Contains(line, "(zombie)") {
					kernel = true
					break
				}
			}
			if kernel {
				continue
			}
			return errors.New("a live process has no qualified image")
		}
		for _, v := range []string{strings.TrimSpace(string(name)), filepath.Base(strings.TrimSuffix(image, " (deleted)"))} {
			switch strings.ToLower(v) {
			case "codex", "codex-desktop", "chatgpt", "cindy":
				return errors.New("a supported client is running and its physical profile could not be established")
			}
		}
	}
	return nil
}
