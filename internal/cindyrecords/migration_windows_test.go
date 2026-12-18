package cindyrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCindyFixtureSQL(t *testing.T, path, q string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

func extendReviewFixture(t *testing.T, path string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "0178_video_settlements.sql"))
	if err != nil {
		t.Fatal(err)
	}
	runCindyFixtureSQL(t, path, strings.ReplaceAll(string(body), "\r\n", "\n")+`
	INSERT INTO video_settlements(ref,owner,task_id,gateway_origin,poll_path,model,session_id,created_at,observed_at,attempt,currency,state)
	VALUES('keep','owner','task','service','poll','fixture','B',1,1,1,'USD','pending');
	INSERT INTO daily_session_usage(day,session_id,tokens,updated_at) VALUES('2026-12-14','A',3,1);
	INSERT INTO plugin_usage_subjects(id,source_kind,ghost_id,display_name,recording_started_at)
	VALUES('subject','plugin','fixture','test',1);
	INSERT INTO plugin_usage_events(call_id,subject_id,history_generation,occurred_at,tool_name,session_id)
	VALUES('call','subject',1,1,'test','A');
	INSERT INTO auxiliary_usage_receipts(receipt_id,provider_id,model,source,session_id,transport,day,recorded_at)
	VALUES('receipt','provider','model','tool','A','test','2026-12-14',1);`)
}

func copyMigrationFixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backup := path + ".bak.2026-12-14T12-00-00-001Z"
	if err = os.WriteFile(backup, b, 0600); err != nil {
		t.Fatal(err)
	}
	return backup
}

func TestCindyAdditiveSchema(t *testing.T) {
	for _, test := range []struct {
		name, q string
		ok      bool
	}{
		{"unrelated", "CREATE TABLE later(id INTEGER PRIMARY KEY); CREATE INDEX later_i ON later(id)", true},
		{"populated", "CREATE TABLE later(id TEXT); INSERT INTO later VALUES('A')", false},
		{"billing", "UPDATE video_settlements SET session_id='A'", false},
		{"unknown-fk", "CREATE TABLE later(id TEXT REFERENCES sessions(id) ON DELETE CASCADE)", false},
		{"trigger", "CREATE TRIGGER lost AFTER DELETE ON sessions BEGIN DELETE FROM video_settlements;END", false},
		{"missing-index", "DROP INDEX video_settlements_owner_due_idx", false},
		{"missing-core", "DROP INDEX uniq_review_start_receipts_child", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			o, path := reviewFixture(t)
			extendReviewFixture(t, path)
			runCindyFixtureSQL(t, path, test.q)
			f, img, err := cindyBefore(o, false)
			if (err == nil) != test.ok {
				t.Fatal("wrong preflight", err)
			}
			if !test.ok {
				return
			}
			if err = os.WriteFile(path, img.new, 0600); err != nil {
				t.Fatal(err)
			}
			if err = cindyAfter(o, f); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCindyMigrationApproval(t *testing.T) {
	for _, mode := range []string{"commit", "replaced", "other-account", "different-origin", "different-native", "sidecar", "unsupported", "no-match", "other-reference", "late", "orphan-messages", "missing-messages"} {
		t.Run(mode, func(t *testing.T) {
			o, path := reviewFixture(t)
			backup := copyMigrationFixture(t, path)
			if _, _, err := cindyBefore(o, false); err == nil {
				t.Fatal("missing backup consent")
			}
			o["cindy_migration_backups"] = []string{"true"}
			switch mode {
			case "other-account":
				if err := os.Rename(backup, filepath.Join(filepath.Dir(path), "cindy-other.db.bak.2026-12-14T12-00-00-001Z")); err != nil {
					t.Fatal(err)
				}
			case "different-origin":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET created_at=2 WHERE id='A'")
			case "different-native":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET sdk_session_id='other' WHERE id='A'")
			case "other-reference":
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET sdk_session_id='"+threadA+"' WHERE id='B'")
			case "sidecar":
				if err := os.WriteFile(backup+"-wal", nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "unsupported":
				runCindyFixtureSQL(t, backup, "CREATE TRIGGER other AFTER DELETE ON sessions BEGIN SELECT 1;END")
			case "no-match":
				runCindyFixtureSQL(t, backup, "PRAGMA foreign_keys=ON;DELETE FROM sessions WHERE id='A';DROP INDEX uniq_review_start_receipts_child")
			case "orphan-messages":
				runCindyFixtureSQL(t, backup, "PRAGMA foreign_keys=OFF;DELETE FROM sessions WHERE id='A'")
			case "missing-messages":
				runCindyFixtureSQL(t, backup, "PRAGMA foreign_keys=OFF;DROP TABLE messages")
			}
			f, img, err := cindyBefore(o, false)
			switch mode {
			case "no-match":
				if err != nil || len(img.backups) != 0 {
					t.Fatal(err)
				}
				return
			case "commit", "replaced", "late":
				if err != nil || len(img.backups) != 1 {
					t.Fatal(err)
				}
			default:
				if err == nil {
					t.Fatal("accepted drift")
				}
				return
			}
			if err = os.WriteFile(path, img.new, 0600); err != nil {
				t.Fatal(err)
			}
			if err = cindyAfter(o, f); err == nil {
				t.Fatal("accepted leftover backup record")
			}
			if mode == "replaced" {
				if err = os.Rename(backup, backup+".old"); err != nil {
					t.Fatal(err)
				}
				if err = os.Remove(backup + ".old"); err != nil {
					t.Fatal(err)
				}
			}
			if err = os.WriteFile(backup, img.backups[backup].new, 0600); err != nil {
				t.Fatal(err)
			}
			if mode == "late" {
				runCindyFixtureSQL(t, backup, "UPDATE sessions SET updated_at=99 WHERE id='B'")
			}
			if err = cindyAfter(o, f); (err == nil) != (mode == "commit") {
				t.Fatal("unexpected verification", err)
			}
		})
	}
}
