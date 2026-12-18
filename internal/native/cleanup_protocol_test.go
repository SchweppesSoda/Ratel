package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func isolatedOperationHome(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "RATEL_CHECKOUT", "LOCAL_AGENT_MANAGER_LOCK_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "TMP", "TEMP", "TMPDIR"} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, dir)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("RATEL_CHECKOUT"), "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return os.Getenv("CODEX_HOME")
}

func TestIndexedCleanupApprovalsAndNeighbors(t *testing.T) {
	root := isolatedOperationHome(t)
	c := newCatalog(root)
	for _, id := range []string{"first", "second"} {
		c.rows[id] = doc{"id": id, "rollout_path": filepath.Join(root, id+".jsonl"), "source": "cli"}
	}
	o := options{"thread_id": {"first"}}
	manual, err := approveManual(c, o)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := indexedPlan(c, o, []string{"first"}, "clean")
	if err != nil {
		t.Fatal(err)
	}
	purge, err := indexedPlan(c, o, []string{"first"}, "purge")
	if err != nil {
		t.Fatal(err)
	}
	if clean.fingerprint == manual.fingerprint || purge.fingerprint == clean.fingerprint || purge.fingerprint == manual.fingerprint {
		t.Fatal("approval was reused by a different verb")
	}
	if _, err := indexedPlan(c, o, []string{"first"}, agentIndexPurpose); err == nil {
		t.Fatal("the agent batch accepted an unbound runtime")
	}
	put(t, filepath.Join(root, "first.jsonl"), doc{"owner": "neighbor"})
	if _, err = indexedPlan(c, o, []string{"first"}, "clean"); err == nil {
		t.Fatal("a newly present rollout was treated as missing")
	}
	c.edge("first", "second")
	if _, err = indexedPlan(c, options{}, []string{"second"}, "clean"); err == nil {
		t.Fatal("accepted an indexed leaf bound to a parent")
	}
}

func TestEmptyPlanRechecksOriginalStoreAndNewFindings(t *testing.T) {
	root := isolatedOperationHome(t)
	dbPath := filepath.Join(root, "state_5.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,rollout_path TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	o := options{"platform": {"native"}, "codex_home": {root}}
	value, rc := Run([]string{"agent", "plan"}, o)
	if rc != 0 {
		t.Fatal(rc, value)
	}
	plan := value.(doc)
	id, hash, path := str(plan["operation_id"]), str(plan["plan_sha256"]), str(plan["plan_path"])
	if hash == "" || plan["authorization_required"] != false {
		t.Fatal(plan)
	}
	apply := options{"plan": {path}, "authorized_plan_sha256": {hash}}
	wrong, code, ok := Operation([]string{"agent", "apply"}, options{"plan": {path}, "authorized_plan_sha256": {"incorrect"}})
	if !ok || code != 3 || wrong.(doc)["operation_id"] != "unaccepted" || wrong.(doc)["plan_sha256"] != hash || wrong.(doc)["mutation_started"] != false {
		t.Fatal(code, wrong)
	}
	denied, code, ok := Operation([]string{"agent", "apply"}, apply)
	if !ok || code != 3 || denied.(doc)["mutation_started"] != false {
		t.Fatal(code, denied)
	}
	check := func(want int) {
		t.Helper()
		v, code, accepted := Operation([]string{"agent", "verify"}, options{"operation_id": {id}, "operation_home": {root}})
		if !accepted || code != want || v.(doc)["modified"] != false || v.(doc)["mutation_started"] != false {
			t.Fatal(code, v)
		}
	}
	check(0)
	if err = os.Rename(dbPath, dbPath+".saved"); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err = os.Rename(dbPath+".saved", dbPath); err != nil {
		t.Fatal(err)
	}
	check(0)
	put(t, filepath.Join(root, "sessions", "orphan.jsonl"), doc{"type": "session_meta", "payload": doc{"id": "orphan", "cwd": root, "source": "cli"}})
	check(3)
	original, err := legacy.ReadPlan(path)
	if err != nil || original["plan_sha256"] != hash {
		t.Fatal("original approval changed", err)
	}
}

func TestEmptyAgentPlanWithAnExplicitExecutable(t *testing.T) {
	root := isolatedOperationHome(t)
	exe := filepath.Join(t.TempDir(), "codex.exe")
	if err := os.WriteFile(exe, []byte("a zero-action plan never executes this fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := options{"platform": {"native"}, "codex_home": {root}, "codex_bin": {filepath.ToSlash(exe)}}
	v, rc := Run([]string{"agent", "plan"}, opts)
	if rc != 0 || v.(doc)["authorization_required"] != false {
		t.Fatalf("zero actions with an explicit runtime: %v", v)
	}
	p, e := legacy.ReadPlan(str(v.(doc)["plan_path"]))
	if e != nil || p["scan_options"].(doc)["codex_bin"] != filepath.ToSlash(exe) || len(p["authorization"].(doc)["root_actions"].([]any)) != 0 {
		t.Fatalf("lost read-only runtime hint: %v %v", p, e)
	}
}
