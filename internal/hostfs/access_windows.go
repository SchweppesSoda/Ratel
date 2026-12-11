package hostfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type fileAccess struct {
	owner, group *windows.SID
	acl          *windows.ACL
	protected    bool
	daclText     string
}

func readFileAccess(name string) (fileAccess, error) {
	const flags = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, flags)
	if err != nil {
		return fileAccess{}, err
	}
	if sd == nil {
		return fileAccess{}, errors.New("missing file security descriptor")
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fileAccess{}, err
	}
	group, _, err := sd.Group()
	if err != nil {
		return fileAccess{}, err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return fileAccess{}, err
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		return fileAccess{}, err
	}
	// The descriptor contains only the two SIDs and the DACL. Windows emits
	// owner and group first, followed by the ordered DACL and its control flags.
	_, text, ok := strings.Cut(sd.String(), "D:")
	if owner == nil || group == nil || acl == nil || !ok {
		return fileAccess{}, errors.New("unqualified file security descriptor")
	}
	return fileAccess{owner, group, acl, ctrl&windows.SE_DACL_PROTECTED != 0, text}, nil
}

func (want fileAccess) changes(actual fileAccess) windows.SECURITY_INFORMATION {
	var flags windows.SECURITY_INFORMATION
	if !want.owner.Equals(actual.owner) {
		flags |= windows.OWNER_SECURITY_INFORMATION
	}
	if !want.group.Equals(actual.group) {
		flags |= windows.GROUP_SECURITY_INFORMATION
	}
	if want.daclText != actual.daclText || want.protected != actual.protected {
		flags |= windows.DACL_SECURITY_INFORMATION
		if want.protected {
			flags |= windows.PROTECTED_DACL_SECURITY_INFORMATION
		} else {
			flags |= windows.UNPROTECTED_DACL_SECURITY_INFORMATION
		}
	}
	return flags
}

// Preserve the effective descriptor before writing any bytes. Ordinary files
// typically already inherit the same owner, group and DACL as the temporary
// file. Requesting WRITE_OWNER unconditionally can fail on those files.
func copyAccess(tmp *os.File, destination string) error {
	want, err := readFileAccess(destination)
	if err != nil {
		return err
	}
	got, err := readFileAccess(tmp.Name())
	if err != nil {
		return err
	}
	flags := want.changes(got)
	if flags == 0 {
		return nil
	}
	if err = windows.SetNamedSecurityInfo(tmp.Name(), windows.SE_FILE_OBJECT, flags, want.owner, want.group, want.acl, nil); err != nil {
		return err
	}
	got, err = readFileAccess(tmp.Name())
	if err != nil {
		return err
	}
	if want.changes(got) != 0 {
		return errors.New("staged file security differs from its destination")
	}
	return nil
}

func finishMode(tmp *os.File, mode os.FileMode) error { return nil }
func replace(root *os.Root, dir, src, dst string) error {
	target, e := syscall.UTF16PtrFromString(filepath.Join(dir, dst))
	if e != nil {
		return e
	}
	staged, e := syscall.UTF16PtrFromString(filepath.Join(dir, src))
	if e != nil {
		return e
	}
	ok, _, e := kernel32.NewProc("ReplaceFileW").Call(uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(staged)), 0, 0, 0, 0)
	if ok == 0 {
		return e
	}
	return nil
}
func syncDirectory(root *os.Root) error { return nil }
