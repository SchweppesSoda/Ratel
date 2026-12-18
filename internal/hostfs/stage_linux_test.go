package hostfs

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReplacementPreservesFileAttributes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("old"), 0640); err != nil {
		t.Fatal(err)
	}
	const key = "user.ratel_fixture"
	attr := []byte("receipt-only")
	if err := unix.Setxattr(path, key, attr, 0); err != nil {
		t.Fatalf("fixture filesystem needs user xattrs: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := NewReplacementFile(root, path)
	if err != nil {
		t.Fatal(err)
	}
	err = WriteReplacementFile(f, path, 0640, []byte("new"))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	if err = CommitReplacementFile(root, dir, filepath.Base(f.Name()), "settings.json"); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 256)
	n, err := unix.Getxattr(path, key, b)
	if err != nil || string(b[:n]) != string(attr) {
		t.Fatalf("restored attribute: %d, %v", n, err)
	}
	got, err := os.Stat(path)
	if err != nil || got.Mode().Perm() != 0640 {
		t.Fatal(got, err)
	}
	if err = os.Link(path, filepath.Join(dir, "neighbor")); err != nil {
		t.Fatal(err)
	}
	if f, err = NewReplacementFile(root, path); err == nil {
		f.Close()
		t.Fatal("accepted another name for the same settings file")
	}
}
