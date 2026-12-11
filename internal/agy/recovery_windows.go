package agy

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
	"golang.org/x/sys/windows"
)

type sharedFile struct {
	lease         *fileLease
	before, after []byte
}

func makeRecovery(a approved, shared []sharedFile) (func(), error) {
	// Never reuse a directory from an unconfirmed attempt. The operation ledger
	// owns this name in its fenced physical partition, outside the native profile.
	stop, e := hostfs.FenceDirectory(filepath.Dir(a.recovery))
	if e != nil {
		return nil, failure("recovery_images_unqualified")
	}
	defer stop()
	acl, e := newRecoveryACL()
	if e != nil {
		return nil, e
	}
	rpath, e := windows.UTF16PtrFromString(a.recovery)
	if e != nil {
		return nil, e
	}
	if windows.CreateDirectory(rpath, secureAttributes(acl.directory)) != nil {
		return nil, failure("recovery_images_unqualified")
	}
	pin, e := hostfs.FenceDirectory(a.recovery)
	if e != nil {
		return nil, failure("recovery_images_unqualified")
	}
	pinned, e := acl.openDirectory(a.recovery)
	if e != nil {
		pin()
		return nil, e
	}
	var images []*os.File
	close := func() {
		for _, f := range images {
			f.Close()
		}
		windows.CloseHandle(pinned)
		pin()
	}
	for i, shared := range shared {
		path := join(a.recovery, strconv.Itoa(i)+".before")
		p, e := windows.UTF16PtrFromString(path)
		if e != nil {
			close()
			return nil, e
		}
		h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL, 0, secureAttributes(acl.file), windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_WRITE_THROUGH, 0)
		if e != nil {
			close()
			return nil, failure("recovery_images_unqualified")
		}
		f := os.NewFile(uintptr(h), path)
		images = append(images, f)
		if e = acl.verify(h, false); e != nil {
			close()
			return nil, e
		}
		if contentTag(shared.before) != asText(shared.lease.proof["sha256"]) || writeLease(f, shared.before) != nil {
			close()
			return nil, failure("recovery_image_changed")
		}
	}
	return close, nil
}
func discardRecovery(a approved) error {
	state := hostfs.NewProbe().Inspect(a.recovery, "Antigravity recovery", "dir")
	if state.Status == "missing" {
		return nil
	}
	if state.Info == nil {
		return failure("recovery_images_unqualified")
	}
	canonical := filepath.Dir(a.recovery)
	release, e := hostfs.FenceDirectory(canonical)
	if e != nil {
		return failure("recovery_images_unqualified")
	}
	defer release()
	directory, _, e := namesIn(canonical, filepath.Base(a.recovery))
	if e != nil {
		return e
	}
	pin, e := hostfs.FenceDirectory(a.recovery)
	if e != nil {
		return failure("recovery_images_unqualified")
	}
	var files []*fileLease
	defer func() {
		dropAll(files)
		if pin != nil {
			pin()
		}
	}()
	refs, _ := objectsIn(a.evidence["summary_files"])
	expected := []object{refs[0]}
	if c := obj(a.evidence["cache"]); c != nil {
		expected = append(expected, obj(c["before"]))
	}
	names, ok := texts(directory["entries"])
	if !ok {
		return failure("recovery_images_unqualified")
	}
	for _, name := range names {
		i := -1
		for index := range expected {
			if name == strconv.Itoa(index)+".before" {
				i = index
				break
			}
		}
		if i < 0 {
			return failure("recovery_images_unqualified")
		}
		proof, _, err := maintenance.FrozenFile(a.recovery, name, maxFile, 0)
		if err != nil || asText(proof["sha256"]) != asText(expected[i]["sha256"]) || !equal(proof["size"], expected[i]["size"]) {
			return failure("recovery_image_changed")
		}
		lease, err := openLease(a.recovery, proof, windows.DELETE, 0)
		if err != nil {
			return err
		}
		files = append(files, lease)
	}
	for _, f := range files {
		if e = maintenance.DisposeHeldFile(f.f, f.proof); e != nil {
			return failure("recovery_images_unqualified")
		}
	}
	if e = dropAll(files); e != nil {
		return e
	}
	pin()
	pin = nil
	return removeEmpty(canonical, directory)
}
