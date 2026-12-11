package frontrecords

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestOfficeTranscriptRejectsForeignRows(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file.jsonl")
	line := string(python(doc{"sessionId": "s", "cwd": "project"}, false)) + "\n"
	for _, v := range []struct {
		raw   string
		valid bool
	}{
		{line, true}, {"", false}, {line + `{"sessionId":"other","cwd":"project"}`, false}, {line + `{"sessionId":"s","cwd":"new"}`, false}, {line + "truncated", false},
	} {
		if e := os.WriteFile(f, []byte(v.raw), 0600); e != nil {
			t.Fatal(e)
		}
		if e := officeTranscript(f, "s", "project"); (e == nil) != v.valid {
			t.Fatal("unexpected transcript decision", e)
		}
	}
}

func TestOfficeDeskRollbackAndRevision(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE app_agent_metadata(app_id);
        CREATE TABLE agent_sessions(id TEXT,revision INTEGER,kind TEXT,state_json TEXT);
        CREATE TABLE agent_session_native_bindings(session_id TEXT,chat_id TEXT,sub_chat_id TEXT,installation_id TEXT,creation_status TEXT);
        INSERT INTO agent_sessions VALUES('deskA',5,'desk','{}'),('deskB',5,'desk','{}');
        INSERT INTO agent_session_native_bindings VALUES('deskA','A','a','i','accepted'),('deskB','B','b','i','accepted')`)
	if err != nil {
		t.Fatal(err)
	}
	selected := doc{"desk_session_id": "deskA", "chat_id": "A", "sub_chat_id": "a", "revision": 5}
	w := doc{"sessions": []any{selected}}
	for _, trial := range []struct {
		revision      int
		valid, commit bool
	}{{4, false, false}, {5, true, false}, {5, true, true}, {5, false, false}} {
		selected["revision"] = trial.revision
		tx, e := db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		e = officeChange(context.Background(), tx, "app", w)
		if (e == nil) != trial.valid {
			t.Fatalf("revision %d: %v", trial.revision, e)
		}
		if trial.commit {
			e = tx.Commit()
		} else {
			e = tx.Rollback()
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	var a, b string
	err = db.QueryRow("SELECT min(CASE chat_id WHEN 'A' THEN creation_status END), min(CASE chat_id WHEN 'B' THEN creation_status END) FROM agent_session_native_bindings").Scan(&a, &b)
	if err != nil || a != "deleted" || b != "accepted" {
		t.Fatal(a, b, err)
	}
}

func TestOfficeApprovalRetainsOriginalAppBoundary(t *testing.T) {
	w := doc{"sessions": []any{doc{"transcript": "A"}}, "selected": []string{"A"}, "profile": "p", "sdk": "s", "app_root": "desk", "objects": doc{}}
	p := doc{"schema_version": officeSchemaOffline, "operation_id": "op", "plan_sha256": "parent", "proof": w, "scope": doc{"client": "qwenwork", "record_ids": []string{"A"}},
		"actions": officeActions(w), "child_batches": officeBatches("op", w), "approved_directory_metadata": officeDirs(w)}
	children, err := officeChildren(p)
	if err != nil || len(children) != 3 {
		t.Fatal(err)
	}
	p["plan_sha256"] = "other"
	next, err := officeChildren(p)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range children {
		if v["plan_sha256"] == next[i]["plan_sha256"] {
			t.Fatal("parent hash was not bound")
		}
	}
	p["child_batches"] = officeBatches("op", w)[:2]
	if _, err = officeChildren(p); err == nil {
		t.Fatal("two batches authorized a third")
	}
}
