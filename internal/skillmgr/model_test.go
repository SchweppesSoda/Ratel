package skillmgr

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestEmbeddedSchemaFromFragmentPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "work #1")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Package initialization runs before the CLI can even select a command.
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("startup failed: %v\n%s", err, out)
	}
}
