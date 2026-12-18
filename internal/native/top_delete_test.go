package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestNativeParentRequiresExactFamily(t *testing.T) {
	root := isolatedOperationHome(t)
	dir := t.TempDir()
	binary := filepath.Join(dir, "fixture-provider")
	if err := os.WriteFile(binary, []byte("fixture only"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxIdleConns(0)
	if _, err := db.Exec(`CREATE TABLE threads(id TEXT PRIMARY KEY,rollout_path TEXT,source TEXT,archived INTEGER,cwd TEXT);
		CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT,status TEXT,PRIMARY KEY(parent_thread_id,child_thread_id))`); err != nil {
		t.Fatal(err)
	}
	const parent = "74cc5d50-93b2-4c7e-8f4a-0cf170812655"
	const child = "204778ce-6c6a-42cb-a6f1-4bab32cae1dd"
	const other = "77290ec9-5e82-468d-9c96-91674a7c3208"
	add := func(id, ancestor string) {
		t.Helper()
		var source any = "cli"
		index := "cli"
		if ancestor != "" {
			source = doc{"subagent": doc{"thread_spawn": doc{"parent_thread_id": ancestor, "depth": 1}}}
			index = canonical(source)
			if _, err := db.Exec("INSERT INTO thread_spawn_edges VALUES (?,?,'completed')", ancestor, id); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(root, "sessions", "2026", "12", "09", "rollout-2026-12-09T08-45-00-"+id+".jsonl")
		put(t, path, doc{"type": "session_meta", "payload": doc{"id": id, "cwd": root, "source": source}})
		if _, err := db.Exec("INSERT INTO threads VALUES (?,?,?,0,?)", id, path, index, root); err != nil {
			t.Fatal(err)
		}
	}
	add(parent, "")
	add(child, parent)
	add(other, "")
	path := filepath.Join(dir, "reviewed.json")
	o := options{"delete_action": {"plan"}, "client": {"native"}, "codex_home": {root}, "codex_bin": {binary}, "out": {path}}
	for _, ids := range [][]string{{parent}, {child}, {parent, child, child}, {parent, child, other}} {
		o["record_id"] = ids
		if result, rc, _ := Operation([]string{"delete"}, o); rc != 3 || result.(doc)["mutation_started"] != false {
			t.Fatalf("accepted incomplete or ambiguous selection %v: %v", ids, result)
		}
	}
	o["record_id"] = []string{parent, child}
	if result, rc, _ := Operation([]string{"delete"}, o); rc != 0 {
		t.Fatal(rc, result)
	}
	d, err := legacy.ReadPlan(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := parentOf(d)
	if err != nil || n.record != parent || !slices.Equal(n.members, []string{child, parent}) {
		t.Fatal("family was not bound to the true root", n.record, n.members, err)
	}
	for _, bad := range []struct {
		key, code string
		values    []string
	}{
		{"operation_id", "operation_id_mismatch", []string{"other"}},
		{"authorized_plan_sha256", "authorization_hash_mismatch", []string{str(n.child["plan_sha256"])}},
		{"clients_closed", "clients_closed_ack_required", nil},
		{"client", "native_operation_scope_mismatch", []string{"cindy"}},
		{"record_id", "native_operation_scope_mismatch", []string{parent}},
		{"record_id", "native_operation_scope_mismatch", []string{parent, child, other}},
		{"record_id", "native_operation_scope_mismatch", []string{parent, child, child}},
		{"engine", "native_operation_scope_mismatch", []string{"pi"}},
		{"operation_home", "native_store_mismatch", []string{dir}},
		{"codex_home", "native_store_mismatch", []string{dir}},
		{"codex_bin", "native_runtime_mismatch", []string{path}},
		{"all_projects", "unsupported_native_scope", []string{"true"}},
	} {
		request := options{"operation_id": {str(d["operation_id"])}, "authorized_plan_sha256": {str(d["plan_sha256"])}, "clients_closed": {"true"}}
		request[bad.key] = bad.values
		value, rc, handled := n.command("delete", "apply", request)
		r := value.(doc)
		if !handled || rc != 3 || r["mutation_started"] != false || r["modified"] != false || r["blockers"].([]doc)[0]["blocker_code"] != bad.code {
			t.Fatalf("wrong rejection for %s: %v", bad.key, r)
		}
	}
	if _, err := legacy.LookupBatch(root, str(n.child["operation_id"])); !os.IsNotExist(err) {
		t.Fatalf("rejected requests must not accept the child: %v", err)
	}
	d["scope"].(doc)["record_ids"] = []any{parent}
	if _, err := parentOf(d); err == nil {
		t.Fatal("accepted a parent without its selected child")
	}
	args := options{"delete_action": {"apply"}, "operation_id": {str(d["operation_id"])}, "plan": {path}, "clients_closed": {"true"}, "authorized_plan_sha256": {str(d["plan_sha256"])}}
	add("82be54bf-8d28-40e2-882d-09029506ef8e", parent)
	result, rc, _ := Operation([]string{"delete"}, args)
	if rc != 3 || result.(doc)["mutation_started"] != false || result.(doc)["blockers"].([]doc)[0]["blocker_code"] != "native_operation_plan_changed" {
		t.Fatal("a later child must invalidate the approval before dispatch", rc, result)
	}
}

func TestNativeParentBindsChildAndUnselectedScope(t *testing.T) {
	root := isolatedOperationHome(t)
	dest := t.TempDir()
	binary := filepath.Join(dest, "fixture-provider")
	if err := os.WriteFile(binary, []byte("fixture only"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,rollout_path TEXT,source TEXT,archived INTEGER,cwd TEXT,first_user_message TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	const selected = "204778ce-6c6a-42cb-a6f1-4bab32cae1dd"
	const neighbor = "74cc5d50-93b2-4c7e-8f4a-0cf170812655"
	for _, id := range []string{selected, neighbor} {
		path := filepath.Join(root, "sessions", id+".jsonl")
		put(t, path, doc{"type": "session_meta", "payload": doc{"id": id, "cwd": root, "source": "cli"}})
		if _, err := db.Exec("INSERT INTO threads VALUES(?,?,?,?,?,?)", id, path, "cli", 0, root, "original"); err != nil {
			t.Fatal(err)
		}
	}
	db.SetMaxIdleConns(0)
	path := filepath.Join(dest, "approved.json")
	o := options{"client": {"native"}, "record_id": {selected}, "codex_home": {root}, "codex_bin": {binary}, "out": {path}, "delete_action": {"plan"}}
	plan, rc, handled := Operation([]string{"delete"}, o)
	if !handled || rc != 0 {
		t.Fatal(rc, plan)
	}
	document, err := legacy.ReadPlan(path)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := parentOf(document)
	if err != nil {
		t.Fatal(err)
	}
	if parent.child["plan_sha256"] == document["plan_sha256"] {
		t.Fatal("the child reused the parent approval")
	}
	args := options{"delete_action": {"apply"}, "operation_id": {str(document["operation_id"])}, "plan": {path}, "clients_closed": {"true"}, "authorized_plan_sha256": {str(parent.child["plan_sha256"])}}
	value, rc, _ := Operation([]string{"delete"}, args)
	if rc != 3 || value.(doc)["mutation_started"] != false {
		t.Fatal("child approval authorized a parent", rc, value)
	}
	document["related_stores"].(doc)["unexpected"] = "change outside the child"
	document["plan_sha256"], err = legacy.PlanHash(document)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parentOf(document); err == nil {
		t.Fatal("child did not authenticate the original parent scope")
	}
	if _, err = db.Exec("UPDATE threads SET first_user_message=? WHERE id=?", "changed private field", neighbor); err != nil {
		t.Fatal(err)
	}
	args["authorized_plan_sha256"] = []string{str(plan.(doc)["plan_sha256"])}
	value, rc, _ = Operation([]string{"delete"}, args)
	if rc != 3 || value.(doc)["mutation_started"] != false || value.(doc)["blockers"].([]doc)[0]["blocker_code"] != "native_operation_plan_changed" {
		t.Fatal("neighbor change did not invalidate the original parent before dispatch", rc, value)
	}
}
