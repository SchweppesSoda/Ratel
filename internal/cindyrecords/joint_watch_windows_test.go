package cindyrecords

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func TestCindyEmbeddedTransaction(t *testing.T) {
	for _, kind := range []string{"reopened", "checkpoint", "commit", "registry", "transient", "sibling", "restore", "unknown", "unsealed", "closing"} {
		t.Run(kind, func(t *testing.T) {
			o, path := cindyFixture(t)
			root := filepath.Dir(path)
			db := filepath.Join(root, "cindy-owner.db")
			if err := os.Rename(path, db); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(root, "codex-home")
			if err := os.Mkdir(home, 0700); err != nil {
				t.Fatal(err)
			}
			o["cindy_db"] = []string{db}
			o["cindy_codex_home"] = []string{home}
			registry := filepath.Join(root, "owners", sum([]byte("owner"))[:20], "subscription-accounts.json")
			if kind == "registry" {
				if err := os.MkdirAll(filepath.Dir(registry), 0700); err != nil {
					t.Fatal(err)
				}
				body := `{"bindings":{"openai:native:` + threadA + `":{"providerId":"openai","accountId":"default"}},"pools":{"openai":{"accounts":[{"id":"default"}],"legacyCodexDefault":true}}}`
				if err := os.WriteFile(registry, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			f, img, err := cindyBefore(o, false)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := hostfs.DecodeJSON(encoded)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := hostfs.StartFileTransaction()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Close()
			called, committed := false, false
			mark := func(id, stage string, modified bool) error {
				if stage == "mutation_observed" {
					if !called || !modified {
						t.Fatal("unverified commit")
					}
					if kind == "checkpoint" {
						for _, dir := range []string{root, home} {
							if e := os.WriteFile(filepath.Join(dir, "cindy-late.db"), img.old, 0600); e == nil {
								t.Fatal("new profile member allowed during checkpoint")
							}
						}
					}
					err := tx.Commit()
					committed = err == nil
					return err
				}
				return nil
			}
			reopened := errors.New("fixture writer reopened")
			checkClosed := func() error {
				if kind == "reopened" && called {
					return reopened
				}
				return nil
			}
			result, err := cindyTransaction(o, decoded.(doc), tx, mark, checkClosed, func(shared *hostfs.FileTransaction, seal func() error) error {
				called = true
				if shared != tx || seal == nil {
					t.Fatal("missing shared transaction")
				}
				if e := shared.Reserve(filepath.Join(home, ".orca-managed-home")); e != nil {
					return e
				}
				for _, p := range []string{db, db + "-wal", db + "-journal", db + "-shm"} {
					if e := os.WriteFile(p, []byte("conflict"), 0600); e == nil {
						t.Fatal("unprotected database", p)
					}
				}
				if e := os.MkdirAll(filepath.Dir(registry), 0700); e == nil {
					if e = os.WriteFile(registry, []byte("changed"), 0600); e == nil {
						t.Fatal("unprotected registry")
					}
				}
				for _, name := range []string{"writer.lock", "state_5.sqlite-wal", "state_5.sqlite-shm"} {
					if e := os.WriteFile(filepath.Join(home, name), []byte("ok"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				switch kind {
				case "closing":
					writer, e := os.Open(filepath.Join(home, "writer.lock"))
					if e != nil {
						t.Fatal(e)
					}
					closed := make(chan struct{})
					time.AfterFunc(100*time.Millisecond, func() {
						writer.Close()
						close(closed)
					})
					defer func() { <-closed }()
				case "unsealed":
					return nil
				case "unknown":
					return errors.New("lost")
				case "transient", "sibling", "restore":
					sibling := filepath.Join(root, "cindy-added.db")
					if kind == "restore" {
						sibling = db + ".bak.new"
					}
					if e := os.WriteFile(sibling, img.old, 0600); e != nil {
						t.Fatal(e)
					}
					if kind == "transient" {
						if e := os.Remove(sibling); e != nil {
							t.Fatal(e)
						}
					}
				}
				return seal()
			})
			tx.Close()
			success := kind == "commit" || kind == "registry" || kind == "checkpoint" || kind == "closing"
			if !called || committed != success || (err == nil) != success || result.Modified != success {
				t.Fatalf("callback=%v committed=%v result=%+v err=%v", called, committed, result, err)
			}
			if kind == "reopened" && !errors.Is(err, reopened) {
				t.Fatal("writer census was not repeated after native completion", err)
			}
			if !success && kind != "reopened" && kind != "unknown" && kind != "unsealed" && err.Error() != "cindy_joint_profile_membership_changed" {
				t.Fatal(err)
			}
			data, err := os.ReadFile(db)
			if err != nil || (!success && sum(data) != sum(img.old)) || (success && sum(data) != sum(img.new)) {
				t.Fatal("unexpected image", err)
			}
		})
	}
}

func TestCindyEmbeddedHistoricalReferences(t *testing.T) {
	for _, stmt := range []string{
		"CREATE TABLE schedule_runs(session_id TEXT); INSERT INTO schedule_runs VALUES('A')",
		"INSERT INTO messages VALUES('switch','B','agent_switch','{\"fromAgentKind\":\"codex\",\"fromSdkSessionId\":\"" + threadA + "\"}',2,NULL)",
		"INSERT INTO sessions VALUES('C','" + threadA + "','active','codex','same',1,'same')",
	} {
		o, path := cindyFixture(t)
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		if _, _, err = cindyBefore(o, false); err == nil {
			t.Fatal("accepted shared history", stmt)
		}
	}
}

// A minimal reproduction of the new 0177 schema shape. An unqualified
// trigger must stop the joint operation before any native work is started.
func TestCindyReviewReceiptTriggerRequiresQualification(t *testing.T) {
	o, path := cindyFixture(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE review_start_receipts(
        session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE
    );
    CREATE TRIGGER review_receipt_guard BEFORE DELETE ON sessions
    BEGIN SELECT RAISE(ABORT,'protected'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err = cindyBefore(o, false); err == nil || err.Error() != "cindy_controller_trigger_or_view_unqualified" {
		t.Fatalf("unexpected qualification for review trigger: %v", err)
	}
}
