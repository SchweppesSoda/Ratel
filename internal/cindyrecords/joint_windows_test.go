package cindyrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const threadA = "11111111-1111-4111-8111-111111111111"
const threadB = "22222222-2222-4222-8222-222222222222"

func TestCindyEmbeddedWriterConflictsWithLease(t *testing.T) {
	o, db := cindyFixture(t)
	profile := filepath.Dir(db)
	embedded := filepath.Join(profile, "codex-home")
	if err := os.Mkdir(embedded, 0700); err != nil {
		t.Fatal(err)
	}
	o["cindy_codex_home"] = []string{embedded}
	if jointCapability()["native_delete"] != true {
		t.Fatal("embedded writer unavailable")
	}
	if _, err := jointNamespace(o); err != nil {
		t.Fatal(err)
	}
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if err = tx.FreezeNames(profile); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(profile, "cindy-new.db"), filepath.Join(embedded, "state_5.sqlite-wal")} {
		if err = os.WriteFile(path, []byte("fixture"), 0600); err == nil {
			t.Fatal("unexpectedly writable under the membership lease", path)
		}
	}
}

func TestCindyJointReferenceScope(t *testing.T) {
	a := binding{id: "A", host: "local", engine: "codex", handle: threadA, home: filepath.Join(t.TempDir(), "native")}
	b := binding{id: "B", host: "local", engine: "codex", handle: threadB, home: a.home}
	if selected, ids, e := cindySelection([]binding{a, b}, nil, []string{threadA, "cindy:A"}); e != nil || selected.id != "A" || !slices.Equal(ids, []string{threadA}) {
		t.Fatal(e)
	}
	for _, extra := range []binding{
		{id: "other", engine: "codex", host: "local", handle: threadA},
		{id: "other", engine: "codex", boundary: "switch", handle: threadA},
		{id: "A", engine: "claude", boundary: "switch", handle: "another-history"},
		{id: "other", engine: "codex", host: "unknown", foreign: threadA},
	} {
		if _, _, e := cindySelection([]binding{a, b, extra}, nil, []string{"A", threadA}); e == nil {
			t.Fatal("unapproved reference", extra)
		}
	}
	if _, _, e := cindySelection([]binding{a, b}, map[string]string{threadA: t.TempDir()}, []string{"A", threadA}); e == nil {
		t.Fatal("same ID in another account")
	}
	for _, ids := range [][]string{{"A"}, {threadA}, {"A", threadB}, {"A", threadA, threadB}, {"A", threadA[:8]}} {
		if _, _, e := cindySelection([]binding{a, b}, nil, ids); e == nil {
			t.Fatal("ambiguous selector", ids)
		}
	}
	if _, members, e := cindySelection([]binding{a}, nil, []string{"A", threadB, threadA}); e != nil || !slices.Equal(members, []string{threadA, threadB}) {
		t.Fatal("complete tree", e)
	}
	accounts := map[string]string{"": t.TempDir(), threadA: a.home}
	if _, _, e := cindySelection([]binding{a}, accounts, []string{"A", threadA, threadB}); e != nil {
		t.Fatal("unbound child in the selected account", e)
	}
	accounts[threadB] = accounts[""]
	if _, _, e := cindySelection([]binding{a}, accounts, []string{"A", threadA, threadB}); e == nil {
		t.Fatal("child explicitly bound to another account")
	}
}

func cindyTestParent(t *testing.T, parentID string, o options, f doc) doc {
	t.Helper()
	root := str(f["profile"])
	storeID := "storage-" + sum([]byte(root))[:16]
	actions := f["actions"].([]doc)
	var actionIDs []any
	for _, a := range actions {
		actionIDs = append(actionIDs, a["action_id"])
	}
	batch := doc{"child_operation_id": parentID + "-2", "storage_id": storeID,
		"mutation_family": actions[0]["kind"], "depends_on": []string{parentID + "-1"},
		"action_ids": actionIDs}
	parent := doc{"operation_id": parentID, "schema_version": "larj.operation-plan.v1", "frontend": f,
		"selection": o, "actions": actions, "storages": []doc{{"path": root, "storage_id": storeID}},
		"child_batches": []doc{{"child_operation_id": parentID + "-1"}, batch}}
	digest, err := legacy.PlanHash(parent)
	parent["plan_sha256"] = digest
	if err != nil {
		t.Fatal(err)
	}
	raw, err := legacy.CanonicalJSON(parent)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := hostfs.DecodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	return decoded.(doc)
}

func cindyFixture(t *testing.T) (options, string) {
	t.Helper()
	base, err := legacy.PhysicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TEMP", "TMP", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "RATEL_CHECKOUT", "Cindy", "native"} {
		path := filepath.Join(base, name)
		if e := os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		if name != "Cindy" && name != "native" {
			t.Setenv(name, path)
		}
	}
	if e := os.WriteFile(filepath.Join(os.Getenv("RATEL_CHECKOUT"), "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"), 0600); e != nil {
		t.Fatal(e)
	}
	root := filepath.Join(base, "Cindy")
	path := filepath.Join(root, "cindy.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,sdk_session_id TEXT,status TEXT,agent_kind TEXT,working_dir TEXT,updated_at INTEGER,title TEXT);
        CREATE TABLE messages(id TEXT PRIMARY KEY,session_id TEXT,role TEXT,content TEXT,created_at INTEGER,rewind_at INTEGER);
        INSERT INTO sessions VALUES('A',?,'active','codex','same',1,'same'),('B',?,'active','codex','same',1,'same');
        INSERT INTO messages VALUES('ma','A','user','sample',1,NULL),('mb','B','user','sample',1,NULL)`, threadA, threadB)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	return options{"client": {"cindy"}, "engine": {"codex"}, "cindy_root": {root}, "cindy_db": {path}, "cindy_codex_home": {filepath.Join(base, "native")}, "record_id": {"A", threadA}}, path
}

func TestCindyJointPreflightDrift(t *testing.T) {
	for _, kind := range []string{"sibling", "same-bytes", "recovery", "new-reference", "keeper", "sidecar"} {
		t.Run(kind, func(t *testing.T) {
			o, path := cindyFixture(t)
			before, img, e := cindyBefore(o, false)
			if e != nil {
				t.Fatal(e)
			}
			original, e := os.ReadFile(path)
			if e != nil || !slices.Equal(original, img.old) || slices.Equal(img.new, img.old) {
				t.Fatal("private preview changed source", e)
			}
			switch kind {
			case "sibling":
				e = os.WriteFile(filepath.Join(filepath.Dir(path), "cindy-user.db"), original, 0600)
			case "same-bytes":
				if e = os.Rename(path, filepath.Join(filepath.Dir(filepath.Dir(path)), "original.db")); e == nil {
					e = os.WriteFile(path, original, 0600)
				}
			case "recovery":
				e = os.WriteFile(path+".bak.1", original, 0600)
			case "sidecar":
				e = os.WriteFile(path+"-wal", []byte("unapproved WAL"), 0600)
			default:
				var db *sql.DB
				db, e = sql.Open("sqlite", path)
				if e != nil {
					t.Fatal(e)
				}
				if kind == "new-reference" {
					_, e = db.Exec("UPDATE sessions SET sdk_session_id=? WHERE id='B'", threadA)
				} else {
					_, e = db.Exec("UPDATE messages SET content='changed' WHERE id='mb'")
				}
				db.Close()
			}
			if e != nil {
				t.Fatal(e)
			}
			current, _, e := cindyBefore(o, false)
			if e == nil && sameCindy(before, current) {
				t.Fatal("drift accepted")
			}
		})
	}
}
