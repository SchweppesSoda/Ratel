package agy

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

// The source DB, WAL and any scratch sidecars need a private namespace from
// their first byte. Readonly discovery may be invoked with a shared TEMP.
func newReplicaSpace(parent string) (string, func(), error) {
	if hostfs.Local(parent) == "" {
		return "", nil, failure("temporary_directory_unqualified")
	}
	acl, e := newRecoveryACL()
	if e != nil {
		return "", nil, e
	}
	release, e := hostfs.FenceDirectory(parent)
	if e != nil {
		return "", nil, failure("temporary_directory_unqualified")
	}
	var token [16]byte
	if _, e = rand.Read(token[:]); e != nil {
		release()
		return "", nil, e
	}
	name := fmt.Sprintf("ratel-agy-scan-%x", token)
	path := filepath.Join(parent, name)
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil || windows.CreateDirectory(ptr, secureAttributes(acl.directory)) != nil {
		release()
		return "", nil, failure("temporary_directory_unqualified")
	}
	h, e := acl.openDirectory(path)
	if e != nil {
		release()
		return "", nil, e
	}
	st, e := os.Lstat(path)
	frozen, _, scanErr := namesIn(parent, name)
	if e != nil || scanErr != nil || frozen["identity"] == nil {
		windows.CloseHandle(h)
		release()
		return "", nil, failure("temporary_directory_unqualified")
	}
	return path, func() {
		clear := clearReplicaSpace(path, st)
		windows.CloseHandle(h)
		if clear {
			_ = removeEmpty(parent, frozen)
		}
		release()
	}, nil
}
