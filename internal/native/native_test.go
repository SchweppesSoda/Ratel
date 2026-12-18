package native

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/herdr"
)

func put(t *testing.T, p string, v any) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestPrivateWALAndAliasAdmission(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMP", t.TempDir())
	t.Setenv("TEMP", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	roll := filepath.Join(root, "sessions", "record.jsonl")
	put(t, roll, doc{"type": "session_meta", "payload": doc{"id": "synthetic", "cwd": root, "source": "cli"}})
	db, e := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	for _, query := range []string{"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0", "CREATE TABLE threads(id TEXT, rollout_path TEXT, source TEXT)", "CREATE TABLE thread_spawn_edges(parent_thread_id TEXT, child_thread_id TEXT)"} {
		if _, e = db.Exec(query); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("INSERT INTO threads VALUES(?,?,?)", "synthetic", roll, "cli"); e != nil {
		t.Fatal(e)
	}
	family, e := dbFiles(filepath.Join(root, "state_5.sqlite"), "")
	if e != nil || family["-wal"].Size == 0 {
		t.Fatal(e, family)
	}
	o := options{"platform": {"native"}, "codex_home": {root}}
	d, rc := Run([]string{"records"}, o)
	if rc != 0 || d.(doc)["count"] != 1 {
		t.Fatal(rc, d)
	}
	after, e := dbFiles(filepath.Join(root, "state_5.sqlite"), "")
	if e != nil || !same(after, family) {
		t.Fatal("source WAL family changed", e)
	}
	d, rc = Run([]string{"scan"}, o)
	if rc != 0 || d.(doc)["count"] != 0 {
		t.Fatal(rc, d)
	}
}
func TestUnselectedRolloutHardlink(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "sessions", "linked.jsonl")
	keeper := filepath.Join(t.TempDir(), "outside.jsonl")
	put(t, keeper, doc{"type": "session_meta", "payload": doc{"id": "NG_PRIVATE_LINKED_RECORD"}})
	if e := os.Mkdir(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(keeper, p); e != nil {
		t.Skipf("hardlink unavailable: %v", e)
	}
	d, rc := Run([]string{"records"}, options{"platform": {"native"}, "codex_home": {root}})
	if rc == 0 || d.(doc)["count"] != 0 {
		t.Fatal(rc, d)
	}
}
func TestHerdrHistorySameSessionProof(t *testing.T) {
	root := t.TempDir()
	snapshot := doc{"version": 3, "active": 0, "selected": 0, "workspaces": []doc{{"identity_cwd": "/synthetic/project", "tabs": []doc{{"layout": doc{"Pane": 0}, "panes": doc{"0": doc{"cwd": "/synthetic/project"}}, "zoomed": false}}}}}
	raw, _ := json.Marshal(snapshot)
	fp, e := herdr.Fingerprint(raw)
	if e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(root, "session.json"), snapshot)
	history := doc{"version": 3, "layout_fingerprint": fp, "workspaces": []doc{{"tabs": []doc{{"panes": doc{"0": doc{"ansi": "PRIVATE_TERMINAL_FIXTURE", "lines": 1}}}}}}}
	hpath := filepath.Join(root, "session-history.json")
	put(t, hpath, history)
	if l, h, e := AuditHerdrHistory(root); e != nil || l != 1 || h != 1 {
		t.Fatal(l, h, e)
	}
	manifest := filepath.Join(t.TempDir(), "bindings.json")
	put(t, manifest, doc{"schema_version": "larj.herdr-bindings.v1", "profile_root": root, "runtime_binaries": []string{filepath.Join(root, "fixture.exe")}, "native_stores": []doc{{"session": "default", "engine": "codex", "root": t.TempDir()}}})
	o := options{"client": {"herdr"}, "herdr_bindings": {manifest}, "delete_action": {"plan"}}
	if d, rc := Run([]string{"delete", "plan"}, o); rc != 1 || d.(doc)["error"] != "herdr_native_writer_unavailable" {
		t.Fatal(rc, d)
	}
	put(t, filepath.Join(root, "sessions", "other", "session-history.json"), history)
	if d, rc := Run([]string{"delete", "plan"}, o); rc != 1 || d.(doc)["error"] != "herdr_history_provenance_unverified" {
		t.Fatal(rc, d)
	}
}

func TestSQLiteFamilySidecarProof(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "db")
	put(t, db, doc{})
	for _, suffix := range []string{"-wal", "-shm"} {
		path := db + suffix
		if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
			t.Fatal(err)
		}
		before, err := dbFiles(db, "")
		if err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
		after, err := dbFiles(db, "")
		if err != nil || same(before, after) {
			t.Errorf("missed in-place %s drift: %v", suffix, err)
		}
	}
	put(t, db+"-journal", doc{})
	if _, err := dbFiles(db, ""); err == nil {
		t.Error("nonempty rollback journal accepted")
	}
	if err := os.Remove(db + "-journal"); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(db+"-wal", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := dbFiles(db, ""); err == nil {
		t.Error("aliased WAL accepted")
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if _, err := dbFiles(db, ""); err == nil {
		t.Error("orphan sidecars accepted")
	}
}
