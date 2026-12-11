package agy

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

type recoveryACL struct {
	user            *windows.Tokenuser
	directory, file *windows.SECURITY_DESCRIPTOR
}

func newRecoveryACL() (*recoveryACL, error) {
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil || user.User.Sid == nil || !user.User.Sid.IsValid() {
		return nil, failure("recovery_acl_unqualified")
	}
	sid := user.User.Sid.String()
	prefix := "O:" + sid + "D:P"
	dir, e := windows.SecurityDescriptorFromString(prefix + "(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)")
	if e != nil {
		return nil, failure("recovery_acl_unqualified")
	}
	file, e := windows.SecurityDescriptorFromString(prefix + "(A;;FA;;;" + sid + ")(A;;FA;;;SY)")
	if e != nil {
		return nil, failure("recovery_acl_unqualified")
	}
	return &recoveryACL{user, dir, file}, nil
}
func secureAttributes(sd *windows.SECURITY_DESCRIPTOR) *windows.SecurityAttributes {
	return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
}
func (a *recoveryACL) verify(h windows.Handle, dir bool) error {
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return failure("recovery_acl_unqualified")
	}
	owner, _, e := sd.Owner()
	if e != nil || owner == nil || !owner.Equals(a.user.User.Sid) {
		return failure("recovery_acl_unqualified")
	}
	flags, _, e := sd.Control()
	if e != nil || flags&windows.SE_DACL_PRESENT == 0 || flags&windows.SE_DACL_PROTECTED == 0 {
		return failure("recovery_acl_unqualified")
	}
	dacl, _, e := sd.DACL()
	if e != nil || dacl == nil || dacl.AceCount < 1 || dacl.AceCount > 2 {
		return failure("recovery_acl_unqualified")
	}
	ownerSeen, systemSeen := false, false
	expected := byte(0)
	if dir {
		expected = windows.CONTAINER_INHERIT_ACE | windows.OBJECT_INHERIT_ACE
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != expected || ace.Mask != 0x1f01ff {
			return failure("recovery_acl_unqualified")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.IsValid() {
			return failure("recovery_acl_unqualified")
		}
		user := sid.Equals(a.user.User.Sid)
		system := sid.IsWellKnown(windows.WinLocalSystemSid)
		if !user && !system {
			return failure("recovery_acl_unqualified")
		}
		ownerSeen = ownerSeen || user
		systemSeen = systemSeen || system
	}
	if !ownerSeen || !systemSeen {
		return failure("recovery_acl_unqualified")
	}
	return nil
}
func (a *recoveryACL) openDirectory(path string) (windows.Handle, error) {
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return 0, e
	}
	h, e := windows.CreateFile(ptr, windows.GENERIC_READ|windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return 0, failure("recovery_acl_unqualified")
	}
	var i windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &i) != nil || i.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || i.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || a.verify(h, true) != nil {
		windows.CloseHandle(h)
		return 0, failure("recovery_acl_unqualified")
	}
	return h, nil
}
