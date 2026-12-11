package connection

import (
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func paseoReason(e error) string {
	if e != nil && strings.HasPrefix(e.Error(), "paseo_") {
		return e.Error()
	}
	return "paseo_operation_evidence_unavailable"
}
func paseoBlock(e error) doc {
	return doc{"blocker_code": paseoReason(e), "scope": "operation", "severity": "error", "retryable": true}
}
func paseoResult(cmd, verb, id, goal string, modified, started bool, e error) doc {
	blocks := []doc{}
	if e != nil {
		blocks = append(blocks, paseoBlock(e))
	}
	return doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": cmd, "subcommand": verb, "operation_id": id, "goal_status": goal, "goal_satisfied": goal == "complete", "modified": modified, "mutation_started": started, "blockers": blocks}
}
func paseoBatchFacts(j legacy.BatchJournal) (bool, bool) {
	mod, start := false, false
	for _, d := range []doc{j.State, j.Result, j.Receipt} {
		mod = mod || d["modified"] == true
		start = start || d["mutation_started"] == true
	}
	for _, ev := range j.Events {
		start = start || ev["event"] == "mutation_started"
		mod = mod || ev["event"] == "mutation_observed" && ev["modified"] == true
	}
	return mod, start
}
func (a *paseoApproved) public(cmd, verb, goal string, mod, start bool, e error) doc {
	v := paseoResult(cmd, verb, a.id, goal, mod, start, e)
	for _, k := range []string{"scope", "plan_sha256", "plan_path", "counts"} {
		v[k] = a.parent[k]
	}
	return v
}
func (a *paseoApproved) registryAbsent() bool {
	id, e := dirID(a.root)
	if e != nil || !equalJSON(id, a.ev["root_identity"]) {
		return false
	}
	s, e := readID(a.root, "server-id", serverID)
	if e != nil || s != a.ev["server_id"] {
		return false
	}
	r, e := paseoRow(a.root, str(a.ev["agent_id"]))
	return e == nil && r == nil && hostfs.NewProbe().Inspect(filepath.Join(a.root, filepath.FromSlash(str(a.ev["record_path"]))), "Paseo registry", "").Status == "missing"
}
func (a *paseoApproved) outcome(e error, started, modified bool) legacy.BatchResult {
	if e == nil {
		return legacy.BatchResult{Goal: "complete", ScanComplete: true, Modified: modified, Verified: []string{a.aid}}
	}
	goal := "blocked"
	if started {
		goal = "unknown"
	}
	return legacy.BatchResult{Goal: goal, Modified: modified, Blockers: []doc{paseoBlock(e)}}
}

// A v1 receipt can still be settled by its original profile, daemon, full
// UUID, provider and registry path. It does not authorize a fresh request on
// a file generation its approval never observed.
const paseoNoConditional = "paseo_daemon_conditional_delete_unavailable"

func (a *paseoApproved) heldWrite() error {
	if a.ev["schema_version"] == paseoEvidence {
		return code("paseo_registry_file_identity_missing")
	}
	if e := paseoPresent(a.ev); e != nil {
		return e
	}
	return code(paseoNoConditional)
}
func (a *paseoApproved) queryOrApply(cmd, verb string, o map[string][]string, timeout int) (doc, int) {
	if e := boundPaseoOptions(a, o, verb); e != nil {
		return a.public(cmd, verb, "blocked", false, false, e), 3
	}
	j, e := legacy.LookupBatch(a.root, a.childID)
	missing := errors.Is(e, fs.ErrNotExist)
	if e != nil && !missing {
		m, s, _ := legacy.InterruptedFacts(a.root, a.childID, a.childHash)
		mm, ss := legacy.ContendedBatchFacts(a.root, a.childID, a.childHash)
		return a.public(cmd, verb, "unknown", m || mm, s || ss, code("paseo_journal_unavailable")), 1
	}
	mod, start := paseoBatchFacts(j)
	if !missing {
		owner := j.Plan
		if owner == nil {
			owner = j.Receipt
		}
		if owner["plan_sha256"] != a.childHash {
			return a.public(cmd, verb, "unknown", false, false, code("paseo_journal_approval_mismatch")), 1
		}
	}
	if j.Locked {
		if start && !mod && a.registryAbsent() {
			mod = true
		}
		return a.public(cmd, verb, "unknown", mod, start, code("paseo_apply_lock_present")), 1
	}
	if j.Receipt != nil {
		goal := str(j.Receipt["goal_status"])
		var err error
		if verb == "verify" || verb == "apply" && goal == "complete" {
			err = legacy.WithApprovedReceipt(a.root, a.childID, a.childHash, func() error {
				if !start {
					return code("paseo_no_durable_attempt")
				}
				return paseoAbsent(a.ev, timeout)
			})
			if err != nil {
				goal = "unknown"
			} else {
				goal = "complete"
			}
		}
		v := a.public(cmd, verb, goal, mod, start, err)
		v["retained_completion_receipt"] = true
		v["receipt_sha256"] = j.Receipt["receipt_sha256"]
		if goal == "complete" {
			return v, 0
		}
		return v, 1
	}
	// Some completed Python batches publish state and events without result.json.
	// Only a finished, satisfied state attests historical success in that form.
	historicalGoal := str(j.Result["goal_status"])
	if historicalGoal == "" && j.State["phase"] == "finished" && j.State["goal_status"] == "complete" && j.State["goal_satisfied"] == true && start {
		historicalGoal = "complete"
	}
	if verb == "status" {
		goal := "ready"
		if a.parent["goal_status"] == "blocked" {
			goal = "blocked"
		}
		if historicalGoal != "" {
			goal = historicalGoal
		} else if start {
			goal = "unknown"
		}
		v := a.public(cmd, verb, goal, mod, start, nil)
		if goal == "blocked" {
			v["blockers"] = a.parent["blockers"]
		}
		if j.Result != nil {
			v["blockers"] = j.Result["blockers"]
		}
		if goal == "complete" || goal == "ready" {
			return v, 0
		}
		return v, 1
	}
	if verb == "apply" && !start {
		return a.public(cmd, verb, "blocked", mod, false, a.heldWrite()), 3
	}
	if !start {
		if a.parent["goal_status"] == "blocked" {
			return a.public(cmd, verb, "blocked", mod, false, a.heldWrite()), 1
		}
		return a.public(cmd, verb, "unknown", mod, false, code("paseo_no_durable_attempt")), 1
	}
	if verb == "apply" && historicalGoal != "complete" {
		return a.public(cmd, verb, "unknown", mod, true, code("paseo_verify_original_operation")), 1
	}
	// Re-applying a historical success performs a cold read. A restored
	// same UUID or a disconnected daemon cannot be reported as complete.
	result, e := legacy.VerifyBatch(a.root, a.child, func(fresh legacy.BatchJournal) (legacy.BatchResult, error) {
		changed, begun := paseoBatchFacts(fresh)
		if !begun {
			return a.outcome(code("paseo_no_durable_attempt"), false, changed), nil
		}
		err := paseoAbsent(a.ev, timeout)
		return a.outcome(err, true, changed || err == nil || a.registryAbsent()), nil
	})
	if e != nil {
		m, s, _ := legacy.InterruptedFacts(a.root, a.childID, a.childHash)
		mm, ss := legacy.ContendedBatchFacts(a.root, a.childID, a.childHash)
		return a.public(cmd, verb, "unknown", mod || m || mm, start || s || ss, code("paseo_journal_unavailable")), 1
	}
	goal := str(result["goal_status"])
	v := a.public(cmd, verb, goal, mod || result["modified"] == true, start || result["mutation_started"] == true, nil)
	for _, k := range []string{"blockers", "verification", "final_scope_verification"} {
		if f, ok := result[k]; ok {
			v[k] = f
		}
	}
	if goal == "complete" {
		return v, 0
	}
	return v, 1
}

// PaseoOperation recognizes the explicit bundled-daemon scope and its original
// v1 approval. Other providers continue through their own normal entry points.
func PaseoOperation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	cmd, verb, id := words[0], "", paseoOpArg(o, "operation_id")
	if cmd == "delete" {
		verb = paseoOpArg(o, "delete_action")
	} else if cmd == "operation" && len(words) == 2 {
		verb = words[1]
	} else {
		return nil, 0, false
	}
	flag := paseoOpArg(o, "paseo_only") == "true"
	fail := func(e error) (any, int, bool) { return paseoResult(cmd, verb, id, "blocked", false, false, e), 3, true }
	timeout := 30
	if raw := paseoOpArg(o, "timeout"); raw != "" {
		n, e := strconv.ParseFloat(raw, 64)
		if e != nil || math.IsNaN(n) || n <= 0 || n > float64((1<<63-1)/1e9) {
			if flag {
				return fail(code("paseo_timeout_invalid"))
			}
			return nil, 0, false
		}
		timeout = int(math.Ceil(n))
	}
	if cmd == "delete" && (verb == "plan" || verb == "run") {
		if !flag {
			return nil, 0, false
		}
		if e := checkPaseoOptions(o, verb); e != nil {
			return fail(e)
		}
		ids := o["record_id"]
		if paseoOpArg(o, "client") != "paseo" || len(ids) == 0 || verb == "plan" && len(ids) != 1 {
			return fail(code("paseo_full_uuid_required"))
		}
		seen := map[string]bool{}
		for _, v := range ids {
			if seen[v] || !uuid.MatchString(v) {
				return fail(code("paseo_full_uuid_required"))
			}
			seen[v] = true
		}
		if verb == "run" && paseoOpArg(o, "yes") != "true" {
			return fail(code("paseo_run_requires_yes"))
		}
		root, e := paseoProfile(paseoOpArg(o, "paseo_root"))
		if e != nil {
			return fail(e)
		}
		if s := paseoOpArg(o, "operation_home"); s != "" && !sameDir(s, root) {
			return fail(code("paseo_only_frozen_profile_mismatch"))
		}
		if verb == "run" {
			v, rc := runPaseoBatch(root, ids, o, timeout)
			return v, rc, true
		}
		p, e := makePaseoPlan(root, ids[0], id, paseoOpArg(o, "out"), timeout)
		if e != nil {
			return fail(e)
		}
		v := doc{}
		for k, f := range p {
			v[k] = f
		}
		v["command"] = "delete"
		v["subcommand"] = "plan"
		v["goal_satisfied"] = false
		return v, 1, true
	}
	if verb != "apply" && verb != "status" && verb != "verify" {
		return nil, 0, false
	}
	path, e := legacy.PlanLocation(id, paseoOpArg(o, "plan"))
	if e != nil {
		if flag {
			return fail(e)
		}
		return nil, 0, false
	}
	p, e := legacy.ReadPlan(path)
	if e != nil {
		if flag {
			return fail(e)
		}
		return nil, 0, false
	}
	if obj(p["scope"])["paseo_only"] != true {
		if flag {
			return fail(code("paseo_only_scope_mismatch"))
		}
		return nil, 0, false
	}
	if p["operation_id"] != id {
		return fail(code("paseo_operation_id_mismatch"))
	}
	// An exported immutable approval can be moved. Its child journal is
	// selected solely by the original operation and physical storage identity.
	if hostfs.Local(str(p["plan_path"])) == "" {
		return fail(code("paseo_plan_location_mismatch"))
	}
	a, e := paseoBind(p)
	if e != nil {
		return fail(e)
	}
	v, rc := a.queryOrApply(cmd, verb, o, timeout)
	return v, rc, true
}
