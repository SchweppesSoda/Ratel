package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const desktopA = "85cb2c0c-e8ae-4a9d-a106-082113ef125b"
const desktopB = "6677b298-f37f-4b31-8770-bd03f40dc205"

func TestDesktopStructuredReferences(t *testing.T) {
	ids := map[string]bool{desktopA: true}
	raw := []byte(`{"history":["text ` + desktopA + `","remote:` + desktopA + `","local:` + desktopA + `","chatgpt:project:` + desktopA + `"],"permissions-` + desktopA + `":{"mode":1},"other":{"current":"` + desktopA + `","keep":9007199254740993}}`)
	b, n, err := desktopJSONImage(raw, ids)
	if err != nil || n != 4 || !strings.Contains(string(b), "9007199254740993") || strings.Count(string(b), desktopA) != 2 {
		t.Fatalf("scope changed: %s (%d) %v", b, n, err)
	}
	for _, r := range []string{`{"` + desktopB + `":["` + desktopA + `"]}`, `{"` + desktopA + `":{"also":"` + desktopB + `"}}`, `{"electron-owner-atoms:other":{"ids":["` + desktopA + `"]}}`, `{"x":1,"x":2}`} {
		if _, _, err = desktopJSONImage([]byte(r), ids); err == nil {
			t.Fatal("ambiguous JSON accepted")
		}
	}
}

func TestDesktopJointGlobalSettings(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(desktopSettingsDDL + "; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	keeper := `{ "data": 9007199254740993, "id":"` + desktopB + `" }`
	for _, row := range [][3]string{
		{"global", "projectless-thread-ids", `["` + desktopA + `","` + desktopB + `","remote:` + desktopA + `"]`},
		{"atom", "permissions-" + desktopA, `{"mode":"workspace"}`},
		{"electron-owner-atoms:other", "keep", keeper},
		{"electron-owner-atoms:other", "private", `["` + desktopA + `"]`},
	} {
		if _, err = db.Exec("INSERT INTO settings VALUES(?,?,?)", row[0], row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = desktopEditSettings(ctx, db, []string{desktopA}); err == nil {
		t.Fatal("private owner was not protected")
	}
	if _, err = db.Exec("DELETE FROM settings WHERE key='private'"); err != nil {
		t.Fatal(err)
	}
	counts, err := desktopEditSettings(ctx, db, []string{desktopA})
	if err != nil || counts["references"] != 2 {
		t.Fatal(counts, err)
	}
	for key, want := range map[string]string{"keep": keeper, "projectless-thread-ids": `["` + desktopB + `","remote:` + desktopA + `"]`} {
		var got string
		if err = db.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&got); err != nil || got != want {
			t.Fatal(key, got, err)
		}
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM settings").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err = db.Exec("PRAGMA user_version=2"); err != nil {
		t.Fatal(err)
	}
	if _, err = desktopEditSettings(ctx, db, []string{desktopB}); err == nil {
		t.Fatal("unqualified settings version")
	}
}

func desktopTestPlan(t *testing.T, root string) doc {
	t.Helper()
	proof, e := DesktopJointPlan(options{"codex_home": {root}, "record_id": {desktopA}})
	if e != nil {
		t.Fatal(e)
	}
	profile := str(proof["profile"])
	aid := proof["actions"].([]doc)[0]["action_id"]
	batch := doc{"location": profile, "storage_id": "storage-" + sha([]byte(profile))[:16], "child_operation_id": "joint-native-desktop-test-2", "mutation_family": "delete_frontend_session", "action_ids": []any{aid}}
	parent := doc{"operation_id": "joint-native-desktop-test", "frontend": proof, "child_batches": []any{doc{}, batch}}
	parent["plan_sha256"], e = legacy.PlanHash(parent)
	if e != nil {
		t.Fatal(e)
	}
	v, e := hostfs.DecodeJSON([]byte(canonical(parent)))
	if e != nil {
		t.Fatal(e)
	}
	return v.(doc)
}

func TestDesktopJointLeaseAndRecovery(t *testing.T) {
	for _, scenario := range []string{"confirmed", "unconfirmed", "reopened"} {
		t.Run(scenario, func(t *testing.T) {
			fail := scenario != "confirmed"
			root := isolatedOperationHome(t)
			dir := filepath.Join(root, "sqlite")
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
			for _, name := range []string{"codex.db", "codex-dev.db"} {
				db, e := sql.Open("sqlite", filepath.Join(dir, name))
				if e != nil {
					t.Fatal(e)
				}
				_, e = db.Exec(`CREATE TABLE local_thread_catalog(host_id TEXT,thread_id TEXT,display_title TEXT,UNIQUE(host_id,thread_id));
                    CREATE TABLE local_thread_catalog_metadata(id INTEGER PRIMARY KEY,catalog_revision INTEGER);
                    INSERT INTO local_thread_catalog_metadata VALUES(1,30);
                    INSERT INTO local_thread_catalog VALUES ('local','` + desktopA + `','same'),('local','` + desktopB + `','same'),('remote','` + desktopA + `','remote');`)
				if e != nil {
					t.Fatal(e)
				}
				if e = db.Close(); e != nil {
					t.Fatal(e)
				}
			}
			for _, n := range desktopStates {
				if e := os.WriteFile(filepath.Join(root, n), []byte(`{"ids":["`+desktopA+`","`+desktopB+`"]}`), 0600); e != nil {
					t.Fatal(e)
				}
			}
			p := desktopTestPlan(t, root)
			calls := 0
			run := func() error {
				calls++
				for _, path := range []string{filepath.Join(dir, "codex-dev.db"), filepath.Join(dir, "codex.db"), filepath.Join(root, desktopStates[0]), filepath.Join(root, desktopStates[1]), filepath.Join(root, desktopSettings[0]), filepath.Join(root, desktopSettings[1]+"-journal"), filepath.Join(dir, "codex.db-wal"), filepath.Join(dir, "unexpected.db")} {
					f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0600)
					if e == nil {
						f.Close()
						t.Fatalf("concurrent writer admitted at %s", path)
					}
				}
				if scenario == "unconfirmed" {
					return errors.New("reply unavailable")
				}
				return nil
			}
			checkClosed := func() error {
				if scenario == "reopened" && calls != 0 {
					return errors.New("fixture writer reopened")
				}
				return nil
			}
			r, e := desktopJointFront("apply", p, run, checkClosed)
			if calls != 1 || r["mutation_started"] != true {
				t.Fatal(calls, r, e)
			}
			for _, verb := range []string{"status", "verify", "apply"} {
				r, e = desktopJointFront(verb, p, run, checkClosed)
				if calls != 1 || r["mutation_started"] != true {
					t.Fatal("replayed original request or lost evidence", r, e)
				}
				if fail && r["goal_status"] != "unknown" || !fail && (e != nil || r["goal_status"] != "complete" || r["modified"] != true) {
					t.Fatal(r, e)
				}
			}
			if fail {
				got, _, _, e := desktopSnapshot(root)
				if e != nil || canonical(got) != canonical(p["frontend"].(doc)["before"]) {
					t.Fatal("lost reply changed Desktop", e)
				}
			}
		})
	}
}
