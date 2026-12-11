package connection

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

func TestPaseoAntigravityBindingWitness(t *testing.T) {
	for _, target := range []string{"agy.exe", "agent.json", "config.json", "conversation_summaries.db", "new-wal", "root", "parent"} {
		t.Run(target, func(t *testing.T) {
			folder := t.TempDir()
			root := filepath.Join(folder, "profile")
			if e := os.Mkdir(root, 0700); e != nil {
				t.Fatal(e)
			}
			write := func(name string) string {
				path := filepath.Join(folder, name)
				if err := os.WriteFile(path, []byte("same physical evidence test"), 0600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			p := &paseoAntigravityProof{files: map[string]doc{}, dirs: map[string][]any{}, replicas: map[string]string{}}
			if err := p.directory(root); err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(root, ".gemini")
			child := filepath.Join(parent, "antigravity-cli")
			if err := os.MkdirAll(child, 0700); err != nil {
				t.Fatal(err)
			}
			if p.directory(parent) != nil || p.directory(child) != nil {
				t.Fatal("observing parent and store")
			}
			for _, name := range []string{"agy.exe", "config.json", "agent.json"} {
				if err := p.file(write(name), ""); err != nil {
					t.Fatal(err)
				}
			}
			db := write("conversation_summaries.db")
			id, err := agy.ReplicaIdentity(db)
			if err != nil {
				t.Fatal(err)
			}
			p.replicas[db] = id
			if err := p.recheck(); err != nil {
				t.Fatal(err)
			}
			switch target {
			case "parent":
				if err := os.Rename(parent, parent+".prior"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(parent, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(parent+".prior", "antigravity-cli"), child); err != nil {
					t.Fatal(err)
				}
			case "root":
				if err := os.Rename(root, root+".before"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			case "new-wal":
				write("conversation_summaries.db-wal")
			default:
				path := filepath.Join(folder, target)
				old, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(path, path+".before"); err != nil {
					t.Fatal(err)
				}
				write(target)
				if err = os.Chtimes(path, old.ModTime(), old.ModTime()); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.recheck(); err == nil {
				t.Fatal("a replacement passed as the observed source")
			}
		})
	}
}

func TestPaseoAntigravityCommandAndHome(t *testing.T) {
	home := t.TempDir()
	binary := filepath.Join(home, "agy.exe")
	row := paseo.Row{References: []paseo.Handle{{Kind: "id"}}, LaunchPaths: map[string]string{"USERPROFILE": home}}
	provider := doc{"command": []any{binary, "acp", "--disable-telemetry"}, "env": []any{doc{"name": "USERPROFILE", "value": filepath.Join(home, "other")}}}
	bin, owner, e := PaseoAntigravityLaunch(provider, row)
	if e != nil || bin != binary || owner != home {
		t.Fatalf("unexpected launch %v %v %v", bin, owner, e)
	}
	provider["env"] = doc{"HOME": filepath.Join(home, "other")}
	if _, _, e = PaseoAntigravityLaunch(provider, row); e == nil {
		t.Fatal("conflicting home accepted")
	}
	delete(provider, "env")
	for _, args := range [][]any{{"agy"}, {"agy.exe", "acp"}, {binary, "--home", home}, {binary, "acp", "--other"}} {
		provider["command"] = args
		if _, _, e = PaseoAntigravityLaunch(provider, row); e == nil {
			t.Fatalf("unexpected command accepted: %v", args)
		}
	}
}
