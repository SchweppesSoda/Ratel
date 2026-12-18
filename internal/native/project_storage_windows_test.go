package native

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func expandSchema(t *testing.T, name, path string) {
	t.Helper()
	file, err := os.Open(name)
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
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// Migration 55 re-baselines current projects into the shared application log.
func projectHistory(t *testing.T, dir, title string) string {
	t.Helper()
	path := filepath.Join(dir, "statev2.sqlite")
	expandSchema(t, "../t3schema/testdata/projects.db.gz", path)
	db := probeDB(t, path, "")
	const stamp = "2026-11-28T00:00:00.000Z"
	for i := range 7 {
		key := "project-" + string(rune('a'+i))
		execProbeSQL(t, db, `INSERT INTO projection_projects(project_id,title,workspace_root,scripts_json,created_at,updated_at) VALUES(?,?,?,'[]',?,?)`, key, title, dir, stamp, stamp)
		payload := doc{"projectId": key, "title": title, "workspaceRoot": dir, "defaultModelSelection": nil, "scripts": []any{}, "createdAt": stamp, "updatedAt": stamp}
		execProbeSQL(t, db, `INSERT INTO orchestration_events(event_id,aggregate_kind,stream_id,stream_version,event_type,occurred_at,actor_kind,payload_json,metadata_json,application_event_version)
 VALUES(?,'project',?,0,'project.created',?,'server',?,'{"applicationEventVersion":2,"migration":39}',2)`, "migration:39:project:"+key+":baseline", key, stamp, canonical(payload))
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProjectOnlyStore(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	files := independentProfiles(t)
	path := projectHistory(t, filepath.Dir(files[1]), id)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	plan, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	z := plan.proof
	release, _, err := guardJointTransaction(z, nil)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer release()
		for _, suffix := range []string{"", "-wal", "-shm", "-journal", ".bak.1"} {
			if os.WriteFile(path+suffix, []byte("writer"), 0600) == nil {
				t.Fatal("unleased", suffix)
			}
		}
		if err := z.validateSource(nil); err != nil {
			t.Fatal(err)
		}
	}()
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(after, before) {
		t.Fatal("history changed", e)
	}
	reject := func() {
		t.Helper()
		if _, _, e := desktopProtection(nil, os.Getenv("USERPROFILE"), os.Getenv("CODEX_HOME"), nil); e == nil || z.validateSource(nil) == nil {
			t.Fatal("recovery data admitted")
		}
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal", ".bak.1"} {
		if err := os.WriteFile(path+suffix, nil, 0600); err != nil {
			t.Fatal(err)
		}
		reject()
		if err := os.Remove(path + suffix); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, stmt string }{
		{"thread", `UPDATE orchestration_events SET aggregate_kind='thread' WHERE sequence=1`},
		{"renamed", `UPDATE orchestration_events SET event_type='thread.created'`},
		{"resume", `INSERT INTO provider_session_runtime(thread_id,provider_name,adapter_key,status,last_seen_at,resume_cursor_json) VALUES('t','codex','p','stopped','now','{"threadId":"target"}')`},
		{"projection", `INSERT INTO orchestration_v2_projection_provider_threads(provider_thread_id,provider,status,updated_at,payload_json) VALUES('p','codex','done','now','{"nativeThreadRef":{"nativeId":"target"}}')`},
		{"import", `INSERT INTO orchestration_v2_legacy_imports(thread_id,source_updated_at,shell_imported_at) VALUES('t','now','now')`},
		{"receipt", `INSERT INTO orchestration_command_receipts VALUES('id','thread','t','now',1,'accepted',NULL,'thread.visit')`},
		{"workflow", `INSERT INTO orchestration_v2_thread_launch_workflows(command_id,thread_id,project_id,status,title,created_at,updated_at) VALUES('c','t','project-a','pending','demo','now','now')`},
		{"unknown", `CREATE TABLE sqliteRecovery(thread_id TEXT)`},
		{"divergent", `UPDATE effect_sql_migrations SET name='Unknown' WHERE migration_id=55`},
		{"script", `UPDATE projection_projects SET scripts_json='[{}]'`},
		{"extra", `UPDATE orchestration_events SET payload_json=json_set(payload_json,'$.resumeCursor',1)`},
		{"duplicate", `UPDATE orchestration_events SET payload_json='{"title":1,'||substr(payload_json,2)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := probeDB(t, path, tc.stmt)
			reject() // committed WAL
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			reject() // checkpointed
			if err := os.WriteFile(path, before, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := z.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + ".moved"); err != nil {
		t.Fatal(err)
	}
	if z.validateSource(nil) == nil {
		t.Fatal("identical replacement inherited approval")
	}
	if got, e := os.ReadFile(path); e != nil || !bytes.Equal(got, before) || len(preparedSnapshot(root).ids()) != 1 {
		t.Fatal("changed database", e)
	}
}
