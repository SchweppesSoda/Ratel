package native

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func aggregateProof(s *aggregateSnapshot) doc {
	// The v1 action fingerprint stays comparable with Python. The compact
	// witness also covers full files, non-JSON neighbors and empty directories.
	live := s.liveSHA
	if s.treeSHA != "" {
		live = hash(doc{"inventory": live, "rollout_tree": s.treeSHA})
	}
	return doc{"directory": aggregateObject(s.owner), "index_file": aggregateObject(s.identity), "live_evidence_sha256": live, "database_sha256": s.databaseSHA, "frontend_roots_sha256": s.frontendRootsSHA}
}
func aggregateVerify(root string, p, a, proof, details doc, receiptProof string) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "unknown", Details: shallow(details)}
	r.Details["counts"] = p["counts"]
	r.Details["legacy_repair_proof"] = proof
	if proof == nil && receiptProof == "" {
		return r, errors.New("the original physical index and live-evidence witness are unavailable")
	}
	s, e := freezeAggregate(root)
	if e != nil {
		return r, e
	}
	if e = aggregateScope(preparedSnapshot(root), options{}); e != nil {
		return r, e
	}
	current := aggregateProof(s)
	if s.originalSHA != aggObject(a["impact"])["legacy_expected_sha256"] || len(s.removed) != 0 || (proof != nil && canonical(current) != canonical(proof)) || (receiptProof != "" && hash(current) != receiptProof) {
		return r, errors.New("the exact approved index stream, original physical file or independently observed native evidence has changed")
	}
	r.Goal = "complete"
	r.Verified = []string{str(a["action_id"])}
	r.ScanComplete = true
	return r, nil
}
func aggregateOperation(words []string, o options) (any, int, bool) {
	p, a, root, owned := aggregateQueryPlan(words, o)
	if !owned {
		return aggregateBareReceipt(words, o)
	}
	cmd, verb, id, h := words[0], words[1], str(p["operation_id"]), str(p["plan_sha256"])
	reject := func(code, msg string) (any, int, bool) { return agentIndexRejection(h, code, msg) }
	if verb == "apply" && cmd != "agent" {
		return nil, 0, false
	}
	if verb == "apply" && val(o, "authorized_plan_sha256") != h {
		return reject("authorization_hash_mismatch", "Pass the exact plan_sha256 after review.")
	}
	if e := aggregateBound(p, a, root); e != nil {
		return reject("legacy_index_scope_changed", "The original approval must cover only one physical aggregate index.")
	}
	if q := val(o, "operation_id"); q != "" && q != id {
		return reject("plan_binding_changed", "The operation ID differs from the approved plan.")
	}
	for _, hint := range []string{val(o, "codex_home"), val(o, "operation_home")} {
		if hint != "" && legacy.PathSpelling(hint) != legacy.PathSpelling(root) {
			return reject("legacy_index_scope_changed", "The requested native root differs from the original approval.")
		}
	}
	allowed := "plan operation_id operation_home verify_timeout"
	if verb == "apply" {
		allowed += " authorized_plan_sha256 clients_closed timeout"
	}
	if e := nativeOptions(o, allowed); e != nil {
		return reject("unsupported_native_scope", e.Error())
	}
	if len(o["appdata"]) > 0 || len(o["platform"]) > 0 && (len(o["platform"]) != 1 || val(o, "platform") != "native") {
		return reject("unsupported_native_scope", "The supplied protection locations differ from the approved native scan.")
	}
	if verb == "apply" && val(o, "clients_closed") != "true" {
		return reject("clients_closed_ack_required", "Confirm closure with --clients-closed.")
	}
	path := val(o, "plan")
	if path == "" {
		path, _ = legacy.BatchPlanLocation(root, id)
	}
	present, e := legacy.LookupBatch(root, id)
	modified, started := false, false
	uncertain := func(err error) (any, int, bool) {
		r := doc{"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "mode": "agent", "command": cmd, "subcommand": verb, "operation_id": id, "plan_sha256": h, "phase": "recovery_required", "goal_status": "unknown", "goal_satisfied": false, "modified": modified, "mutation_started": started, "blockers": []doc{{"blocker_code": "legacy_index_verification_unavailable", "scope": "operation", "remediation": err.Error()}}}
		if present.Locked && present.Plan["plan_sha256"] == h && p["approved_directory_metadata"] != nil {
			r["index_commit_observed"] = present.MutationObserved(str(a["action_id"]))
		}
		return r, 1, true
	}
	wrap := func(d doc) (any, int, bool) {
		v := shallow(d)
		v["command"], v["subcommand"], v["plan_path"] = cmd, verb, path
		if v["goal_status"] == "complete" {
			return v, 0, true
		}
		if v["goal_status"] == "blocked" && cmd == "agent" {
			return v, 3, true
		}
		return v, 1, true
	}
	if e != nil && !(errors.Is(e, os.ErrNotExist) && verb == "apply") {
		modified, started = legacy.ContendedBatchFacts(root, id, h)
		m, s, _ := legacy.InterruptedFacts(root, id, h)
		modified, started = modified || m, started || s
		return uncertain(e)
	}
	query := verb
	if e == nil {
		bound := present.Plan
		if bound == nil {
			bound = present.Receipt
		}
		if bound["plan_sha256"] != h {
			return reject("plan_binding_changed", "The root's accepted journal carries another approval.")
		}
		for _, d := range []doc{present.State, present.Result, present.Receipt} {
			started = started || d["mutation_started"] == true
			modified = modified || d["modified"] == true
		}
		if present.Locked {
			modified = modified || present.DirectoryClockChanged(str(a["action_id"]), p["approved_directory_metadata"])
			m, s, _ := legacy.InterruptedFacts(root, id, h)
			modified, started = modified || m, started || s
			return uncertain(errors.New("original apply.lock is retained; previously dispatched actions cannot be repeated"))
		}
		if verb == "apply" && (started || modified || present.Receipt != nil) {
			query = "status"
			if present.Receipt["goal_status"] == "complete" || present.Result["goal_status"] == "complete" {
				query = "verify"
			}
		}
	}
	if query == "status" {
		for _, d := range []doc{present.Receipt, present.Result, present.State} {
			if d != nil {
				v := shallow(d)
				v["modified"], v["mutation_started"] = modified, started
				return wrap(v)
			}
		}
		return uncertain(errors.New("original journal state is unavailable"))
	}
	if query == "verify" {
		proof := aggObject(p["native_legacy_repair"])
		if present.Receipt != nil {
			if !started || !modified || present.Receipt["goal_status"] != "complete" {
				return uncertain(errors.New("no confirmed mutation attempt in the terminal receipt"))
			}
			e = legacy.WithApprovedReceipt(root, id, str(p["plan_sha256"]), present.Receipt, func() error {
				_, e := aggregateVerify(root, p, a, proof, nil, str(present.Receipt["legacy_index_evidence_sha256"]))
				return e
			})
			if e != nil {
				return uncertain(e)
			}
			d := shallow(present.Receipt)
			d["fresh_native_verification"] = true
			return wrap(d)
		}
		d, err := legacy.VerifyBatch(root, p, func(j legacy.BatchJournal) (legacy.BatchResult, error) {
			previous := doc{"counts": p["counts"]}
			for _, k := range []string{"execution_result", "legacy_repair_proof"} {
				if v := j.Result[k]; v != nil {
					previous[k] = v
				}
			}
			if proof == nil {
				proof = aggObject(previous["legacy_repair_proof"])
			}
			if repair := aggObject(aggObject(previous["execution_result"])["repair"]); repair != nil && repair["temporary_backup_retained"] != false {
				return legacy.BatchResult{Goal: "unknown", Details: previous}, errors.New("the journal has not confirmed disposal of the original protected temporary rollback material")
			}
			if j.State["mutation_started"] != true || j.State["modified"] != true {
				return legacy.BatchResult{Goal: "unknown", Details: previous}, errors.New("no durable observed original legacy-index change")
			}
			if p["approved_directory_metadata"] != nil && !j.MutationObserved(str(a["action_id"])) {
				return legacy.BatchResult{Goal: "unknown", Details: previous}, errors.New("rollout directory metadata does not confirm an index commit")
			}
			return aggregateVerify(root, p, a, proof, previous, "")
		})
		if err != nil {
			return uncertain(err)
		}
		return wrap(d)
	}
	if e := desktopClosure(); e != nil {
		return reject("legacy_writer_closure_unqualified", e.Error())
	}
	initial, e := freezeAggregate(root)
	if e != nil {
		return reject("legacy_index_snapshot_changed", e.Error())
	}
	if e = aggregateBefore(initial, p, a); e != nil {
		return reject("legacy_index_snapshot_changed", e.Error())
	}
	if e = aggregateScope(preparedSnapshot(root), options{}); e != nil {
		return reject("legacy_index_scope_changed", e.Error())
	}
	if e = aggregateWritable(root, initial.trees); e != nil {
		return reject("legacy_index_native_membership_unqualified", e.Error())
	}
	out, e := executeAggregate(initial, p, a)
	if e != nil {
		modified, started = legacy.ContendedBatchFacts(root, id, h)
		m, s, _ := legacy.InterruptedFacts(root, id, h)
		modified, started = modified || m, started || s
		return uncertain(fmt.Errorf("original legacy-index journal at %s: %w", filepath.Dir(path), e))
	}
	return wrap(out)
}
