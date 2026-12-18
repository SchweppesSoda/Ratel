package magpiecompanion

import (
	"os"
	"path/filepath"
	"testing"
)

// A same-byte replacement or a newly populated optional name invalidates the
// complete namespace even when all record counters would be identical.
func TestFrozenObjectsAndAbsentNamespaces(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "settings.json")
	if e := os.WriteFile(file, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	i := inspection{map[string]revision{}}
	if _, _, e := i.file(file, false); e != nil {
		t.Fatal(e)
	}
	if e := i.check(); e != nil {
		t.Fatal(e)
	}
	held := filepath.Join(root, "moved")
	if e := os.Rename(file, held); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(file, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := i.check(); e == nil {
		t.Fatal("accepted a same-byte settings replacement")
	}
	i = inspection{map[string]revision{}}
	optional := filepath.Join(root, "routing")
	if _, e := i.names(optional); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(optional, 0700); e != nil {
		t.Fatal(e)
	}
	if e := i.check(); e == nil {
		t.Fatal("accepted a newly created routing namespace")
	}
}
