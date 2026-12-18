package agy

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Content must not be copied to a handle until both intended recovery
// principals are present and inheritance is disabled.
func TestRecoveryHandleACLBeforeContent(t *testing.T) {
	a, err := newRecoveryACL()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sid := a.user.User.Sid.String()
	for _, c := range []struct {
		name       string
		descriptor *windows.SECURITY_DESCRIPTOR
		valid      bool
	}{
		{"approved", a.file, true},
		{"owner-only", nil, false},
	} {
		descriptor := c.descriptor
		if descriptor == nil {
			descriptor, err = windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;;FA;;;" + sid + ")")
			if err != nil {
				t.Fatal(err)
			}
		}
		p := filepath.Join(root, c.name)
		wide, err := windows.UTF16PtrFromString(p)
		if err != nil {
			t.Fatal(err)
		}
		h, err := windows.CreateFile(wide, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL, 0, secureAttributes(descriptor), windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		f := os.NewFile(uintptr(h), p)
		err = a.verify(h, false)
		if (err == nil) != c.valid {
			f.Close()
			t.Fatalf("%s ACL qualified=%v, error=%v", c.name, c.valid, err)
		}
		if c.valid {
			if _, err = f.Write([]byte("synthetic")); err != nil {
				f.Close()
				t.Fatal(err)
			}
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(p)
		if err != nil || !c.valid && st.Size() != 0 {
			t.Fatal("rejected ACL received content", err)
		}
	}
}

func TestSQLiteReplicaStartsPrivate(t *testing.T) {
	path, release, err := newReplicaSpace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	acl, err := newRecoveryACL()
	if err != nil {
		release()
		t.Fatal(err)
	}
	h, err := acl.openDirectory(path)
	if err != nil {
		release()
		t.Fatal(err)
	}
	windows.CloseHandle(h)
	if err = os.WriteFile(filepath.Join(path, "copy.db"), []byte("synthetic"), 0600); err != nil {
		release()
		t.Fatal(err)
	}
	release()
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("private directory was not removed: %v", err)
	}
}
