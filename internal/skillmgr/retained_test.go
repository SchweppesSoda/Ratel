package skillmgr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecoveryChecksRetainedIdentity(t *testing.T) {
	for _, kind := range []string{"directory", "file", "junction"} {
		t.Run(kind, func(t *testing.T) {
			work := t.TempDir()
			from, to := filepath.Join(work, "old"), filepath.Join(work, "new", "kept")
			target := filepath.Join(work, "elsewhere")
			put(t, filepath.Join(target, "SKILL.md"), "unaltered")
			switch kind {
			case "directory":
				put(t, filepath.Join(from, "nested", "SKILL.md"), "original")
			case "file":
				put(t, from, "original")
			default:
				if err := createLink(target, from); err != nil {
					t.Fatal(err)
				}
			}
			before, err := retainedSnapshot(from)
			if err != nil {
				t.Fatal(err)
			}
			step := document{"retainedPath": to, "path": from, "retainedBefore": before, "state": "pending", "action": "GLOBAL_DELETE_REPO_SKILL"}
			if _, err := retainedStepIdentity(step); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(from, to); err != nil {
				t.Fatal(err)
			}
			step["state"] = "confirmed"
			if _, err := retainedStepIdentity(step); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(from); !os.IsNotExist(err) {
				t.Fatal("source still present")
			}
			if err := os.Rename(to, to+".held"); err != nil {
				t.Fatal(err)
			}
			put(t, to, "original")
			if _, err := retainedStepIdentity(step); err == nil {
				t.Fatal("replacement retained item accepted")
			}
			if b, err := os.ReadFile(filepath.Join(target, "SKILL.md")); err != nil || string(b) != "unaltered" {
				t.Fatal("changed backing directory")
			}
		})
	}
}
