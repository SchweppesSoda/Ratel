package cindyrecords

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func locationFixture(t *testing.T, embedded bool) (options, string, string) {
	t.Helper()
	o, n, registryPath := ownerTestStore(t)
	root, home, owner := n.root, n.home, cindyOwnerDigest(n)
	if embedded {
		home = filepath.Join(root, "codex-home")
		o["cindy_codex_home"] = []string{home}
	} else {
		account := "cindy-" + owner[:12] + "-" + threadB
		registry := doc{"bindings": doc{"openai:native:" + threadA: doc{"providerId": "openai", "accountId": account}},
			"pools": doc{"openai": doc{"accounts": []doc{{"id": account, "linkedLogin": doc{"directory": home,
				"identity": "synthetic", "accountKey": owner}}}}}}
		writeCindyTestJSON(t, registryPath, registry)
	}
	rollout := indexedTestRollout(t, home, threadA)
	location := filepath.Join(root, "codex-accounts", owner, "thread-index", "locations", threadA+".json")
	writeCindyTestJSON(t, location, doc{"threadId": threadA, "path": rollout})
	return o, location, rollout
}

func TestCindyThreadLocationJoint(t *testing.T) {
	for _, mode := range []string{"external", "embedded", "lost", "temporary", "occupied", "replaced", "sqlite", "sqlite-row", "rollout", "unapproved-dir"} {
		t.Run(mode, func(t *testing.T) {
			o, location, rollout := locationFixture(t, mode != "external")
			dir := filepath.Dir(location)
			keeper := filepath.Join(dir, threadB+".json.pending.tmp")
			sentinel := []byte("unrelated interrupted index")
			if err := os.WriteFile(keeper, sentinel, 0600); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(location)
			if err != nil {
				t.Fatal(err)
			}
			pending := location + "." + threadB + ".tmp"
			switch mode {
			case "occupied":
				writeCindyTestJSON(t, pending, "unsettled")
			case "sqlite-row":
				db, err := sql.Open("sqlite", filepath.Join(last(o, "cindy_codex_home"), "state_5.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("UPDATE threads SET rollout_path=? WHERE id=?", filepath.Join(t.TempDir(), "wrong.jsonl"), threadA)
				if e := db.Close(); err != nil || e != nil {
					t.Fatal(err, e)
				}
			case "sqlite":
				writeCindyTestJSON(t, location, doc{"threadId": threadA, "path": rollout, "sqliteHome": t.TempDir()})
			case "rollout":
				writeCindyTestJSON(t, location, doc{"threadId": threadA, "path": filepath.Join(filepath.Dir(rollout), "other.jsonl")})
			}
			f, err := CindyJointPlan(o)
			if want := map[string]string{"occupied": "cindy_thread_location_busy", "sqlite": "cindy_thread_location_outside_selected_store", "rollout": "cindy_thread_location_rollout_mismatch", "sqlite-row": "cindy_thread_location_rollout_mismatch"}[mode]; want != "" {
				if err == nil || err.Error() != want {
					t.Fatal("wrong plan decision", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			actions := f["actions"].([]doc)
			if !sameCindy(actions[1]["remove_thread_locations"], []string{location}) || actions[1]["thread_location_directory"] != dir {
				t.Fatal("location missing from approval", actions[1])
			}
			p := cindyTestParent(t, "joint-cindy-location", o, f)
			if mode == "replaced" {
				// Leave the original object alive while replacing it with identical bytes.
				if err := os.Rename(location, filepath.Join(dir, "saved")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(location, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "unapproved-dir" {
				ch, err := legacy.JointFrontendChild(p, "cindy", "cindy_joint_database")
				if err != nil {
					t.Fatal(err)
				}
				dirs := cindyObj(p["frontend"])["approved_directory_metadata"].([]any)
				cindyObj(dirs[2])["path"] = filepath.Join(dir, "unrelated")
				tx, err := hostfs.StartFileTransaction()
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Close()
				if _, err = legacy.ExecuteOfflineGroup(last(o, "cindy_root"), ch, tx, dirs, nil); err == nil || err.Error() != "invalid offline transaction scope" {
					t.Fatal("expanded child scope", err)
				}
				return
			}
			// The two injected host facts model a closed frontend and the
			// native outcome. The real child journal and TxF commit are used.
			calls := 0
			result, err := cindyJointFront("apply", p, func(shared *hostfs.FileTransaction, seal func() error) error {
				calls++
				if err := os.WriteFile(location+".lock", []byte("competing writer"), 0600); err == nil {
					t.Fatal("Cindy could publish a concurrent write")
				}
				switch mode {
				case "lost":
					return errors.New("native result unknown")
				case "temporary":
					writeCindyTestJSON(t, pending, "in flight")
				}
				if shared != nil {
					return seal()
				}
				return nil
			}, func() error { return nil })
			success := mode == "embedded" || mode == "external"
			if success {
				if err != nil || calls != 1 || result["goal_status"] != "complete" || result["modified"] != true {
					t.Fatal("commit", calls, result, err)
				}
				if _, e := os.Stat(location); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("selected index survived", e)
				}
				for _, verb := range []string{"status", "verify"} {
					r, e := CindyJointFront(verb, p, nil)
					if e != nil || r["goal_status"] != "complete" {
						t.Fatal(verb, r, e)
					}
				}
			} else {
				if (err == nil && result["goal_status"] == "complete") || (mode == "replaced") != (calls == 0) {
					t.Fatal("unexpected dispatch/recovery", calls, result, err)
				}
				raw, e := os.ReadFile(location)
				if e != nil || string(raw) != string(original) {
					t.Fatal("lost approved index", e)
				}
				if raw, e = os.ReadFile(last(o, "cindy_db")); e != nil || sum(raw) != f["original_sha256"] {
					t.Fatal("frontend changed without native completion", e)
				}
			}
			if raw, e := os.ReadFile(keeper); e != nil || string(raw) != string(sentinel) {
				t.Fatal("unrelated temporary changed", e)
			}
		})
	}
}
