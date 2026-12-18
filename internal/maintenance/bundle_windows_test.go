package maintenance

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestBundleMembershipTransaction(t *testing.T) {
	for _, mode := range []string{"commit", "rollback", "replaced", "external-removal"} {
		t.Run(mode, func(t *testing.T) {
			tmp := t.TempDir()
			authority := filepath.Join(tmp, "authority")
			t.Setenv("RATEL_CHECKOUT", authority)
			write(t, filepath.Join(authority, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"))
			root := filepath.Join(tmp, "Cindy", "shared-system-skills")
			install := func(n int) (string, string) {
				body := fmt.Sprintf("fixture %d", n)
				fp := fmt.Sprintf("%x", sha256.Sum256([]byte("f\x00SKILL.md\x00"+body)))
				tag := fmt.Sprintf("%x", sha256.Sum256([]byte("sample\x00"+fp+"\x00")))[:16]
				dir := filepath.Join(root, ".versions", fmt.Sprintf("v%d-%s-12345678-abcd-0123-4567-12345678abcd", n, tag))
				write(t, filepath.Join(dir, "sample", "SKILL.md"), []byte(body))
				return dir, fp
			}
			active, fp := install(10)
			selected, _ := install(2)
			retained, _ := install(8)
			link := filepath.Join(root, ".active")
			cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", link, active)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("junction: %s %v", out, err)
			}
			save := func(path string, data object) {
				b, err := json.Marshal(data)
				if err != nil {
					t.Fatal(err)
				}
				write(t, path, b)
			}
			save(filepath.Join(root, bundleIndex), object{"schemaVersion": 3, "bundleVersion": 10, "activeBundle": filepath.Base(active), "fingerprints": object{"sample": fp}})
			manifest := filepath.Join(tmp, "external", "skills.json")
			save(manifest, object{"entries": []object{{"path": retained}}})
			consumer := filepath.Join(tmp, "consumer", "skills")
			sub := filepath.Join(consumer, "nested")
			if err := os.MkdirAll(sub, 0700); err != nil {
				t.Fatal(err)
			}
			opts := map[string][]string{"client": {"cindy"}, "root": {root}, "category": {bundleCategory}, "consumer_root": {consumer, manifest}, "plan": {filepath.Join(tmp, "approved.json")}}
			p := command(t, "plan", opts, 0)
			if p["execution_supported"] != true {
				t.Fatal(p["execution_blocker"])
			}
			doc, err := legacy.ReadPlan(value(p["plan_path"]))
			if err != nil {
				t.Fatal(err)
			}
			op, err := bound(doc)
			if err != nil {
				t.Fatal(err)
			}
			ns := mapValue(mapValue(op.evidence["bundle_evidence"])["go_namespace"])
			absent := stringValues(ns["absent"])
			implicit := filepath.Join(tmp, "CindyGlobal")
			sidecar := filepath.Join(filepath.Dir(consumer), "skills.json")
			writer := filepath.Join(tmp, "Cindy", "shared-skill-mutation-locks")
			for _, path := range []string{implicit, sidecar, writer} {
				if !contains(absent, path) {
					t.Fatalf("unprotected slot %q", path)
				}
			}
			if len(stringValues(ns["membership"])) != 2 || len(maps(op.scope["approved_directory_metadata"])) != 6 {
				t.Fatal(ns)
			}
			cold := map[string][]string{"root": {root}, "operation_id": {op.id}}
			if mode == "external-removal" {
				if err := os.Rename(selected, filepath.Join(tmp, "external-move")); err != nil {
					t.Fatal(err)
				}
				v := command(t, "verify", cold, 3)
				if v["goal_status"] != "unknown" || v["modified"] != false {
					t.Fatal(v)
				}
				return
			}
			if mode == "replaced" {
				if err := os.Rename(sub, filepath.Join(tmp, "original")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(sub, 0700); err != nil {
					t.Fatal(err)
				}
				result, err := op.executeBundleGroup(func() error { t.Fatal("reached writer with replaced consumer"); return nil })
				if err != nil || result["mutation_started"] != false || result["goal_status"] != "blocked" {
					t.Fatal(result, err)
				}
				return
			}
			checks := 0
			result, err := op.executeBundleGroup(func() error {
				checks++
				if checks == 1 {
					return nil
				}
				for _, path := range []string{filepath.Join(sub, "extra"), filepath.Join(retained, "extra"), implicit, writer} {
					if os.Mkdir(path, 0700) == nil {
						t.Fatalf("concurrent directory creation at %s", path)
					}
				}
				for _, path := range []string{manifest, sidecar, filepath.Join(selected, "sample", "SKILL.md"), filepath.Join(active, "sample", "SKILL.md")} {
					if os.WriteFile(path, []byte("drift"), 0600) == nil {
						t.Fatalf("concurrent write at %s", path)
					}
				}
				if os.Rename(link, filepath.Join(tmp, "moved")) == nil {
					t.Fatal("concurrent switch")
				}
				if os.Link(filepath.Join(selected, "sample", "SKILL.md"), filepath.Join(tmp, "alias")) == nil {
					t.Fatal("concurrent hard link")
				}
				if mode == "rollback" {
					return errors.New("bundle_writer_running")
				}
				return nil
			})
			if err != nil || checks != 2 || result["mutation_started"] != true || result["modified"] != true {
				t.Fatal(checks, result, err)
			}
			if mode == "rollback" {
				if result["goal_status"] != "unknown" {
					t.Fatal(result)
				}
				replay := command(t, "apply", approved(p), 3)
				if replay["modified"] != true || replay["goal_status"] != "unknown" {
					t.Fatal(replay)
				}
				if err := op.validateBundlePlan(); err != nil {
					t.Fatal(err)
				}
				v := command(t, "verify", cold, 3)
				if v["goal_status"] != "completed_with_residuals" || v["modified"] != true {
					t.Fatal(v)
				}
			} else {
				if result["goal_status"] != "complete" {
					t.Fatal(result)
				}
				if _, err := os.Stat(selected); !os.IsNotExist(err) {
					t.Fatal(err)
				}
				command(t, "verify", cold, 0)
				write(t, filepath.Join(tmp, "CindyGlobal", "codex-home", "skills.json"), []byte(`{"entries":[]}`))
				v := command(t, "verify", cold, 3)
				if v["goal_status"] != "unknown" || v["modified"] != true {
					t.Fatal(v)
				}
			}
		})
	}
}
