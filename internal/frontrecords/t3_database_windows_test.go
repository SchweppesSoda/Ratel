package frontrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// This fixture exercises selection independently of the full product DDL gate.
func t3TestRows(t *testing.T, extra string) (*sql.Tx, map[string]string) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	_, err = tx.Exec(`
		CREATE TABLE projection_threads(thread_id);
		CREATE TABLE orchestration_v2_projection_threads(thread_id,fork_run_ids_json);
		CREATE TABLE orchestration_v2_projection_runs(thread_id,run_id,status);
		CREATE TABLE orchestration_v2_projection_provider_sessions(thread_id,provider_session_id,status);
		CREATE TABLE orchestration_v2_projection_provider_session_bindings(thread_id,provider_session_id);
		CREATE TABLE orchestration_v2_projection_subagents(thread_id,child_thread_id);
		CREATE TABLE orchestration_v2_projection_context_transfers(source_thread_id,target_thread_id);
		CREATE TABLE orchestration_v2_effect_outbox(thread_id,status);
		CREATE TABLE projection_thread_sessions(thread_id,status);
		CREATE TABLE provider_session_runtime(thread_id,status,resume_cursor_json);
		CREATE TABLE peer_environment_links(environment_id);
		CREATE TABLE pending_settle_scripts(thread_id,settled_at);
		CREATE TABLE scheduled_tasks(thread_id,pending_outcome_thread_id);
		CREATE TABLE workflow_steps(run_id,payload_json);
		CREATE TABLE orchestration_events(aggregate_kind,stream_id,payload_json);
		CREATE TABLE orchestration_v2_events(thread_id,payload_json);
		CREATE TABLE orchestration_command_receipts(command_id,aggregate_kind,aggregate_id,command_type,status,error);
		CREATE TABLE keeper(created_at DATETIME, private BLOB);
		INSERT INTO keeper VALUES ('2026-12-10 12:00:00',X'0001');
		INSERT INTO projection_threads VALUES ('first');
		INSERT INTO orchestration_v2_projection_threads VALUES ('second','[]');
		INSERT INTO orchestration_v2_projection_runs VALUES ('second','run-1','completed');
		INSERT INTO orchestration_events VALUES ('thread','first','{"ref":{"nativeId":"native-1"}}');
		INSERT INTO orchestration_command_receipts VALUES ('cmd-1','thread','orphan','thread.visit','rejected','private');
	` + extra)
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]string{}
	if err = query(t.Context(), tx, "SELECT name,sql FROM sqlite_schema WHERE type='table'", func(row doc) error {
		tables[text(row["name"])] = text(row["sql"])
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return tx, tables
}

func TestT3ResetOwnership(t *testing.T) {
	for _, tc := range []struct{ name, sql, want string }{
		{"both generations", "", ""},
		{"missing", "INSERT INTO projection_threads VALUES ('third')", "database_reset_requires_all_thread_ids"},
		{"pending", "INSERT INTO pending_settle_scripts VALUES ('first',1)", "pending_settle_script"},
		{"active", "INSERT INTO provider_session_runtime VALUES ('first','running',NULL)", "database_reset_not_quiescent"},
		{"peer event", `INSERT INTO orchestration_events VALUES ('thread','first','{"delegatedFrom":{}}')`, "peer_thread_closure_unqualified"},
		{"foreign child", "INSERT INTO orchestration_v2_projection_subagents VALUES ('first','third')", "cross_thread_reference"},
		{"transfer", "INSERT INTO orchestration_v2_projection_context_transfers VALUES (NULL,'second')", "cross_thread_reference"},
		{"workflow run", "INSERT INTO workflow_steps VALUES ('run-1',NULL)", "workflow_or_feedback_reference"},
		{"workflow handle", `INSERT INTO workflow_steps VALUES (NULL,'{"handle":"native\u002d1"}')`, "workflow_or_feedback_reference"},
		{"scheduled", "INSERT INTO scheduled_tasks VALUES (NULL,'second')", "workflow_or_feedback_reference"},
		{"fork", `UPDATE orchestration_v2_projection_threads SET fork_run_ids_json='["outside"]'`, "shared_fork_history"},
		{"unselected", `INSERT INTO orchestration_events VALUES ('project','other','{"origin":"first"}')`, "unselected_restore_reference"},
		{"shared binding", `INSERT INTO orchestration_v2_projection_provider_sessions VALUES ('second','session','stopped');
			INSERT INTO orchestration_v2_projection_provider_session_bindings VALUES ('outside','session')`, "unselected_restore_reference"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, tables := t3TestRows(t, tc.sql)
			changes, err := t3Changes(t.Context(), tx, tables, []string{"first", "second"}, t3Reset)
			if tc.want != "" {
				if err == nil || err.Error() != "t3code_"+tc.want {
					t.Fatalf("want %s, got %v", tc.want, err)
				}
				return
			}
			if err != nil || len(changes) != 4 {
				t.Fatalf("unexpected ownership: %v %v", changes, err)
			}
		})
	}
}

func TestT3OrphanReceiptScope(t *testing.T) {
	for _, change := range []string{
		"UPDATE orchestration_command_receipts SET status='accepted'",
		"UPDATE orchestration_command_receipts SET command_type='thread.delete'",
		"INSERT INTO orchestration_command_receipts SELECT * FROM orchestration_command_receipts",
		"INSERT INTO orchestration_v2_projection_subagents VALUES ('first','orphan')",
		"INSERT INTO pending_settle_scripts VALUES ('orphan',1)",
		"INSERT INTO orchestration_events VALUES ('thread','orphan','{}')",
		"DELETE FROM orchestration_command_receipts",
	} {
		tx, tables := t3TestRows(t, change)
		if _, err := t3Changes(t.Context(), tx, tables, []string{"orphan"}, t3Visits); err == nil {
			t.Errorf("accepted %s", change)
		}
	}
	tx, tables := t3TestRows(t, "")
	ctx := t.Context()
	changes, err := t3Changes(ctx, tx, tables, []string{"orphan"}, t3Visits)
	if err != nil || len(changes) != 1 || changes[0].table != t3Receipts || changes[0].count != 1 {
		t.Fatalf("unexpected receipt scope: %v %v", changes, err)
	}
	before, err := t3Retained(ctx, tx, tables, changes, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("DELETE FROM " + t3Receipts + " WHERE " + changes[0].predicate); err != nil {
		t.Fatal(err)
	}
	after, err := t3Retained(ctx, tx, tables, nil, false)
	if err != nil || before != after {
		t.Fatalf("keeper changed: %v", err)
	}
	if _, err = tx.Exec("UPDATE keeper SET private=X'0002'"); err != nil {
		t.Fatal(err)
	}
	if changed, err := t3Retained(ctx, tx, tables, nil, false); err != nil || changed == before {
		t.Fatalf("private column not covered: %v", err)
	}
}

func TestT3PlanScopeBinding(t *testing.T) {
	root := t.TempDir()
	ids := []string{"first", "second"}
	w := doc{"binding": t3Reset, "profile": root, "manifest": filepath.Join(t.TempDir(), "approval.json"), "selected": ids}
	p := doc{"operation_id": "example", "proof": w, "plan_sha256": strings.Repeat("a", 64), "actions": []doc{t3Action(w)},
		"scope": doc{"client": "t3code", "record_ids": ids, "binding_schema": t3Reset}, "approved_directory_metadata": []string{root, t3Data(root)}}
	child, err := t3Child(p)
	if err != nil {
		t.Fatal(err)
	}
	p["plan_sha256"] = strings.Repeat("b", 64)
	if other, err := t3Child(p); err != nil || other["plan_sha256"] == child["plan_sha256"] {
		t.Fatalf("parent hash not bound: %v", err)
	}
	for _, v := range [][]string{nil, {"first"}, {"first", "first"}, {"second", "first"}, {"first", "*"}} {
		w["selected"] = v
		if _, err = t3Child(p); err == nil {
			t.Errorf("accepted changed selection %q", v)
		}
	}
	w["selected"] = ids
	delete(p, "approved_directory_metadata")
	if _, err = t3Child(p); err == nil {
		t.Error("missing directory approval accepted")
	}
}

func TestT3JointRetainedReferences(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"single", "", ""},
		{"shared native", `INSERT INTO orchestration_v2_events VALUES ('second','{"restore":"NATIVE-1"}')`, "unselected_restore_reference"},
		{"escaped handle", `INSERT INTO workflow_steps VALUES ('other','{"source":"prefix:\u006eative-1"}')`, "workflow_or_feedback_reference"},
		{"compound command", `UPDATE orchestration_command_receipts SET command_id='other:cascade:first'`, "unselected_restore_reference"},
		{"linked keeper", `INSERT INTO orchestration_v2_projection_context_transfers VALUES ('second','first')`, "cross_thread_reference"},
		{"pending", `INSERT INTO pending_settle_scripts VALUES ('first',1)`, "pending_settle_script"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, tables := t3TestRows(t, tc.extra)
			changes, err := t3Changes(t.Context(), tx, tables, []string{"first"}, t3Joint)
			if tc.want != "" {
				if err == nil || err.Error() != "t3code_"+tc.want {
					t.Fatalf("want %s, got %v", tc.want, err)
				}
				return
			}
			if err != nil || len(changes) != 2 || changes[0].table != "projection_threads" || changes[1].table != "orchestration_events" {
				t.Fatalf("unexpected cascade: %v %v", changes, err)
			}
		})
	}
}

func TestT3JointSearchPreservesMembership(t *testing.T) {
	tx, tables := t3TestRows(t, `
		CREATE TABLE orchestration_v2_projection_messages(message_id,thread_id,streaming,payload_json);
		CREATE TABLE orchestration_v2_projection_turn_items(thread_id,payload_json);
		CREATE TABLE orchestration_v2_message_search(rowid INTEGER PRIMARY KEY);
		INSERT INTO orchestration_v2_projection_messages VALUES ('one','first',0,'{}'),('two','second',0,'{}'),('three','second',0,'{}');
		INSERT INTO orchestration_v2_message_search VALUES (1),(2);
		CREATE TEMP TABLE ratel_selected(id);
		INSERT INTO ratel_selected VALUES ('first');
	`)
	delete(tables, v2+"threads") // Fixture has no provider projection.
	if err := t3JointRelations(t.Context(), tx, tables); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("DELETE FROM " + t3Search + " WHERE rowid=1"); err != nil {
		t.Fatal(err)
	}
	if err := t3CheckSearch(t.Context(), tx); err != nil {
		t.Fatalf("unchanged keeper index: %v", err)
	}
	if _, err := tx.Exec("UPDATE " + t3Search + " SET rowid=3"); err != nil {
		t.Fatal(err)
	}
	if err := t3CheckSearch(t.Context(), tx); err == nil {
		t.Fatal("accepted changed membership with the same row count")
	}
}

func TestT3JointPiSessionIdentity(t *testing.T) {
	base := t.TempDir()
	for _, key := range []string{"APPDATA", "USERPROFILE", "HOME"} {
		t.Setenv(key, base)
	}
	t.Setenv("PI_SESSION_FILE", "")
	agent, sessions := filepath.Join(base, "agent"), filepath.Join(base, "separate")
	for _, dir := range []string{agent, sessions} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(sessions, "a.jsonl")
	w := doc{"pi_agent_dir": agent, "native_root": sessions}
	read := func(approved ...string) (doc, error) {
		return t3PiSessions(w, map[string][]string{"one": {file}}, approved)
	}
	write := func(id string) {
		value := doc{"type": "session", "version": 3, "id": id, "cwd": base}
		if err := os.WriteFile(file, python(value, false), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	before, err := read()
	if err != nil || before[file] != "first" {
		t.Fatalf("original Pi header: %v %v", before, err)
	}
	w["image"] = doc{"pi_sessions": before}
	write("second")
	if _, err := read("first"); err == nil {
		t.Fatal("accepted a different session header at the approved path")
	}
	if err := os.Rename(file, file+".deleted"); err != nil {
		t.Fatal(err)
	}
	if _, err := read("other"); err == nil {
		t.Fatal("accepted a missing keeper")
	}
	if got, err := read("first"); err != nil || !sameJSON(got, before) {
		t.Fatalf("could not recheck an approved soft deletion: %v %v", got, err)
	}
}

func TestT3JointProtectedHeader(t *testing.T) {
	tx, tables := t3TestRows(t, `INSERT INTO workflow_steps VALUES ('other','{"id":"frozen-pi-header"}')`)
	_, err := t3Changes(t.Context(), tx, tables, []string{"first"}, t3Joint, "frozen-pi-header")
	if err == nil || err.Error() != "t3code_workflow_or_feedback_reference" {
		t.Fatalf("retained workflow lost its protection: %v", err)
	}
}

func TestT3JointStoreSpelling(t *testing.T) {
	base := t.TempDir()
	profile, native := filepath.Join(base, "Profile"), filepath.Join(base, "Native")
	for _, dir := range []string{t3Data(profile), native} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	owner := filepath.Join(t3Data(profile), "environment-id")
	binary, runtime := filepath.Join(base, "Codex.exe"), filepath.Join(base, "Frontend.exe")
	for _, file := range []string{owner, binary, runtime} {
		if err := os.WriteFile(file, []byte("owner"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	row := doc{"thread_id": "a", "engine": "codex", "root": native, "codex_binary": filepath.Join(base, "codex.exe")}
	manifest := doc{"schema_version": t3Joint, "profile_root": filepath.Join(base, "PROFILE"), "environment_id": "owner",
		"runtime_binaries": []string{filepath.Join(base, "frontend.exe")}, "desktop_profiles": []doc{}, "native_stores": []doc{row}}
	path := filepath.Join(base, "Binding.json")
	bind := func() (doc, error) {
		if err := os.WriteFile(path, python(manifest, true), 0600); err != nil {
			t.Fatal(err)
		}
		m, err := loadExplicit("t3code", options{"t3code_bindings": {filepath.Join(base, "binding.json")}})
		if err != nil {
			t.Fatal(err)
		}
		w, err := t3JointScope(m, binary)
		if err == nil {
			err = m.check()
		}
		return w, err
	}
	w, err := bind()
	physical, e := legacy.PhysicalPath(profile)
	if err != nil || e != nil || w["profile"] != physical {
		t.Fatalf("expected journal store %q, got %v: %v %v", physical, w, err, e)
	}
	delete(row, "codex_binary")
	if _, err := bind(); err == nil {
		t.Fatal("accepted a missing per-thread binary")
	}
	row["codex_binary"] = runtime
	if _, err := bind(); err == nil {
		t.Fatal("accepted the frontend image as the Codex binary")
	}
}

func TestT3JointNativeImageReacquisition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agy.exe")
	data := []byte("isolated runtime")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	want, _, err := offlineStat(path, false, false, 1024)
	if err != nil {
		t.Fatal(err)
	}
	file, err := t3HoldInput(path, 0, want)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := os.Open(path); err == nil {
		other.Close()
		file.Close()
		t.Fatal("reacquired runtime allows another reader")
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if other, err := t3HoldInput(path, 0, want); err == nil {
		other.Close()
		t.Fatal("accepted identical bytes from a different runtime file")
	}
}

func TestT3JointChildBoundToParent(t *testing.T) {
	root := t.TempDir()
	ids := []string{"picked"}
	w := doc{"binding": t3Joint, "profile": root, "manifest": filepath.Join(t.TempDir(), "binding.json"), "selected": ids}
	p := doc{"operation_id": "joint-t3code-sample", "proof": w, "plan_sha256": strings.Repeat("a", 64), "actions": []doc{t3Action(w)},
		"scope": doc{"client": "t3code", "record_ids": ids, "binding_schema": t3Joint}, "approved_directory_metadata": []string{root, t3Data(root)}}
	if _, err := t3Child(p); err == nil {
		t.Fatal("joint approval accepted by database-only writer")
	}
	child, err := t3ScopedChild(p, true)
	if err != nil || child["operation_id"] != "joint-t3code-sample-2" || child["parent_operation_id"] != p["operation_id"] {
		t.Fatalf("wrong joint child: %v %v", child, err)
	}
	p["plan_sha256"] = strings.Repeat("b", 64)
	if other, err := t3ScopedChild(p, true); err != nil || other["plan_sha256"] == child["plan_sha256"] {
		t.Fatalf("parent digest not bound: %v", err)
	}
}
