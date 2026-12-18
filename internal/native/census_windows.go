//go:build windows

package native

import (
	"bytes"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

// desktopClosure reads image names only. The presence of a supported client
// with an unproven profile keeps the operation unknown for this store.
func desktopClosure() error { return desktopClosureExcept(0) }

// A child is eligible for exclusion only while Ratel holds its process and
// the approved executable, after checking both file identity and contents.
func desktopClosureExcept(ownedPID int) error {
	return hostfs.InspectProcessImages(errors.New("client census unavailable"), func(pid uint32, name string) error {
		if desktopWriter(pid, name, ownedPID) {
			return errors.New("a supported client is running and its physical profile could not be established")
		}
		return nil
	})
}

func desktopWriter(pid uint32, name string, ownedPID int) bool {
	if name == "codex.exe" {
		return ownedPID <= 0 || pid != uint32(ownedPID)
	}
	return name == "chatgpt.exe" || records.FrontendImage(name) != ""
}

func init() {
	targetClosure = windowsTargetClosure
	cindyTargetClosure = func(root string, owned int) error { return checkWindowsWriters(root, owned, true) }
}

func windowsTargetClosure(root string, owned int) error {
	return checkWindowsWriters(root, owned, false)
}

func checkWindowsWriters(root string, owned int, cindy bool) error {
	if root == "" {
		return unproven
	}
	return hostfs.InspectProcessImages(errors.New("writer census unavailable"), func(pid uint32, name string) error {
		if !desktopWriter(pid, name, owned) {
			return nil
		}
		// These applications delegate native writes to Codex. Their own
		// recovery inputs are checked separately in consumerProof.
		switch records.FrontendImage(name) {
		case records.Cindy, records.Paseo, records.T3:
			if cindy {
				return fmt.Errorf("%s is running", name)
			}
			return nil
		}
		if name == "codex.exe" || cindy && name == "chatgpt.exe" {
			if reason := runtimeConflict(pid, root, name, cindy); reason != "" {
				return fmt.Errorf("%s PID %d could not establish independent routing (%s)", name, pid, reason)
			}
			return nil
		}
		return fmt.Errorf("%s PID %d may write %s (Home or SQLite destination not proven separate)", name, pid, root)
	})
}

// Query only routing variables. Never publish or journal process environment
// data. A different binary, parent PID or account does not establish a Home.
func runtimeConflict(pid uint32, root, name string, cindy bool) string {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if e != nil {
		return "process access"
	}
	defer windows.CloseHandle(h)
	packaged := cindy && officialDesktopPackage(h)
	if name == "chatgpt.exe" && !packaged {
		return "package identity"
	}
	flags := []string{"sqlite_home", "--config-file", "--codex-home", "--profile", strings.ToLower(filepath.ToSlash(root))}
	crash, err := hostfs.ProcessCommandContains(h, []string{"--type=crashpad-handler"})
	if err != nil {
		return "command access"
	}
	if !packaged || name != "chatgpt.exe" || !crash {
		flags = append(flags, "--user-data-dir")
	}
	override, e := hostfs.ProcessCommandContains(h, flags)
	if e != nil || override {
		return "override or unreadable command"
	}
	var info windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
		return "process information"
	}
	read := func(src, dst unsafe.Pointer, n uintptr) bool {
		var got uintptr
		return src != nil && windows.ReadProcessMemory(h, uintptr(src), (*byte)(dst), n, &got) == nil && got == n
	}
	var peb windows.PEB
	var params windows.RTL_USER_PROCESS_PARAMETERS
	if !read(unsafe.Pointer(info.PebBaseAddress), unsafe.Pointer(&peb), unsafe.Sizeof(peb)) || !read(unsafe.Pointer(peb.ProcessParameters), unsafe.Pointer(&params), unsafe.Sizeof(params)) {
		return "routing parameters"
	}
	n := params.EnvironmentSize
	if n < 4 || n > 2<<20 || n%2 != 0 {
		return "environment size"
	}
	data := make([]uint16, n/2)
	defer clear(data)
	if !read(params.Environment, unsafe.Pointer(&data[0]), n) {
		return "routing read"
	}
	var home, db, profile string
	for start, i := 0, 0; i < len(data); i++ {
		if data[i] != 0 {
			continue
		}
		if i == start {
			break
		}
		field := data[start:i]
		start = i + 1
		for j, c := range field {
			if c != '=' {
				continue
			}
			switch strings.ToUpper(windows.UTF16ToString(field[:j])) {
			case "USERPROFILE":
				if profile != "" {
					return "ambiguous profile"
				}
				profile = windows.UTF16ToString(field[j+1:])
			case "CODEX_HOME":
				if home != "" {
					return "ambiguous home"
				}
				home = windows.UTF16ToString(field[j+1:])
			case "CODEX_SQLITE_HOME":
				if db != "" {
					return "ambiguous SQLite"
				}
				db = windows.UTF16ToString(field[j+1:])
			}
			break
		}
	}
	var tokenProfile string
	if home == "" && packaged {
		var tok windows.Token
		if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok) != nil {
			return "profile token"
		}
		defer tok.Close()
		dir, err := tok.GetUserProfileDirectory()
		if err != nil || dir == "" {
			return "Windows token profile unavailable"
		}
		tokenProfile = dir
	}
	return routingConflict(root, home, db, profile, tokenProfile, packaged)
}

func routingConflict(root, home, db, profile, tokenProfile string, packaged bool) string {
	if home == "" && packaged {
		// A sandboxed utility may lack USERPROFILE. Windows still
		// supplies the package's user directory via the process token.
		if hostfs.Local(tokenProfile) == "" || profile != "" && !strings.EqualFold(tokenProfile, profile) {
			return "token and process profiles differ"
		}
		home = filepath.Join(tokenProfile, ".codex")
		if _, err := plainID(filepath.Join(home, "state_5.sqlite")); err != nil {
			return "default SQLite"
		}
		if _, err := plainID(filepath.Join(home, ".codex-global-state.json")); err != nil {
			return "default Desktop state"
		}
	}
	if !independentRuntime(root, home, db) {
		return "unverified home or SQLite destination"
	}
	return ""
}

var packageFamilyName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackageFamilyName")

// A default user profile is usable only for the registered official package.
// Process name, ancestry and a same-named binary do not prove that identity.
func officialDesktopPackage(h windows.Handle) bool {
	var buf [256]uint16
	size := uint32(len(buf))
	if packageFamilyName.Find() != nil {
		return false
	}
	rc, _, _ := packageFamilyName.Call(uintptr(h), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buf[0])))
	return rc == 0 && windows.UTF16ToString(buf[:]) == "OpenAI.Codex_2p2nqsd0c76g0"
}
func independentRuntime(root, home, db string) bool {
	if hostfs.Local(home) == "" || !separateRoots(root, home) {
		return false
	}
	if db == "" {
		db = home
	}
	if hostfs.Local(db) == "" || !separateRoots(root, db) {
		return false
	}
	for _, dir := range []string{home, db} {
		if _, e := hostfs.DirectoryIdentity(dir); e != nil {
			return false
		}
		if _, e := plainID(filepath.Join(dir, "state_5.sqlite")); e != nil && !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	config, e := body(filepath.Join(home, "config.toml"), 4<<20)
	return errors.Is(e, os.ErrNotExist) || e == nil && !bytes.Contains(bytes.ToLower(config), []byte("sqlite_home"))
}
