package cindyrecords

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const staleID = "30000000-0000-4000-8000-000000000000"

func missingFixture(t *testing.T) (options, string, string) {
	t.Helper()
	o, live, rollout := locationFixture(t, true)
	path := strings.Replace(live, threadA, staleID, 1)
	absent := strings.Replace(rollout, threadA, staleID, 1)
	writeCindyTestJSON(t, path, doc{"threadId": staleID, "path": absent, "sqliteHome": last(o, "cindy_codex_home")})
	o["record_id"] = []string{staleID}
	o["cindy_orphans"] = []string{"true"}
	o["delete_action"] = []string{"plan"}
	return o, path, absent
}

func TestCindyStaleApproval(t *testing.T) {
	for _, mode := range []string{"present", "title", "backup", "active", "ambiguous", "missing-history", "wrong-id", "wrong-path", "duplicate", "pending", "run", "backup-flag", "wrong-hash", "replacement", "arrived", "location-drift", "backup-drift", "commit", "lost-result"} {
		t.Run(mode, func(t *testing.T) {
			o, path, absent := missingFixture(t)
			home, db := last(o, "cindy_codex_home"), last(o, "cindy_db")
			backup := copyMigrationFixture(t, db)
			switch mode {
			case "present":
				indexedTestRollout(t, home, staleID)
			case "title":
				writeCindyTestJSON(t, filepath.Join(home, "session_index.jsonl"), doc{"id": staleID, "thread_name": "keep"})
			case "active":
				runCindyFixtureSQL(t, db, "UPDATE sessions SET sdk_session_id='"+staleID+"' WHERE id='B'")
			case "backup":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET sdk_session_id='"+staleID+"' WHERE id='A'")
			case "ambiguous":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET sdk_session_id=' "+staleID+"' WHERE id='A'")
			case "missing-history":
				runCindyFixtureSQL(t, backup, "DROP TABLE messages")
			case "wrong-id":
				o["record_id"] = []string{staleID[:12]}
			case "wrong-path":
				writeCindyTestJSON(t, path, doc{"threadId": staleID, "path": strings.Replace(absent, staleID, threadB, 1)})
			case "duplicate":
				o["record_id"] = []string{staleID, staleID}
			case "pending":
				writeCindyTestJSON(t, path+".lock", doc{})
			case "run":
				o["delete_action"] = []string{"run"}
			case "backup-flag":
				o["cindy_migration_backups"] = []string{"true"}
			}
			raw, rc, handled := LocationOperation([]string{"delete"}, o)
			if !handled {
				t.Fatal("missed location route")
			}
			switch mode {
			case "commit", "lost-result", "replacement", "arrived", "location-drift", "wrong-hash", "backup-drift":
				if rc != 0 {
					t.Fatal(raw)
				}
			default:
				if rc == 0 {
					t.Fatal("unqualified approval")
				}
				return
			}
			plan := raw.(doc)
			p, err := legacy.ReadPlan(str(plan["plan_path"]))
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "wrong-hash":
				args := options{"delete_action": {"apply"}, "operation_id": {str(p["operation_id"])}, "authorized_plan_sha256": {strings.Repeat("0", 64)}, "clients_closed": {"true"}}
				if _, rc, ok := LocationOperation([]string{"delete"}, args); !ok || rc == 0 {
					t.Fatal("accepted stale hash")
				}
				return
			case "replacement":
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(path, path+".original"); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, b, 0600); err != nil {
					t.Fatal(err)
				}
			case "arrived":
				indexedTestRollout(t, home, staleID)
			case "location-drift":
				writeCindyTestJSON(t, path, doc{"threadId": staleID, "path": absent})
			case "backup-drift":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET updated_at=444")
			}
			calls := 0
			closed := func() error {
				calls++
				if mode == "lost-result" && calls == 3 {
					return bad("simulated_census_failure")
				}
				return nil
			}
			result, err := cindyJointFront("apply", p, nil, closed)
			if mode != "commit" {
				if err == nil && result["goal_status"] == "complete" {
					t.Fatal("ignored drift")
				}
				if _, err := os.Stat(path); err != nil {
					t.Fatal("lost location", err)
				}
				if mode == "lost-result" {
					for _, verb := range []string{"status", "verify"} {
						r, _ := cindyJointFront(verb, p, nil, func() error { t.Fatal("replayed mutation"); return nil })
						if r["goal_status"] == "complete" || r["mutation_started"] != true {
							t.Fatal("lost interruption facts", r)
						}
					}
				}
				return
			}
			if err != nil || result["goal_status"] != "complete" {
				t.Fatal(result, err)
			}
			if _, err = os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("location still present")
			}
			for _, verb := range []string{"status", "verify", "apply"} {
				result, err = cindyJointFront(verb, p, nil, func() error { t.Fatal("replayed deletion"); return nil })
				if err != nil || result["goal_status"] != "complete" {
					t.Fatal(result, err)
				}
			}
			raw, rc, handled = LocationOperation([]string{"operation", "verify"}, options{"operation_id": {str(p["operation_id"])}})
			r := raw.(doc)
			if !handled || rc != 0 || r["goal_satisfied"] != true || r["batches"].([]doc)[0]["status"] != "complete" || r["modified"] != true {
				t.Fatal("lost batch history", r)
			}
		})
	}
}

func TestCindyOrphanTreeApproval(t *testing.T) {
	for _, mode := range []string{"active", "no-approval", "flag-alone", "id-alone", "wrong-session", "duplicate", "bare-session", "other-ref", "live-messages", "wrong-root", "mixed", "no-location", "no-copy", "lost-native", "commit"} {
		t.Run(mode, func(t *testing.T) {
			o, loc, _ := locationFixture(t, true)
			path := last(o, "cindy_db")
			runCindyFixtureSQL(t, path, "ALTER TABLE sessions ADD COLUMN created_at INTEGER DEFAULT 1")
			backup := copyMigrationFixture(t, path)
			o["cindy_orphans"] = []string{"true"}
			o["codex_bin"] = []string{filepath.Join(t.TempDir(), "codex.exe")}
			o["cindy_migration_backups"] = []string{"true"}
			o["record_id"] = []string{"cindy:A", threadA}
			if mode != "active" {
				runCindyFixtureSQL(t, path, "DELETE FROM sessions WHERE id='A'")
				if mode != "live-messages" {
					runCindyFixtureSQL(t, path, "DELETE FROM messages WHERE session_id='A'")
				}
			}
			switch mode {
			case "no-copy":
				runCindyFixtureSQL(t, backup, "DELETE FROM sessions WHERE id='A';DELETE FROM messages WHERE session_id='A'")
				fallthrough
			case "no-approval":
				delete(o, "cindy_migration_backups")
				o["record_id"] = []string{threadA}
			case "flag-alone":
				o["record_id"] = []string{threadA}
			case "id-alone":
				delete(o, "cindy_migration_backups")
			case "wrong-session":
				o["record_id"][0] = "cindy:B"
			case "bare-session":
				o["record_id"][0] = "A"
			case "duplicate":
				o["record_id"] = append(o["record_id"], "cindy:A")
			case "other-ref":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET sdk_session_id='"+threadA+"' WHERE id='B'")
			case "wrong-root":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET sdk_session_id='"+threadB+"' WHERE id='A'")
			case "mixed":
				o["record_id"] = append(o["record_id"], staleID)
			case "no-location":
				if err := os.Remove(loc); err != nil {
					t.Fatal(err)
				}
			}
			f, err := CindyJointPlan(o)
			if mode != "commit" && mode != "lost-native" && mode != "no-copy" {
				if err == nil {
					t.Fatal("unqualified orphan plan")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			a := f["actions"].([]doc)[0]
			changed := cindyObj(a["migration_backups"])
			if (len(changed) == 1) != (mode != "no-copy") || f["native_absence"] != nil {
				t.Fatal("wrong backup scope")
			}
			p := cindyTestParent(t, "joint-cindy-orphan", o, f)
			before, err := os.ReadFile(backup)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			r, err := cindyJointFront("apply", p, func(_ *hostfs.FileTransaction, seal func() error) error {
				calls++
				if mode == "lost-native" {
					return bad("unknown_native_result")
				}
				return seal()
			}, func() error { return nil })
			if calls != 1 {
				t.Fatal("wrong provider count", calls, err)
			}
			after, readErr := os.ReadFile(backup)
			if readErr != nil || (sum(before) != sum(after)) != (mode == "commit") {
				t.Fatal("wrong recovery image", readErr)
			}
			if mode == "lost-native" {
				if _, e := os.Stat(loc); e != nil || r["goal_status"] != "unknown" || r["mutation_started"] != true {
					t.Fatal("unconfirmed native success", r, e)
				}
				for _, verb := range []string{"status", "verify"} {
					v, _ := cindyJointFront(verb, p, nil, nil)
					if v["goal_status"] != "unknown" || v["mutation_started"] != true || r["modified"] == true && v["modified"] != true {
						t.Fatal("lost native uncertainty", v)
					}
				}
				return
			}
			if err != nil || r["goal_status"] != "complete" {
				t.Fatal(r, err)
			}
			if _, err := os.Stat(loc); !os.IsNotExist(err) {
				t.Fatal("location survived")
			}
			if b, e := os.ReadFile(path); e != nil || sum(b) != f["original_sha256"] {
				t.Fatal("live database changed", e)
			}
			if v, e := cindyJointFront("verify", p, nil, nil); e != nil || v["goal_status"] != "complete" {
				t.Fatal(v, e)
			}
		})
	}
}
