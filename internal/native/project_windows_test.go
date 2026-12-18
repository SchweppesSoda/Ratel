package native

import (
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifiedGuardianPrefix(t *testing.T) {
	home, _, root := jointNativeSample(t)
	c := preparedSnapshot(home)
	c.edge(root, desktopA)
	base, err := digestLeaves(c, true)
	if err != nil {
		t.Fatal(err)
	}
	n := nativeParent{record: root, members: []string{root, desktopA}, owner: doc{"thread_delete_requests": []any{desktopA, root}}, scope: doc{"keeper_digest": hash(map[string]string{})}, proof: writeProof{selectedBefore: base, selectedActions: map[string]string{root: "act"}}}
	j := legacy.BatchJournal{Events: []doc{{"event": "mutation_started", "action_id": "act"}, {"event": "mutation_observed", "modified": true, "action_id": "act"}, {"event": "mutation_observed", "modified": true, "action_id": "act"}}}
	r, e := n.verifyGuardianPrefix(j, preparedSnapshot(home))
	if e != nil || r.Goal != "completed_with_residuals" || !r.Modified {
		t.Fatal(r, e)
	}
	c = preparedSnapshot(home)
	c.rows[root]["source"] = "other"
	if _, e = n.verifyGuardianPrefix(j, c); e == nil {
		t.Fatal("accepted changed survivor")
	}
	j.Events = j.Events[:2]
	if _, e = n.verifyGuardianPrefix(j, preparedSnapshot(home)); e == nil {
		t.Fatal("accepted unconfirmed leaf")
	}
}

func TestLocalEnvironment(t *testing.T) {
	home, _, keeper := jointNativeSample(t)
	id := "ccca3201-7777-4444-9999-000000000000"
	root := filepath.Join(t.TempDir(), "removed")
	db := probeDB(t, filepath.Join(home, "state_5.sqlite"), "ALTER TABLE threads ADD COLUMN project_id TEXT;CREATE TABLE projects(id TEXT); CREATE TABLE project_roots(project_id TEXT,path TEXT)")
	db.Close()
	state := doc{"local-projects": doc{id: doc{"id": id, "name": "old", "rootPaths": []string{root}}}, "project-order": []string{id, keeper}, "electron-owner-atoms:owner": doc{"sidebar-project-expanded-v1-codex:" + id: true, "unified-sidebar-project-order-v1": []string{"codex:project:" + id, "codex:project:" + keeper}}}
	for _, base := range desktopStates {
		put(t, filepath.Join(home, base), state)
	}
	cfg := filepath.Join(home, desktopSettings[0])
	db = probeDB(t, cfg, desktopSettingsDDL+";PRAGMA user_version=1;")
	execProbeSQL(t, db, "INSERT INTO settings VALUES('atom',?,'true')", "sidebar-project-expanded-v1-codex:"+id)
	orphanKey := "electron-owner-value:thread-writable-roots:" + sha(nil)
	execProbeSQL(t, db, "INSERT INTO settings VALUES('global',?,?)", orphanKey, canonical(doc{desktopA: []string{root, "other"}}))
	db.Close()
	o := options{"client": {"native"}, "delete_action": {"plan"}, "codex_home": {home}, "record_id": {id}}
	plan := func() doc {
		v, rc, ok := projectOperation("delete", "plan", o)
		if !ok || rc != 0 {
			t.Fatal(v)
		}
		return v.(doc)
	}
	if len(localEnvironments(home)) != 1 {
		t.Fatal("registration inventory")
	}
	d := plan()
	op := str(d["operation_id"])
	q := options{"operation_id": {op}}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if v, rc, _ := projectOperation("operation", "status", q); rc == 0 {
		t.Fatal("returned project admitted", v)
	}
	os.Remove(root)
	if _, rc, _ := projectOperation("delete", "apply", q); rc == 0 {
		t.Fatal("missing approval")
	}
	apply := options{"operation_id": {op}, "clients_closed": {"true"}, "authorized_plan_sha256": {str(d["plan_sha256"])}}
	result, rc, _ := projectOperation("delete", "apply", apply)
	if rc != 0 {
		t.Fatal(result)
	}
	if len(localEnvironments(home)) != 0 {
		t.Fatal("environment still present")
	}
	for _, verb := range []string{"status", "verify"} {
		v, rc, _ := projectOperation("operation", verb, q)
		if rc != 0 || v.(doc)["goal_satisfied"] != true {
			t.Fatal(v)
		}
	}
	db = probeDB(t, cfg, "")
	var kept string
	if err := db.QueryRow("SELECT value FROM settings WHERE key=?", orphanKey).Scan(&kept); err != nil || kept != canonical(doc{desktopA: []string{"other"}}) {
		t.Fatal(err, kept)
	}
	db.Close()
	j, e := legacy.LookupBatch(home, op+"-1")
	if e != nil || !j.PreviouslyCompleted() {
		t.Fatal("missing journal", e)
	}
	put(t, filepath.Join(home, desktopStates[0]), doc{})
	if v, rc, _ := projectOperation("operation", "verify", q); rc == 0 || v.(doc)["modified"] != true {
		t.Fatal("lost prior mutation", v)
	}
}
func TestProjectSelectorsAndLinks(t *testing.T) {
	root := t.TempDir()
	if projectPath(root+"-other", root) || !projectPath(filepath.Join(root, "child"), root) {
		t.Fatal("path boundary")
	}
	f := filepath.Join(root, "file")
	put(t, f, doc{"unrelated": true})
	alias := filepath.Join(root, "alias")
	if os.Link(f, alias) != nil {
		t.Fatal("hardlink fixture")
	}
	if _, _, e := identity(alias); e == nil {
		t.Fatal("hard-linked settings")
	}
	p := localProject{ID: "ccca3201-7777-4444-9999-000000000000", Root: root}
	if p.edit(doc{"unclassified": p.ID}, false) == nil {
		t.Fatal("unqualified binding")
	}
}
