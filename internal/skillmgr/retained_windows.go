package skillmgr

import (
	"errors"
	"fmt"
	"os"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

func openRetained(path string, access, share uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

func retainedAccess(path string, rec document) error {
	h, err := openRetained(path, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var bi windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &bi); err != nil {
		return err
	}
	if bi.NumberOfLinks != 1 {
		return fmt.Errorf("retention requires a single link: %s", path)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	if sd.String() == "" {
		return errors.New("retention security descriptor unavailable")
	}
	rec["aclSha256"] = hashBytes([]byte(sd.String()))
	rec["attributes"] = bi.FileAttributes
	return hostfs.CheckStreams(f, bi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0)
}
