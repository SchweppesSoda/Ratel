package remote

import (
	"crypto/sha256"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestT3ReadOnlyProjectionAndFTS5(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "userdata")
	if e := os.Mkdir(user, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(user, "environment-id"), []byte("fixture-e"), 0600); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(user, "statev2.sqlite")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	statements := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA wal_autocheckpoint=0",
		"CREATE VIRTUAL TABLE orchestration_v2_message_search USING fts5(text,content='',contentless_delete=1,tokenize='trigram remove_diacritics 1')",
		"INSERT INTO orchestration_v2_message_search(rowid,text) VALUES (1,'café note')",
		"CREATE TABLE projection_threads(thread_id TEXT,project_id TEXT,archived_at TEXT,deleted_at TEXT,title TEXT)",
		"CREATE TABLE orchestration_v2_projection_threads(thread_id TEXT,project_id TEXT,archived_at TEXT,deleted_at TEXT,default_provider TEXT,provider_instance_id TEXT,payload_json TEXT)",
		"CREATE TABLE orchestration_v2_projection_subagents(thread_id TEXT,subagent_id TEXT,payload_json TEXT)",
		"CREATE TABLE orchestration_v2_projection_provider_threads(provider_thread_id TEXT,thread_id TEXT,provider TEXT,driver TEXT,provider_instance_id TEXT,payload_json TEXT)",
		"CREATE TABLE projection_thread_sessions(thread_id TEXT,provider_name TEXT,provider_thread_id TEXT,provider_session_id TEXT)",
		"INSERT INTO projection_threads VALUES('a','one',null,null,'PRIVATE TITLE')",
		`INSERT INTO orchestration_v2_projection_threads VALUES('b','two',null,null,'codex','codex','{"title":"PRIVATE NEW","linkOrigin":{},"delegatedFrom":{"environmentId":"parent-env","threadId":"parent-thread"}}')`,
		`INSERT INTO orchestration_v2_projection_subagents VALUES('b','child','{"remoteChild":{"environmentId":"other","threadId":"remote"}}')`,
		`INSERT INTO orchestration_v2_projection_provider_threads VALUES('p','b','codex','codex','codex','{"nativeThreadRef":{"driver":"codex","nativeId":"native-b","strength":"strong"}}')`,
		"INSERT INTO projection_thread_sessions VALUES('a','pi','aa','bb')",
	}
	for _, stmt := range statements {
		if _, e = db.Exec(stmt); e != nil {
			t.Fatal(e)
		}
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM orchestration_v2_message_search WHERE orchestration_v2_message_search MATCH 'cafe'").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	// A cold SQLite copy can consist solely of main + WAL. Opening that
	// original via mode=ro can still create and write the missing shm file.
	cold := t.TempDir()
	coldUser := filepath.Join(cold, "userdata")
	if e = os.Mkdir(coldUser, 0700); e != nil {
		t.Fatal(e)
	}
	coldFile := filepath.Join(coldUser, "statev2.sqlite")
	proof := map[string][32]byte{}
	for _, suffix := range []string{"", "-wal"} {
		data, e := os.ReadFile(path + suffix)
		if e != nil || len(data) == 0 {
			t.Fatal(e)
		}
		if e = os.WriteFile(coldFile+suffix, data, 0600); e != nil {
			t.Fatal(e)
		}
		proof[suffix] = sha256.Sum256(data)
	}
	if got, e := t3Records(cold); e != nil || len(got) != 2 {
		t.Fatal(e, got)
	}
	if _, e = os.Stat(coldFile + "-shm"); !os.IsNotExist(e) {
		t.Fatal("original SQLite family acquired a shm sidecar", e)
	}
	for suffix, want := range proof {
		data, e := os.ReadFile(coldFile + suffix)
		if e != nil || sha256.Sum256(data) != want {
			t.Fatal("cold SQLite member changed", suffix, e)
		}
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	body, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	before := sha256.Sum256(body)
	opts := map[string][]string{"local": {"true"}, "client": {"t3code"}, "root": {root}}
	report, c := run([]string{"remote", "records"}, opts, nil, io.Discard)
	results := sessionItems(report, "records")
	if c != 0 || len(results) != 2 {
		t.Fatal(c, report)
	}
	a, bRow := sessionMap(results[0]), sessionMap(results[1])
	if a["record_id"] != "a" || bRow["peer_link_origin_present"] != true || len(sessionItems(bRow, "remote_children")) != 1 {
		t.Fatal(results)
	}
	b, _ := canonical(report)
	if strings.Contains(string(b), "PRIVATE") || !strings.Contains(string(b), "native-b") {
		t.Fatal("metadata projection wrong")
	}
	body, e = os.ReadFile(path)
	if e != nil || sha256.Sum256(body) != before {
		t.Fatal("read modified the database", e)
	}
	_, e = os.Stat(path + "-journal")
	if !os.IsNotExist(e) {
		t.Fatal("unexpected rollback journal")
	}
	db, e = sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO orchestration_v2_projection_subagents VALUES('orphan','child','{"remoteChild":{"environmentId":"other","threadId":"x"}}')`); e != nil {
		t.Fatal(e)
	}
	db.Close()
	r, c := run([]string{"remote", "records"}, opts, nil, io.Discard)
	if c == 0 || r["goal_status"] != "blocked" {
		t.Fatal(c, r)
	}
}
