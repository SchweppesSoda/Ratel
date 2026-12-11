package legacy

import (
	"errors"
	"testing"
)

func TestPreDispatchRejectionRetriesOneTime(t *testing.T) {
	root, _ := freshWriterRoot(t)
	plan := frozenTestPlan(t, root, "preflight-retry")
	r, err := ExecuteBatch(root, plan, func(Checkpoint) (BatchResult, error) {
		return BatchResult{}, errors.New("temporary file sharing dispute")
	})
	if err != nil || r["goal_status"] != "blocked" || r["modified"] != false || r["mutation_started"] != false {
		t.Fatal(r, err)
	}
	calls := 0
	run := func(mark Checkpoint) (BatchResult, error) {
		calls++
		for _, stage := range []string{"mutation_started", "mutation_observed", "verified"} {
			if err := mark("test-action", stage, stage == "mutation_observed"); err != nil {
				return BatchResult{}, err
			}
		}
		return BatchResult{Goal: "complete", Modified: true, ScanComplete: true, Verified: []string{"test-action"}}, nil
	}
	for i := 0; i < 2; i++ {
		r, err = ExecuteBatch(root, plan, run)
		if err != nil || r["goal_status"] != "complete" || calls != 1 {
			t.Fatal(r, err, calls)
		}
	}
	j, err := LookupBatch(root, "preflight-retry")
	if err != nil {
		t.Fatal(err)
	}
	retries := 0
	for _, e := range j.Events {
		if e["event"] == "preflight_retried" {
			retries++
			if len(list(e["previous_blockers"])) != 1 {
				t.Fatal(e)
			}
		}
	}
	if retries != 1 {
		t.Fatal(retries)
	}
}
func TestIncompleteProviderScanCannotFinish(t *testing.T) {
	root, _ := freshWriterRoot(t)
	p := frozenTestPlan(t, root, "not-verified")
	r, err := ExecuteBatch(root, p, func(mark Checkpoint) (BatchResult, error) {
		if e := mark("test-action", "mutation_started", false); e != nil {
			return BatchResult{}, e
		}
		return BatchResult{Goal: "complete", ScanComplete: false, Verified: []string{"test-action"}}, nil
	})
	if err == nil || r != nil {
		t.Fatal(r, err)
	}
	j, err := LookupBatch(root, "not-verified")
	if err != nil || !j.Locked || j.Result != nil || j.State["mutation_started"] != true {
		t.Fatal(j, err)
	}
}
