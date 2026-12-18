package cindyrecords

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// The compressed database was created from empty tables using Cindy's own
// vec0 module. Its 315 schema definitions match the approved 0176 generation.
// Only SQLite metadata was consulted. All business rows are supplied below.
func reviewFixture(t *testing.T) (options, string) {
	t.Helper()
	opts, path := cindyFixture(t)
	file, err := os.Open(filepath.Join("testdata", "cindy_0176_empty.db.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile(filepath.Join("testdata", "0177_review_start_receipts.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	tables, err := jointTables(ctx, db)
	if err != nil || !tables.packaged || tables.byName["review_start_receipts"] {
		t.Fatalf("baseline schema: %v", err)
	}
	// Preserve the SQL text passed by the TypeScript runtime on Windows
	// even when Git has checked out the fixture with CRLF.
	if _, err := db.Exec("BEGIN;\n" + strings.ReplaceAll(string(migration), "\r\n", "\n") + "\nCOMMIT"); err != nil {
		t.Fatal(err)
	}
	tables, err = jointTables(ctx, db)
	if err != nil || !tables.packaged || !tables.byName["review_start_receipts"] {
		t.Fatalf("migrated schema: %v", err)
	}
	_, err = db.Exec(`PRAGMA foreign_keys=ON; BEGIN;
	INSERT INTO sessions(id,sdk_session_id,agent_kind,working_dir,created_at,updated_at)
	 VALUES('A',?,'codex','same',1,1),('B',?,'codex','same',1,1);
	INSERT INTO messages (id,client_id,session_id,role,content,created_at) VALUES
	 ('ma','ca','A','user','alpha',1),('mb','cb','B','user','bravo',1);
	INSERT INTO auto_review_projections(session_id,lead_id,revision,projected_revision,payload) VALUES
	 ('A','B',7,6,'{"version":1}'),('B','A',8,5,'{"version":1}'),('B','B',9,4,'{"version":1,"keep":"yes"}');
	INSERT INTO review_start_receipts
	 (source_session_id,operation_id,child_id,card_id,owner_scope,original_token,phase,revision,created_at,outcome) VALUES
	 ('A','op-a','absent-a','host-review-card:op-a','A-owner','sample-a','interrupted',1,1,NULL),
	 ('B','op-b','absent-b','host-review-card:op-b','B-owner','sample-b','interrupted',2,1,'{"version":1}'); COMMIT;`, threadA, threadB)
	if err != nil {
		t.Fatal(err)
	}
	return opts, path
}

func TestCindyReview0177RoundTrip(t *testing.T) {
	o, path := reviewFixture(t)
	f, img, err := cindyBefore(o, false)
	if err != nil {
		t.Fatal(err)
	}
	counts, ok := img.witness["owned_rows"].(map[string]int)
	if !ok || counts["review_start_receipts"] != 1 || counts["auto_review_projections"] != 2 ||
		counts["messages"] != 1 || counts["messages_fts"] != 1 || counts["messages_fts_rows"] != 1 {
		t.Fatal("incorrect approved cascade", counts)
	}
	if err := os.WriteFile(path, img.new, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cindyAfter(o, f); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"SELECT count(*)=1 AND min(id)='B' FROM sessions",
		"SELECT count(*)=1 AND min(id)='mb' AND min(content)='bravo' FROM messages",
		"SELECT count(*)=1 AND min(message_id)='mb' FROM messages_fts_rows",
		"SELECT count(*)=1 FROM messages_fts WHERE messages_fts MATCH 'bravo'",
		"SELECT count(*)=0 FROM messages_fts WHERE messages_fts MATCH 'alpha'",
		`SELECT count(*)=1 AND min(session_id)='B' AND min(lead_id)='B' AND min(revision)=9
		AND min(payload)='{"version":1,"keep":"yes"}' FROM auto_review_projections`,
		`SELECT count(*)=1 AND min(source_session_id)='B' AND min(operation_id)='op-b'
		AND min(revision)=2 AND min(outcome)='{"version":1}' FROM review_start_receipts`,
	} {
		var kept bool
		if e := db.QueryRow(q).Scan(&kept); e != nil || !kept {
			t.Fatal(q, e)
		}
	}
}

func TestCindyReview0177RefusesDrift(t *testing.T) {
	for _, tc := range []struct{ name, sql, block string }{
		{"application-trigger", "CREATE TRIGGER sqliteXstatCleanup AFTER DELETE ON sessions BEGIN SELECT 1; END", ""},
		{"retained-source", "UPDATE review_start_receipts SET child_id='A' WHERE source_session_id='B'", "cindy_joint_review_child_reference"},
		{"retained-child", "UPDATE review_start_receipts SET child_id='B' WHERE source_session_id='A'", "cindy_joint_review_child_reference"},
		{"same-native", "UPDATE sessions SET sdk_session_id='" + threadA + "' WHERE id='B'", "cindy_joint_protective_reference"},
		{"trigger-body", `DROP TRIGGER review_start_receipts_clear_history;
		CREATE TRIGGER review_start_receipts_clear_history AFTER DELETE ON sessions BEGIN DELETE FROM review_start_receipts; END`, ""},
		{"missing-index", "DROP INDEX uniq_review_start_receipts_child", ""},
		{"crossed-fts-rowids", `UPDATE messages_fts_rows SET message_id='tmp' WHERE message_id='ma';
		UPDATE messages_fts_rows SET message_id='ma' WHERE message_id='mb';
		UPDATE messages_fts_rows SET message_id='mb' WHERE message_id='tmp'`, "cindy_joint_fts_mapping_unqualified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, path := reviewFixture(t)
			db, e := sql.Open("sqlite", path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = db.Exec(tc.sql); e != nil {
				t.Fatal(e)
			}
			if e = db.Close(); e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = cindyBefore(o, false); e == nil || tc.block != "" && e.Error() != tc.block {
				t.Fatalf("unsupported image accepted or wrong refusal: %v", e)
			}
			after, e := os.ReadFile(path)
			if e != nil || sum(before) != sum(after) {
				t.Fatal("source was changed", e)
			}
		})
	}
}

func TestCindyReview0177CrashRecovery(t *testing.T) {
	if phase := os.Getenv("RATEL_TEST_CINDY_REVIEW_CRASH"); phase != "" {
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			t.Fatal(err)
		}
		v, err := hostfs.DecodeJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		parent := v.(doc)
		f := cindyObj(parent["frontend"])
		child, err := legacy.JointFrontendChild(parent, "cindy", "cindy_joint_database")
		if err != nil {
			t.Fatal(err)
		}
		tx, err := hostfs.StartFileTransaction()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Close()
		_, err = legacy.ExecuteOfflineGroup(str(f["profile"]), child, tx, f["approved_directory_metadata"].([]any), func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
			checkpoint := func(id, stage string, modified bool) error {
				if stage == "mutation_observed" && phase == "native-complete" {
					os.Exit(77)
				}
				if err := mark(id, stage, modified); err != nil {
					return err
				}
				if stage == "mutation_observed" && phase == "frontend-committed" {
					os.Exit(77)
				}
				return nil
			}
			return cindyTransaction(cindyParams(parent), f, tx, checkpoint, func() error { return nil }, func(*hostfs.FileTransaction, func() error) error {
				// Stand in for the external native callback; O_EXCL catches replay.
				p := filepath.Join(os.Getenv("RATEL_CHECKOUT"), "test-native-dispatch")
				file, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					return err
				}
				if err = file.Close(); err != nil {
					return err
				}
				if phase == "dispatched" {
					os.Exit(77)
				}
				return nil
			})
		})
		t.Fatalf("crash point was not reached: %v", err)
	}
	for _, phase := range []string{"dispatched", "native-complete", "frontend-committed"} {
		t.Run(phase, func(t *testing.T) {
			o, path := reviewFixture(t)
			backup := copyMigrationFixture(t, path)
			o["cindy_migration_backups"] = []string{"true"}
			extendReviewFixture(t, path)
			f, img, err := cindyBefore(o, false)
			if err != nil {
				t.Fatal(err)
			}
			parent := cindyTestParent(t, "joint-cindy-review0177", o, f)
			raw, err := legacy.CanonicalJSON(parent)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestCindyReview0177CrashRecovery$")
			cmd.Stdin = bytes.NewReader(raw)
			cmd.Env = append(os.Environ(), "RATEL_TEST_CINDY_REVIEW_CRASH="+phase)
			out, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 77 {
				t.Fatalf("unexpected helper exit: %v %s", err, out)
			}
			if _, err = os.Stat(filepath.Join(os.Getenv("RATEL_CHECKOUT"), "test-native-dispatch")); err != nil {
				t.Fatal("native callback never entered", err)
			}
			reopened, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			committed := phase == "frontend-committed"
			restored, err := os.ReadFile(backup)
			b := img.backups[backup]
			if err != nil || committed && !bytes.Equal(restored, b.new) || !committed && !bytes.Equal(restored, b.old) {
				t.Fatal("main and recovery copy did not commit together", err)
			}
			if committed && !bytes.Equal(reopened, img.new) || !committed && !bytes.Equal(reopened, img.old) {
				t.Fatal("wrong recovered frontend image")
			}
			for _, verb := range []string{"status", "verify", "apply"} {
				result, err := CindyJointFront(verb, parent, func(*hostfs.FileTransaction, func() error) error {
					t.Fatal("recovery dispatched the native request again")
					return nil
				})
				if result["mutation_started"] != true {
					t.Fatal(verb, result, err)
				}
				if committed {
					if err != nil || result["modified"] != true || result["goal_status"] != "complete" {
						t.Fatal(verb, result, err)
					}
				} else if err == nil || result["goal_status"] != "unknown" {
					t.Fatal(verb, result, err)
				}
			}
		})
	}
}
