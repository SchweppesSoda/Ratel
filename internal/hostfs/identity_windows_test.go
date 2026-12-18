package hostfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestFinalPathPreservesNamespaceAndHandle(t *testing.T) {
	if path, err := FinalPath(syscall.InvalidHandle); err == nil || path != "" {
		t.Fatal("invalid handle yielded a path")
	}
	dir := t.TempDir()
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	name, err := FinalPath(syscall.Handle(f.Fd()))
	if err != nil || !strings.HasPrefix(name, `\\?\`) {
		t.Fatal("DOS namespace was lost", err)
	}
	actual, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	original, err := f.Stat()
	if err != nil || !os.SameFile(original, actual) {
		t.Fatal("lookup did not preserve the open object", err)
	}
}

type redirectedObservation struct {
	os.FileInfo
	mode os.FileMode
	attr uint32
}

func (f redirectedObservation) Mode() os.FileMode { return f.mode }
func (f redirectedObservation) Sys() any {
	return &syscall.Win32FileAttributeData{FileAttributes: f.attr}
}

// Model a name that was redirected at Lstat and has already been replaced
// with an ordinary same-kind object by the time the handle is opened.
func TestRedirectedObservationCannotAdoptReplacement(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "fixture")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, file} {
		plain, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := Identity(path, plain); !ok {
			t.Fatal("missing control identity")
		}
		for _, prior := range []redirectedObservation{
			{plain, plain.Mode() | os.ModeSymlink, 0},
			{plain, plain.Mode(), syscall.FILE_ATTRIBUTE_REPARSE_POINT},
		} {
			p := NewProbe()
			p.Lstat = func(name string) (os.FileInfo, error) {
				if name == path {
					return prior, nil
				}
				return os.Lstat(name)
			}
			if p.Entry(path).Status != "redirected" || p.Entry(filepath.Join(path, "child")).Status != "redirected" {
				t.Fatal("probe followed redirected path")
			}
			if _, ok := Identity(path, prior); ok {
				t.Error("adopted a replacement after a redirected observation")
			}
		}
	}
}

func TestDirectoryIdentityAcrossReplacement(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "owner")
	if _, err := DirectoryIdentity(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing owner", err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	first, err := DirectoryIdentity(path)
	if err != nil || !first.SameObject(first) || (IdentityInfo{}).SameObject(IdentityInfo{}) {
		t.Fatal("invalid physical key", err)
	}
	dir, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := Identity(path, dir); ok {
		t.Fatal("file accepted for observed directory")
	}
	if err := os.Rename(path, filepath.Join(root, "file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	next, err := DirectoryIdentity(path)
	if err != nil || first.SameObject(next) {
		t.Fatal("same name accepted after replacement", err)
	}
	output := filepath.Join(path, "plan")
	if published, err := PublishNew(output, first, []byte("old")); published || err == nil {
		t.Fatal("published to replacement directory")
	}
	if published, err := PublishNew(output, next, []byte("new")); !published || err != nil {
		t.Fatal("new approval", err)
	}
}
