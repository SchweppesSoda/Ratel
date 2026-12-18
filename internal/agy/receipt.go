package agy

import "github.com/SchweppesSoda/Ratel/internal/legacy"

// A compacted receipt has no frozen file inventory. Its action can identify
// the historical writer, but an ID alone cannot certify today's native store.
func receiptByID(verb string, o map[string][]string) (any, int, bool) {
	id := arg(o, "operation_id")
	root := arg(o, "operation_home")
	if root == "" {
		root = arg(o, "codex_home")
	}
	if root == "" || id == "" || arg(o, "plan") != "" {
		return nil, 0, false
	}
	j, err := legacy.LookupBatch(root, id)
	if err != nil || j.Receipt == nil {
		return nil, 0, false
	}
	r := j.Receipt
	acts, ok := objectsIn(r["action_statuses"])
	if !ok || len(acts) != 1 || asText(acts[0]["action_id"]) != mutationFamily+":"+id {
		return nil, 0, false
	}
	modified, started := j.MutationFacts()
	a := approved{id: id, hash: asText(r["plan_sha256"]), action: mutationFamily + ":" + id}
	goal := asText(r["goal_status"])
	why := ""
	if j.Locked {
		goal, why = "unknown", "antigravity_cli_apply_lock_present"
	} else if verb == "verify" {
		goal, why = "unknown", "antigravity_cli_compacted_evidence_unavailable"
	}
	d := a.view(verb, goal, why, modified, started)
	delete(d, "scope")
	d["counts"] = r["counts"]
	d["retained_completion_receipt"] = true
	d["receipt_sha256"] = r["receipt_sha256"]
	return publicOp("operation", verb, d)
}
