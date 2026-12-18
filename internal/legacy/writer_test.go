package legacy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func freshWriterRoot(t *testing.T) (string, string) {
	t.Helper()
	b := t.TempDir()
	co := filepath.Join(b, "checkout")
	root := filepath.Join(b, "native")
	writeBytes(t, filepath.Join(co, "pyproject.toml"), []byte("[project]\nname = \"local-agent-manager\"\n"))
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("RATEL_CHECKOUT", co)
	return root, co
}
func frozenTestPlan(t *testing.T, root, id string) doc {
	t.Helper()
	root, e := physicalRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	a := doc{"action_id": "test-action", "kind": "delete_pi_session", "target": doc{"thread_id": "synthetic", "storage_id": storageID(root)}}
	return bind(t, doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": id, "parent_operation_id": "test-parent", "target": doc{"codex_home": root, "storage_id": storageID(root)},
		"actions": []any{a}, "authorization": doc{"blockers": []any{}}, "mutation_family": "delete_pi_session"}, "plan_sha256")
}
func TestFrozenDispatchAndColdRead(t *testing.T) {
	root, _ := freshWriterRoot(t)
	p := frozenTestPlan(t, root, "qualified")
	if e := AcceptBatch(root, p); e != nil {
		t.Fatal(e)
	}
	early, e := LookupBatch(root, "qualified")
	if e != nil || len(early.Events) != 1 || early.Locked || early.State["phase"] != "preflight" {
		t.Fatal(early, e)
	}
	count := 0
	apply := func(mark Checkpoint) (BatchResult, error) {
		count++
		for _, stage := range []string{"mutation_started", "mutation_observed", "verified"} {
			if e := mark("test-action", stage, stage == "mutation_observed"); e != nil {
				return BatchResult{}, e
			}
		}
		return BatchResult{Goal: "complete", Modified: true, ScanComplete: true, Verified: []string{"test-action"}, Details: doc{"counts": doc{"approved_file_count": 1}, "custom": "kept"}}, nil
	}
	result, e := ExecuteBatch(root, p, apply)
	if e != nil || result["goal_status"] != "complete" || result["custom"] != "kept" || count != 1 {
		t.Fatal(result, e, count)
	}
	latest, e := LookupBatch(root, "qualified")
	if e != nil || latest.Locked || len(latest.Events) != 5 || latest.Result["modified"] != true || !latest.PreviouslyCompleted() {
		t.Fatal(latest, e)
	}
	completed := journal{id: "qualified", plan: latest.Plan, result: latest.Result, state: latest.State, events: latest.Events}
	proof, e := completed.compactReceipt(time.Now())
	if e != nil || validateReceipt(proof, "qualified") != nil || !(BatchJournal{Receipt: proof}).CommitRecorded("test-action") {
		t.Fatal("successful action lost its verification during compaction", e)
	}
	result, e = ExecuteBatch(root, p, apply)
	if e != nil || count != 1 || result["goal_status"] != "complete" {
		t.Fatal(result, e, count)
	}
	changed := copyDoc(p)
	changed["new_family"] = true
	bind(t, changed, "plan_sha256")
	if e = AcceptBatch(root, changed); e == nil {
		t.Fatal("ID reused for other plan")
	}
	result, e = VerifyBatch(root, p, func(j BatchJournal) (BatchResult, error) {
		return BatchResult{Goal: "completed_with_residuals", ScanComplete: true}, nil
	})
	if e != nil || result["goal_status"] != "completed_with_residuals" || result["modified"] != true {
		t.Fatal(result, e)
	}
	latest, e = LookupBatch(root, "qualified")
	if e != nil || !latest.PreviouslyCompleted() || latest.Result["goal_status"] != "completed_with_residuals" {
		t.Fatal("lost terminal history", e)
	}
	stored := journal{id: "qualified", plan: latest.Plan, result: latest.Result, state: latest.State, events: latest.Events}
	receipt, e := stored.compactReceipt(time.Now())
	if e != nil || validateReceipt(receipt, "qualified") != nil || receipt["goal_status"] != "completed_with_residuals" {
		t.Fatal("invalid compacted result", e)
	}
	compacted := BatchJournal{Receipt: receipt}
	if !compacted.PreviouslyCompleted() || compacted.MutationObserved("test-action") {
		t.Fatal("compaction must retain history without creating current commit proof")
	}
	if compacted.CommitRecorded("test-action") {
		t.Fatal("past completion authorized residual receipt")
	}
	receipt["previously_completed"] = "true"
	bind(t, receipt, "receipt_sha256")
	if validateReceipt(receipt, "qualified") == nil {
		t.Fatal("accepted forged type for historical fact")
	}
	s, e := locate(root)
	if e != nil {
		t.Fatal(e)
	}
	preview, code := callState(t, s, "cleanup", nil)
	if code != 0 {
		t.Fatal(preview)
	}
	if result, code = callState(t, s, "cleanup", map[string][]string{"apply": {"true"}, "plan_sha256": {text(preview["plan_sha256"])}}); code != 0 || result["modified"] != true {
		t.Fatal(result)
	}
	cold, e := LookupBatch(root, "qualified")
	if e != nil || cold.Plan != nil || !cold.BoundTo(text(p["plan_sha256"])) || !cold.PreviouslyCompleted() || cold.CommitRecorded("test-action") {
		t.Fatal("cold read lost history or certified a residual", e)
	}
	if d := receiptResult(cold.Receipt, "status"); d["previously_completed"] != true || d["goal_satisfied"] != false || d["goal_status"] != "completed_with_residuals" {
		t.Fatal("receipt projection lost history", d)
	}
	if result, e = ExecuteBatch(root, p, apply); e != nil || count != 1 || result["goal_status"] != "completed_with_residuals" {
		t.Fatal("compacted attempt was dispatched again", result, e, count)
	}
}

func TestCommitEvidenceRequiresTheApprovedAction(t *testing.T) {
	receipt := doc{"goal_status": "complete", "mutation_started": true, "modified": true,
		"action_statuses": []any{doc{"action_id": "first", "status": "verified"}, doc{"action_id": "other", "status": "not_verified"}}}
	j := BatchJournal{Receipt: receipt}
	if !j.CommitRecorded("first") || j.CommitRecorded("missing") || j.CommitRecorded("other") {
		t.Fatal("receipt lost action binding")
	}
	receipt["mutation_started"] = false
	if j.CommitRecorded("first") {
		t.Fatal("receipt missing mutation gate")
	}
}

func TestBatchHistoryBindingAndMutationFacts(t *testing.T) {
	hash := strings.Repeat("a", 64)
	plan := doc{"plan_sha256": hash}
	for _, j := range []BatchJournal{
		{Plan: plan, State: doc{"attempted": true}},
		{Plan: plan, Result: doc{"mutation_attempted": true}},
		{Receipt: doc{"plan_sha256": hash, "mutation_started": true}},
		{Plan: plan, Events: []doc{{"event": "orca_runtime_startup"}}},
		{Plan: plan, Events: []doc{{"event": "mutation_started"}}},
	} {
		m, s := j.MutationFacts()
		if !j.BoundTo(hash) || j.BoundTo(strings.Repeat("b", 64)) || !s || m || j.PreviouslyCompleted() {
			t.Fatal("attempt or binding lost", j)
		}
	}
	j := BatchJournal{Plan: plan, Receipt: doc{"plan_sha256": strings.Repeat("b", 64)}, Events: []doc{{"event": "mutation_observed", "modified": true}}}
	m, s := j.MutationFacts()
	if j.BoundTo(hash) || !m || !s || j.PreviouslyCompleted() {
		t.Fatal("inconsistent approval or fabricated completion")
	}
}

func TestObservedMutationAloneIsNotCompletion(t *testing.T) {
	j := BatchJournal{State: doc{"modified": true, "mutation_started": true}, Events: []doc{
		{"event": "mutation_observed", "action_id": "action", "modified": true},
		{"event": "verified", "action_id": "action"},
		{"event": "operation_finished", "goal_status": "unknown"},
	}}
	if !j.MutationObserved("action") || j.PreviouslyCompleted() {
		t.Fatal("single checkpoint accepted as a completed batch")
	}
	j = BatchJournal{Receipt: doc{"modified": true, "mutation_started": true, "goal_status": "complete"}}
	if !j.PreviouslyCompleted() {
		t.Fatal("lost compacted receipt")
	}
}
func TestUnknownOrLockedBatchNeverReplays(t *testing.T) {
	root, _ := freshWriterRoot(t)
	p := frozenTestPlan(t, root, "interrupted")
	run := func(mark Checkpoint) (BatchResult, error) {
		if e := mark("test-action", "mutation_started", false); e != nil {
			return BatchResult{}, e
		}
		return BatchResult{}, errors.New("simulated loss of result")
	}
	out, e := ExecuteBatch(root, p, run)
	if e != nil || out["goal_status"] != "unknown" || out["mutation_started"] != true {
		t.Fatal(out, e)
	}
	count := 0
	noCall := func(mark Checkpoint) (BatchResult, error) { count++; return BatchResult{}, nil }
	out, e = ExecuteBatch(root, p, noCall)
	if e != nil || out["goal_status"] != "unknown" || count != 0 {
		t.Fatal(out, e, count)
	}
	other := frozenTestPlan(t, root, "next")
	if _, e = ExecuteBatch(root, other, noCall); e == nil || count != 0 {
		t.Fatal("sibling was admitted")
	}
	path, e := BatchPlanLocation(root, "interrupted")
	if e != nil {
		t.Fatal(e)
	}
	lock := filepath.Join(filepath.Dir(path), "apply.lock")
	writeBytes(t, lock, []byte("{\"pid\":1}\n"))
	if _, e = VerifyBatch(root, p, func(BatchJournal) (BatchResult, error) {
		t.Fatal("verifier invoked through existing apply lock")
		return BatchResult{}, nil
	}); e == nil {
		t.Fatal("locked verify succeeded")
	}
	j, e := LookupBatch(root, "interrupted")
	if e != nil || !j.Locked || j.State["mutation_started"] != true {
		t.Fatal(j, e)
	}
}
func TestMaintenanceOriginalTargetAndExclusivePlanPublication(t *testing.T) {
	root, _ := freshWriterRoot(t)
	root, e := physicalRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	p := bind(t, doc{"operation_id": "maint", "schema_version": "larj.child-operation-plan.v1", "writer": "client-artifact-maintenance", "mutation_family": "cleanup_client_artifacts",
		"target": doc{"codex_home": root}, "scope": doc{"root": root, "client": "codex"}, "artifact_evidence": doc{"root": root, "client": "codex"},
		"actions": []any{doc{"kind": "cleanup_client_artifacts", "action_id": "cleanup_client_artifacts:maint"}}}, "plan_sha256")
	if e = AcceptBatch(root, p); e != nil {
		t.Fatal(e)
	}
	path, e := PlanLocation("maint", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = SavePlan(path, p); e != nil {
		t.Fatal(e)
	}
	if e = SavePlan(path, p); e == nil {
		t.Fatal("existing external plan overwritten")
	}
	if _, e = ReadPlan(path); e != nil {
		t.Fatal(e)
	}
	wrong := copyDoc(p)
	wrong["operation_id"] = "other"
	wrong["scope"] = doc{"root": root, "client": "unrelated"}
	bind(t, wrong, "plan_sha256")
	if e = AcceptBatch(root, wrong); e == nil {
		t.Fatal("missing storage ID allowed for an unbound maintenance plan")
	}
}

func TestInterruptedStartupRetainsAttemptBeforeStatePublication(t *testing.T) {
	root, _ := freshWriterRoot(t)
	const id = "startup"
	p := frozenTestPlan(t, root, id)
	if err := AcceptBatch(root, p); err != nil {
		t.Fatal(err)
	}
	path, err := BatchPlanLocation(root, id)
	if err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(filepath.Dir(path), "events.jsonl")
	line, err := canonical(doc{"operation_id": id, "plan_sha256": p["plan_sha256"], "sequence": 2, "event": "orca_runtime_startup"})
	if err != nil {
		t.Fatal(err)
	}
	writeBytes(t, events, append(append(readBytes(t, events), line...), '\n'))
	if _, err = LookupBatch(root, id); err == nil {
		t.Fatal("accepted state lagging the durable startup")
	}
	m, started, err := InterruptedFacts(root, id, text(p["plan_sha256"]))
	if err != nil || m || !started {
		t.Fatal("lost attempt at crash boundary", m, started, err)
	}
	writeBytes(t, events, append(readBytes(t, events), '{'))
	m, started, err = InterruptedFacts(root, id, text(p["plan_sha256"]))
	if err == nil || m || !started {
		t.Fatal("partial event must not erase a previous durable attempt", m, started, err)
	}
}

func TestObserveBatchRequiresOriginalJournalAndFreeGate(t *testing.T) {
	root, _ := freshWriterRoot(t)
	id := "observed"
	p := frozenTestPlan(t, root, id)
	if err := AcceptBatch(root, p); err != nil {
		t.Fatal(err)
	}
	sum := text(p["plan_sha256"])
	calls := 0
	observe := func(j BatchJournal) error {
		calls++
		if j.Plan["operation_id"] != id || j.Plan["plan_sha256"] != sum || j.Locked {
			t.Fatal("wrong journal delivered")
		}
		return nil
	}
	if err := WithObservedBatch(root, id, sum, observe); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", strings.Repeat("0", 64)} {
		if err := WithObservedBatch(root, id, invalid, observe); err == nil {
			t.Fatal("wrong approval accepted")
		}
	}
	path, err := BatchPlanLocation(root, id)
	if err != nil {
		t.Fatal(err)
	}
	writeBytes(t, filepath.Join(filepath.Dir(path), "apply.lock"), []byte("{}\n"))
	if WithObservedBatch(root, id, sum, observe) == nil || calls != 1 {
		t.Fatal("observer entered contended or unbound journal")
	}
}
