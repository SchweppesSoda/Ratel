package legacy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhysicalPathRetainsLongUnicodeComponents(t *testing.T) {
	root, err := PhysicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, strings.Repeat("目録", 58), strings.Repeat("文書", 58), "nested")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "file-🌲.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{root, dir, path} {
		if got, err := PhysicalPath(want); err != nil || got != want {
			t.Fatalf("physical spelling differs for %q: %q %v", want, got, err)
		}
	}
	if _, err := PhysicalPath(path + ".missing"); err == nil {
		t.Fatal("missing path accepted")
	}
}

func BenchmarkPhysicalPath(b *testing.B) {
	path := b.TempDir()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := PhysicalPath(path); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCheckoutReplacementBeforeMutation(t *testing.T) {
	for _, replace := range []string{"checkout", "state", "physical"} {
		t.Run(replace, func(t *testing.T) {
			initial := fixture(t)
			s, err := locate(initial.root)
			if err != nil {
				t.Fatal(err)
			}
			co := filepath.Dir(s.base)
			path := co
			if replace == "state" {
				path = s.base
			} else if replace == "physical" {
				path = s.root
			}
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if replace == "checkout" {
				writeBytes(t, filepath.Join(co, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"))
				if err := os.Rename(filepath.Join(path+".saved", ".agent-manager-state"), s.base); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.withMutationGate(func() error {
				t.Fatal("writer entered a different authority")
				return nil
			}); err == nil {
				t.Fatal("same-path replacement accepted")
			}
			entries, err := os.ReadDir(s.base)
			if err != nil || (replace == "state" && len(entries) != 0) {
				t.Fatalf("replacement was modified: %v %v", entries, err)
			}
		})
	}
}
