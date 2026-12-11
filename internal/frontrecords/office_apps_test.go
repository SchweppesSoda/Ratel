package frontrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestOfficePreviewObservesSeparateAppCommit(t *testing.T) {
	root := t.TempDir()
	sdk := filepath.Join(root, "sdk")
	folder := "sample.app"
	app := filepath.Join(sdk, "app-data", folder, "host", "agent.db")
	if err := os.MkdirAll(filepath.Dir(app), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", app)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE app_agent_metadata(app_id);
		INSERT INTO app_agent_metadata VALUES('sample.app');
		CREATE TABLE agent_sessions(id,kind,revision);
		INSERT INTO agent_sessions VALUES('selected-session','desk',3),('peer-session','desk',1);
		CREATE TABLE agent_session_native_bindings(session_id,installation_id,chat_id,sub_chat_id,creation_status);
		INSERT INTO agent_session_native_bindings VALUES('selected-session','test-install','chat','child','accepted'),('peer-session','test-install','other','peer','accepted')`)
	if err != nil {
		t.Fatal(err)
	}
	observe := func() []doc {
		t.Helper()
		selected := doc{"sub_chats": []doc{{"id": "child"}}, "app_bindings": []doc{}}
		if err := observeOfficeApp(sdk, app, folder, map[string][]doc{"chat": {selected}}); err != nil {
			t.Fatal(err)
		}
		rows := selected["app_bindings"].([]doc)
		if len(rows) != 1 || rows[0]["sub_chat_id"] != "child" || rows[0]["binding_sha256"] == "" {
			t.Fatal(rows)
		}
		return rows
	}
	before := observe()[0]
	if before["creation_status"] != "accepted" || before["revision"] != int64(3) {
		t.Fatal(before)
	}
	if _, err = db.Exec("UPDATE agent_session_native_bindings SET creation_status='deleted' WHERE chat_id='chat'"); err != nil {
		t.Fatal(err)
	}
	after := observe()[0]
	if after["creation_status"] != "deleted" || before["binding_sha256"] != after["binding_sha256"] {
		t.Fatal(before, after)
	}
	if err = observeOfficeApp(sdk, app, "wrong.app", map[string][]doc{}); err == nil {
		t.Fatal("a different stored App identity was accepted")
	}
}
