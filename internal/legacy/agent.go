package legacy

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

func agentExit(goal string) int {
	switch goal {
	case "complete":
		return 0
	case "blocked", "completed_with_residuals":
		return 3
	}
	return 1
}

// A writer may own the OS gate while an observer asks about an earlier
// mutation. Two matching validated snapshots may attest to past facts. They
// never authorize a dispatch or turn a contended operation into a completion.
func contendedJournal(root, id string) (BatchJournal, error) {
	var empty BatchJournal
	s, e := locate(root)
	if e != nil {
		return empty, e
	}
	read := func() (*journal, error) {
		if e := s.checkDomains(); e != nil {
			return nil, e
		}
		if e := s.checkBinding(); e != nil {
			return nil, e
		}
		return s.loadBatch(id)
	}
	a, e := read()
	if e != nil {
		return empty, e
	}
	b, e := read()
	if e != nil {
		return empty, e
	}
	if !reflect.DeepEqual(a.raw, b.raw) {
		return empty, errors.New("journal changed while the physical root was locked")
	}
	if e = s.checkDomains(); e != nil {
		return empty, e
	}
	if e = s.checkBinding(); e != nil {
		return empty, e
	}
	return b.public(), nil
}

func receiptResult(r doc, verb string) doc {
	ids, verified := []string{}, []string{}
	for _, v := range list(r["action_statuses"]) {
		a := obj(v)
		id := text(a["action_id"])
		ids = append(ids, id)
		if a["status"] == "verified" {
			verified = append(verified, id)
		}
	}
	d := doc{"schema_version": "larj.agent-result.v1", "receipt_schema_version": r["schema_version"], "document_type": "operation_result", "command": "agent", "subcommand": verb,
		"mode": "agent", "goal_satisfied": r["goal_status"] == "complete", "action_ids": ids, "verified_action_ids": verified, "compacted": true,
		"verification":             doc{"all_satisfied": r["exact_goal_satisfied"], "verified_action_ids": verified},
		"final_scope_verification": doc{"all_satisfied": r["full_scope_satisfied"], "scan_complete": r["full_scope_scan_complete"]}}
	for _, k := range strings.Fields("source_subcommand phase operation_id plan_sha256 goal_status modified mutation_started blockers counts completed_at receipt_expires_at receipt_sha256 runtime_instance") {
		if x, ok := r[k]; ok {
			d[k] = x
		}
	}
	return d
}

// AgentQuery reads the journal at the historical physical home. Fresh physical
// verification is delegated to its adapter. A compacted receipt can attest to
// its historical terminal result after that adapter's evidence has expired.
func AgentQuery(verb string, o map[string][]string) (any, int) {
	id := opt(o, "operation_id")
	counts := map[string]int{}
	for _, n := range strings.Fields("finding_count issue_group_count root_action_count affected_thread_count artifact_count blocked_group_count legacy_residual_line_count legacy_residual_unique_thread_count") {
		counts[n] = 0
	}
	base := doc{"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "command": "agent", "mode": "agent", "subcommand": verb, "operation_id": id,
		"plan_sha256": "", "phase": "failed", "goal_status": "unknown", "goal_satisfied": false, "modified": false, "mutation_started": false, "counts": counts}
	fail := func(code, goal, reason, next string, retry bool) (any, int) {
		base["goal_status"] = goal
		base["blockers"] = []doc{{"blocker_code": code, "severity": "error", "scope": "operation", "retryable": retry, "message": reason, "remediation": next}}
		return base, agentExit(goal)
	}
	root := opt(o, "operation_home")
	if root == "" {
		root = opt(o, "codex_home")
	}
	if root == "" {
		root = os.Getenv("CODEX_HOME")
	}
	if root == "" {
		home, e := os.UserHomeDir()
		if e == nil {
			root = filepath.Join(home, ".codex")
		}
	}
	var supplied doc
	if path := opt(o, "plan"); path != "" {
		var e error
		supplied, e = ReadPlan(path)
		if e != nil || supplied["operation_id"] != id {
			return fail("operation_plan_invalid", "unknown", "The supplied plan ID or hash could not be verified.", "Review the original operation plan.", false)
		}
	}
	j, e := LookupBatch(root, id)
	rootLocked := errors.Is(e, errRecoveryLock)
	if rootLocked {
		j, e = contendedJournal(root, id)
	}
	child := func(d doc) bool {
		return d != nil && has(text(d["schema_version"]), "larj.child-operation-plan.v1", "larj.child-operation-plan.v2")
	}
	if child(supplied) || child(j.Plan) {
		p := supplied
		if p == nil {
			p = j.Plan
		}
		base["plan_sha256"] = p["plan_sha256"]
		base["plan_schema_version"] = p["schema_version"]
		base["phase"] = "preflight"
		return fail("incompatible_operation_surface", "blocked", "The supplied plan is a top-level child-operation plan; legacy agent status/verify cannot operate on child batches.", "Use operation status/verify with the top-level plan passed by --plan.", false)
	}
	if e != nil {
		code := "operation_store_unverified"
		if errors.Is(e, os.ErrNotExist) {
			code = "operation_not_found"
		}
		return fail(code, "unknown", e.Error(), "Use the original operation ID and its physical home.", false)
	}
	if j.Plan != nil {
		base["plan_sha256"] = j.Plan["plan_sha256"]
	} else if j.Receipt != nil {
		base["plan_sha256"] = j.Receipt["plan_sha256"]
	}
	for _, d := range []doc{j.State, j.Result, j.Receipt} {
		if d["modified"] == true {
			base["modified"] = true
		}
		if d["mutation_started"] == true {
			base["mutation_started"] = true
		}
	}
	for _, ev := range j.Events {
		if ev["event"] == "mutation_started" {
			base["mutation_started"] = true
		}
		if ev["event"] == "mutation_observed" && ev["modified"] == true {
			base["modified"] = true
			base["mutation_started"] = true
		}
	}
	if supplied != nil && supplied["plan_sha256"] != base["plan_sha256"] && supplied["plan_sha256"] != j.Receipt["plan_sha256"] {
		return fail("plan_sha256_mismatch", "unknown", "The saved journal and supplied plan disagree.", "Review the original operation plan.", false)
	}
	if rootLocked || j.Locked {
		base["phase"] = "recovery_required"
		if verb == "verify" {
			return fail("verification_failed", "unknown", "Verification requires the owning writer to release the operation.", "Retry verification with the same operation ID.", true)
		}
		if rootLocked {
			return fail("mutation_root_locked", "unknown", "Another process owns the mutation root: "+root, "Wait for the active root operation and retry status.", true)
		}
		return fail("operation_locked", "unknown", "An operation lock is present.", "Wait for apply/verify to finish and retain the existing lock.", true)
	}
	if j.Receipt != nil {
		return receiptResult(j.Receipt, verb), agentExit(text(j.Receipt["goal_status"]))
	}
	if verb == "status" && j.Result != nil {
		d := copyDoc(j.Result)
		d["source_subcommand"] = d["subcommand"]
		d["subcommand"] = verb
		d["modified"] = base["modified"]
		d["mutation_started"] = base["mutation_started"]
		return d, agentExit(text(d["goal_status"]))
	}
	if j.State != nil {
		base["phase"] = j.State["phase"]
		base["state"] = j.State
	}
	if verb == "status" && j.State != nil {
		goal := text(j.State["goal_status"])
		if goal == "" {
			goal = "unknown"
		}
		return fail("operation_incomplete", goal, "Operation has no terminal result.", "Run agent verify before considering any new mutation.", true)
	}
	base["phase"] = "recovery_required"
	return fail("physical_verification_unavailable", "unknown", "Fresh verification is unavailable for this native adapter.", "Retain the original evidence and resume verification with the owning adapter.", true)
}
