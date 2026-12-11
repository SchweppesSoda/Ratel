package legacy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if e != nil || latest.Locked || len(latest.Events) != 5 || latest.Result["modified"] != true {
		t.Fatal(latest, e)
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
