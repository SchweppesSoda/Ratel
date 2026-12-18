package t3binding

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNestedT3DeletionKeepsUnselectedThreads(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "userdata")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "statev2.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, ddl := range []string{
		"CREATE TABLE orchestration_v2_projection_threads(thread_id TEXT PRIMARY KEY,deleted_at TEXT,payload_json TEXT)",
		"CREATE TABLE orchestration_v2_projection_context_transfers(source_thread_id TEXT,target_thread_id TEXT,type TEXT)",
		"CREATE TABLE orchestration_v2_events(thread_id TEXT,event_type TEXT,command_id TEXT)",
	} {
		if _, err = db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []struct {
		id, parent string
		sideChat   bool
	}{
		{"selected", "", false}, {"child", "selected", false}, {"subchild", "child", false},
		{"fork", "another-parent", true}, {"fork-child", "fork", false}, {"unrelated", "other", false},
	} {
		lineage := object{"rootThreadId": "original-root"}
		if item.parent != "" {
			lineage["parentThreadId"] = item.parent
			lineage["relationshipToParent"] = "subagent"
		}
		if item.sideChat {
			lineage["sideChat"] = true
		}
		payload, err := json.Marshal(object{"lineage": lineage})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO orchestration_v2_projection_threads VALUES(?,NULL,?)", item.id, string(payload)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("INSERT INTO orchestration_v2_projection_context_transfers VALUES('selected','fork','fork'); INSERT INTO orchestration_v2_events VALUES('child','thread.deleted','original:cascade:child'),('unrelated','thread.deleted','other:cascade:unrelated')"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "requested.json")
	o := map[string][]string{"t3code_only": {"true"}, "client": {"t3code"}, "t3code_root": {root}, "record_id": {"selected"}, "delete_action": {"plan"}, "out": {out}}
	doc, rc, handled := DeleteOperation([]string{"delete"}, o)
	if !handled || rc != 3 {
		t.Fatal(rc, doc)
	}
	result := doc.(object)
	if result["blockers"].([]object)[0]["blocker_code"] != "t3code_cascade_outside_selection" || result["modified"] != false || result["mutation_started"] != false {
		t.Fatal(result)
	}
	rows, err := cascadeSnapshot(root, []string{"selected"}, "original")
	if err != nil || len(rows) != 1 {
		t.Fatal(err, rows)
	}
	if !reflect.DeepEqual(rows[0]["current_cascade_thread_ids"], []string{"child", "fork", "fork-child", "subchild"}) || !reflect.DeepEqual(rows[0]["other_thread_deleted_event_ids"], []string{"child"}) {
		t.Fatal(rows)
	}
	now, err := os.ReadFile(path)
	if err != nil || string(now) != string(original) {
		t.Fatal("projection changed", err)
	}
	if _, err = os.Lstat(out); !os.IsNotExist(err) {
		t.Fatal("unexecutable approval exported", err)
	}
}
