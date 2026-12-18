package legacy

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPythonCanonicalJSON(t *testing.T) {
	// Golden from Python 3.12 json.dumps(ensure_ascii=False, sort_keys=True,
	// separators=(",", ":"), allow_nan=False), on candidate c49ac731.
	raw := "{\"n\":[1,1.0,1e-4,1e-5,1e16,-0.0,123456789012345678901234567890],\"路径\":\"中<>&\\u2028\\u2029\",\"seq\":[-0,\"\\n\",\"\\u0010\"],\"nested\":{\"plan_sha256\":\"kept\"},\"plan_sha256\":\"omit\"}"
	value, e := decode([]byte(raw))
	if e != nil {
		t.Fatal(e)
	}
	h, e := digest(obj(value), "plan_sha256")
	if e != nil || h != "10a36d7fe2b9095516e937e71af53c267fbdc3e2014e6ee8690a5664391efead" {
		t.Fatalf("digest %s error %v", h, e)
	}
	for _, bad := range []string{"{\"a\":1,\"a\":1}", "[\"\\udc00\"]", "[\"\\ud800\"]", "[]null", string([]byte{0xff})} {
		if _, e := decode([]byte(bad)); e == nil {
			t.Fatalf("unsafe JSON %q accepted", bad)
		}
	}
}

func writeDoc(t *testing.T, path string, m doc) {
	t.Helper()
	b, e := canonical(m)
	if e != nil {
		t.Fatal(e)
	}
	writeBytes(t, path, append(b, '\n'))
}
func writeBytes(t *testing.T, path string, b []byte) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func bind(t *testing.T, m doc, key string) doc {
	t.Helper()
	h, e := digest(m, key)
	if e != nil {
		t.Fatal(e)
	}
	m[key] = h
	return m
}

func fixture(t *testing.T) store {
	t.Helper()
	dir := t.TempDir()
	co := filepath.Join(dir, "checkout")
	writeBytes(t, filepath.Join(co, "pyproject.toml"), []byte("[project]\nname = \"ratel-agent-manager\"\n"))
	// macOS /var is a symlink. Store and checkout identities use physical paths.
	co, e := filepath.EvalSymlinks(co)
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("RATEL_CHECKOUT", co)
	physical := filepath.Join(dir, "原生")
	if e := os.Mkdir(physical, 0700); e != nil {
		t.Fatal(e)
	}
	s, e := locate(physical)
	if e != nil {
		t.Fatal(e)
	}
	writeDoc(t, filepath.Join(filepath.Dir(s.control), "store.json"), doc{"schema_version": "lam.state-store.v1", "root": s.root})
	writeBytes(t, filepath.Join(s.operations, ".mutation.lock"), nil)
	return s
}
func journalFixture(t *testing.T, s store, id, goal string) {
	t.Helper()
	journalFixtureSchema(t, s, id, goal, "larj.child-operation-plan.v1")
}
func journalFixtureSchema(t *testing.T, s store, id, goal, schema string) {
	t.Helper()
	dir := filepath.Join(s.operations, id)
	a := doc{"action_id": "act", "kind": "delete_conversation", "target": doc{"storage_id": storageID(s.root), "thread_id": "one"}, "impact": doc{"affected_thread_ids": []string{"one"}}}
	p := bind(t, doc{"schema_version": schema, "operation_id": id, "parent_operation_id": "old-parent", "target": doc{"storage_id": storageID(s.root), "codex_home": s.root}, "mutation_family": "delete_conversation", "actions": []any{a}}, "plan_sha256")
	writeDoc(t, filepath.Join(dir, "plan.json"), p)
	done := goal == "complete" || goal == "completed_with_residuals"
	phase := "preflight"
	action := "not_started"
	started := goal != "pending"
	if started {
		phase = "executing"
		action = "mutation_started"
	}
	if done {
		phase = "finished"
		action = "verified"
	}
	events := []doc{{"event": "plan_accepted"}}
	if started {
		events = append(events, doc{"event": "mutation_started"})
	}
	if done {
		events = append(events, doc{"event": "batch_finished", "goal_status": goal})
	} else {
		goal = "unknown"
	}
	var buf bytes.Buffer
	for i, ev := range events {
		ev["sequence"] = i + 1
		ev["operation_id"] = id
		ev["plan_sha256"] = p["plan_sha256"]
		b, e := canonical(ev)
		if e != nil {
			t.Fatal(e)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	writeBytes(t, filepath.Join(dir, "events.jsonl"), buf.Bytes())
	writeDoc(t, filepath.Join(dir, "state.json"), doc{"schema_version": "larj.agent-state.v1", "operation_id": id, "plan_sha256": p["plan_sha256"],
		"goal_status": goal, "goal_satisfied": goal == "complete", "modified": done, "mutation_started": started, "phase": phase, "current_action_state": action,
		"next_event_sequence": len(events) + 1})
	if done {
		writeDoc(t, filepath.Join(dir, "result.json"), doc{"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "command": "agent", "mode": "agent",
			"operation_id": id, "plan_sha256": p["plan_sha256"], "goal_status": goal, "goal_satisfied": goal == "complete", "modified": true, "mutation_started": true,
			"blockers": []any{}, "counts": doc{}, "verification": doc{"all_satisfied": goal == "complete", "verified_action_ids": []string{"act"}}, "final_scope_verification": doc{"all_satisfied": goal == "complete", "scan_complete": true}})
	}
}
func callState(t *testing.T, s store, verb string, opts map[string][]string) (doc, int) {
	t.Helper()
	if opts == nil {
		opts = map[string][]string{}
	}
	opts["root"] = []string{s.root}
	v, code := Run([]string{"state", verb}, opts)
	return obj(v), code
}
func TestCompactionRecoveryAndFrozenNeighbors(t *testing.T) {
	s := fixture(t)
	journalFixture(t, s, "one", "complete")
	journalFixture(t, s, "neighbor", "unknown")
	keep := filepath.Join(s.operations, "neighbor", "events.jsonl")
	before := readBytes(t, keep)
	dir := filepath.Join(s.operations, "one")
	oldPlan := readBytes(t, filepath.Join(dir, "plan.json"))
	// The operation was interrupted immediately after the receipt became durable.
	j, e := s.snapshot("one")
	if e != nil {
		t.Fatal(e)
	}
	if e = j.parse(); e != nil {
		t.Fatal(e)
	}
	receipt, e := j.compactReceipt(time.Now())
	if e != nil {
		t.Fatal(e)
	}
	writeDoc(t, filepath.Join(dir, "receipt.json"), receipt)
	plan, code := callState(t, s, "cleanup", nil)
	if code != 0 {
		t.Fatalf("%d %v", code, plan)
	}
	if !bytes.Equal(oldPlan, readBytes(t, filepath.Join(dir, "plan.json"))) {
		t.Fatal("preview changed frozen bytes")
	}
	_, code = callState(t, s, "cleanup", map[string][]string{"apply": {"true"}, "plan_sha256": {"wrong"}})
	if code != 3 {
		t.Fatal("bad approval accepted")
	}
	res, code := callState(t, s, "cleanup", map[string][]string{"apply": {"true"}, "plan_sha256": {text(plan["plan_sha256"])}})
	if code != 0 || res["modified"] != true {
		t.Fatalf("%d %v", code, res)
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 1 || files[0].Name() != "receipt.json" {
		t.Fatal("did not finish interrupted compaction", files, e)
	}
	if !bytes.Equal(before, readBytes(t, keep)) {
		t.Fatal("unreviewed neighbor changed")
	}
	expired := copyDoc(receipt)
	expired["completed_at"] = "2020-01-01T00:00:00+00:00"
	expired["receipt_expires_at"] = "2020-01-08T00:00:00+00:00"
	writeDoc(t, filepath.Join(dir, "receipt.json"), bind(t, expired, "receipt_sha256"))
	fresh, code := callState(t, s, "cleanup", nil)
	if code != 0 {
		t.Fatal(fresh)
	}
	_, code = callState(t, s, "cleanup", map[string][]string{"apply": {"true"}, "plan_sha256": {text(fresh["plan_sha256"])}})
	if code != 0 {
		t.Fatal("receipt expiry failed")
	}
	if _, e = os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("receipt survived reviewed expiry", e)
	}
	if !bytes.Equal(before, readBytes(t, keep)) {
		t.Fatal("expiry changed unreviewed neighbor")
	}
}
func TestStateRetainsUnsupportedChildSchema(t *testing.T) {
	s := fixture(t)
	const id = "retained-v2"
	journalFixtureSchema(t, s, id, "complete", "larj.child-operation-plan.v2")
	report, code := callState(t, s, "inventory", nil)
	if code != 0 {
		t.Fatal(report)
	}
	row := report["operations"].([]doc)[0]
	if row["operation_id"] != id || row["action"] != "retain" || row["trusted_terminal"] != false || row["reason"] != "recovery_required" {
		t.Fatal(row)
	}
}

func TestStoreIdentityAndUntrustedJournal(t *testing.T) {
	s := fixture(t)
	journalFixture(t, s, "bad", "complete")
	p := filepath.Join(s.operations, "bad", "plan.json")
	before := readBytes(t, p)
	altered := bytes.Replace(before, []byte("old-parent"), []byte("new-parent"), 1)
	writeBytes(t, p, altered)
	report, code := callState(t, s, "inventory", nil)
	if code != 0 {
		t.Fatal(report)
	}
	row := report["operations"].([]doc)[0]
	if row["trusted_terminal"] != false || row["reason"] != "recovery_required" {
		t.Fatal(row)
	}
	writeBytes(t, p, before)
	writeDoc(t, filepath.Join(s.base, "second", "store.json"), doc{"schema_version": "lam.state-store.v1", "root": s.root})
	_, code = callState(t, s, "cleanup", nil)
	if code != 3 {
		t.Fatal("duplicate control accepted")
	}
	if !bytes.Equal(before, readBytes(t, p)) {
		t.Fatal("conflict changed plan")
	}
}
func TestOperationStatusKeepsAttemptFactsAndPreservesLockedJournal(t *testing.T) {
	s := fixture(t)
	journalFixture(t, s, "kid", "complete")
	p := filepath.Join(s.operations, "kid", "plan.json")
	before := readBytes(t, p)
	call := func(verb string) (doc, int) {
		v, c := Run([]string{"operation", verb}, map[string][]string{"operation_id": {"kid"}, "plan": {p}})
		return obj(v), c
	}
	result, code := call("status")
	if code != 0 || result["modified"] != true {
		t.Fatalf("%d %v", code, result)
	}
	// A checkpoint cannot establish a fresh native database scan.
	result, code = call("verify")
	if code != 1 || result["mutation_started"] != true {
		t.Fatalf("%d %v", code, result)
	}
	lock := filepath.Join(s.operations, "kid", "apply.lock")
	writeBytes(t, lock, []byte("uncertain\n"))
	result, code = call("status")
	if code != 1 || result["modified"] != true || result["goal_satisfied"] != false {
		t.Fatalf("%d %v", code, result)
	}
	if !bytes.Equal(readBytes(t, p), before) || string(readBytes(t, lock)) != "uncertain\n" {
		t.Fatal("changed immutable evidence")
	}
	resultAny, code := Run([]string{"operation", "status"}, map[string][]string{"operation_id": {"../kid"}, "plan": {p}})
	if code != 3 {
		t.Fatal("unsafe operation id", resultAny)
	}
}
func TestExistingLockIsShared(t *testing.T) {
	s := fixture(t)
	f, e := os.OpenFile(filepath.Join(s.operations, ".mutation.lock"), os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = lockOS(f); e != nil {
		t.Fatal(e)
	}
	defer unlockOS(f)
	result, code := callState(t, s, "inventory", nil)
	if code != 3 {
		t.Fatal("contended lock", result)
	}
}
func TestReceiptHashAndContradiction(t *testing.T) {
	s := fixture(t)
	journalFixture(t, s, "r", "complete")
	j, e := s.snapshot("r")
	if e != nil {
		t.Fatal(e)
	}
	if e = j.parse(); e != nil {
		t.Fatal(e)
	}
	r, e := j.compactReceipt(time.Now())
	if e != nil {
		t.Fatal(e)
	}
	r["modified"] = false
	writeDoc(t, filepath.Join(j.dir, "receipt.json"), r)
	report, code := callState(t, s, "inventory", nil)
	if code != 0 || report["operations"].([]doc)[0]["trusted_terminal"] != false {
		t.Fatalf("forged receipt %d %v", code, report)
	}
}
