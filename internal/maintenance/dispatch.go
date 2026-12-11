package maintenance

import (
	"errors"
	"os"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func receipt(j legacy.BatchJournal) (object, error) {
	r := j.Receipt
	id := value(r["operation_id"])
	items := maps(r["action_statuses"])
	if len(items) != 1 || items[0]["action_id"] != mutationKind+":"+id {
		return nil, errors.New("maintenance_receipt_binding_invalid")
	}
	aids := []string{value(items[0]["action_id"])}
	verified := []string{}
	if items[0]["status"] == "verified" {
		verified = aids
	}
	o := object{"schema_version": "lam.maintenance-result.v1", "command": "maintenance", "receipt_schema_version": r["schema_version"], "document_type": "operation_result", "subcommand": r["source_subcommand"], "phase": r["phase"], "operation_id": id, "plan_sha256": r["plan_sha256"], "goal_status": r["goal_status"], "goal_satisfied": r["goal_status"] == "complete", "modified": r["modified"], "mutation_started": r["mutation_started"], "blockers": r["blockers"], "counts": r["counts"], "action_ids": aids, "verified_action_ids": verified, "verification": object{"all_satisfied": r["exact_goal_satisfied"], "verified_action_ids": verified}, "final_scope_verification": object{"all_satisfied": r["full_scope_satisfied"], "scan_complete": r["full_scope_scan_complete"]}, "compacted": true, "completed_at": r["completed_at"], "receipt_expires_at": r["receipt_expires_at"], "receipt_sha256": r["receipt_sha256"], "verification_basis": "retained_completion_receipt"}
	if j.Locked {
		o["goal_status"] = "unknown"
		o["goal_satisfied"] = false
		o["phase"] = "recovery_required"
		o["blockers"] = []object{{"blocker_code": "maintenance_apply_lock_present"}}
		counts := object{}
		for k, v := range mapValue(r["counts"]) {
			counts[k] = v
		}
		counts["residual_file_count"] = nil
		o["counts"] = counts
		o["verification"] = object{"all_satisfied": false}
		o["final_scope_verification"] = object{"all_satisfied": false}
	}
	return o, nil
}
func query(verb string, opts map[string][]string) (object, error) {
	j, e := loadJournal(opts)
	if e != nil {
		return nil, e
	}
	if j.Receipt != nil {
		return receipt(j)
	}
	o, e := bound(j.Plan)
	if e != nil {
		return nil, e
	}
	if j.Locked {
		if o.hasBundleGroup() && j.DirectoryClockChanged(o.action, o.scope["approved_directory_metadata"]) {
			j.State["modified"] = true
		}
		pending := o.pending(j.State, "maintenance_apply_lock_present")
		if o.hasBundleGroup() {
			pending["bundle_commit_observed"] = j.MutationObserved(o.action)
		}
		return pending, nil
	}
	if verb == "status" {
		if j.Result != nil {
			return public(j.Result), nil
		}
		why := "maintenance_not_applied"
		if j.State["mutation_started"] == true {
			why = "maintenance_recovery_required"
		}
		return o.pending(j.State, why), nil
	}
	r, e := legacy.VerifyBatch(o.root, o.doc, func(j legacy.BatchJournal) (legacy.BatchResult, error) {
		remaining, e := o.remaining()
		modified := j.State["modified"] == true
		delta := mapValue(j.Result["counts"])["observed_volume_free_delta_bytes"]
		if e != nil {
			goal := "blocked"
			if j.State["mutation_started"] == true {
				goal = "unknown"
			}
			return o.outcome(nil, delta, goal, opError(e), modified), nil
		}
		if len(remaining) > 0 {
			goal := "blocked"
			if j.State["mutation_started"] == true {
				goal = "completed_with_residuals"
			}
			return o.outcome(remaining, delta, goal, "maintenance_frozen_residuals_replan_required", modified), nil
		}
		if o.hasBundleGroup() && !j.MutationObserved(o.action) {
			return o.outcome(remaining, delta, "unknown", "bundle_commit_unverified", modified), nil
		}
		return o.outcome(remaining, delta, "complete", "", modified), nil
	})
	if e != nil {
		return nil, e
	}
	if r["schema_version"] == "larj.agent-receipt.v1" {
		return receipt(legacy.BatchJournal{Receipt: r})
	}
	return public(r), nil
}
func (o *operation) execute(mark legacy.Checkpoint) (legacy.BatchResult, error) {
	if o.client == "workbuddy" {
		return o.executeWithCensus(mark, workBuddyClosed)
	}
	return o.executeWithCensus(mark, t3MaintenanceClosed)
}

func (o *operation) executeWithCensus(mark legacy.Checkpoint, closed func(string) error) (legacy.BatchResult, error) {
	return o.executeHeld(mark, closed, newLeases())
}

func (o *operation) executeHeld(mark legacy.Checkpoint, closed func(string) error, held *leases) (legacy.BatchResult, error) {
	defer held.close()
	if o.evidence["bundle_evidence"] != nil {
		return o.executeBundle(mark)
	}
	modified, started := false, false
	fail := func(e error) (legacy.BatchResult, error) {
		goal := "blocked"
		if started {
			goal = "unknown"
		}
		return o.outcome(nil, nil, goal, opError(e), modified), nil
	}
	if e := o.checkDependencies(); e != nil {
		return fail(e)
	}
	census := o.client == "t3code" || o.client == "workbuddy"
	if census {
		if e := closed(o.root); e != nil {
			return fail(e)
		}
	}
	opts := map[string][]string{"exclude_path": stringValues(o.scope["excluded_paths"]), "discard_diagnostic": stringValues(o.scope["discard_diagnostics"]), "consumer_root": stringValues(o.scope["consumer_roots"])}
	if o.evidence["runtime_evidence"] != nil {
		if o.evidence["runtime_review_source"] == nil {
			return fail(errors.New("maintenance_runtime_review_source_unavailable"))
		}
		opts["runtime_review"] = []string{reviewedSourcePath(o.evidence)}
	}
	frozen, e := frozenProfile(profile{o.client, o.root, ""}, stringValues(o.scope["categories"]), o.cutoff, opts)
	if e != nil {
		return fail(e)
	}
	if !eq(frozen.report, o.evidence) {
		return fail(errors.New("maintenance_plan_drift"))
	}
	var releaseRuntime func()
	if o.evidence["runtime_evidence"] != nil {
		releaseRuntime, e = o.holdReviewedHelpers()
		if e != nil {
			return fail(e)
		}
		defer releaseRuntime()
	}
	group := o.client == "workbuddy" && o.evidence["approved_directory_metadata"] != nil
	if group {
		if e = held.prepareCrashQueue(o); e != nil {
			return fail(e)
		}
	}
	for _, f := range o.deps {
		if e = held.acquire(o.root, f, false); e != nil {
			return fail(e)
		}
	}
	for _, f := range o.files {
		if e = held.acquire(o.root, f, true); e != nil {
			return fail(e)
		}
	}
	// Parent handles prevent replacement. Compare the namespace after all
	// files are pinned, including empty subdirectories and extra members.
	for _, c := range o.changes {
		for _, d := range maps(mapValue(c["evidence"])["directories"]) {
			rel := value(d["path"])
			path, e := checked(o.root, rel)
			if e != nil {
				return fail(e)
			}
			_, id, e := plain(path)
			if e != nil || !eq(jsonID(id), d["identity"]) {
				return fail(errors.New("maintenance_directory_changed"))
			}
			entries, e := names(o.root, rel)
			if e != nil || !eq(entries, d["entries"]) {
				return fail(errors.New("maintenance_directory_changed"))
			}
		}
	}
	for _, rel := range stringValues(o.evidence["absent_paths"]) {
		p, e := checked(o.root, rel)
		if e != nil {
			return fail(e)
		}
		_, e = os.Lstat(p)
		if !errors.Is(e, os.ErrNotExist) {
			return fail(errors.New("maintenance_previously_absent_sidecar_appeared"))
		}
	}
	if census {
		if e := closed(o.root); e != nil {
			return fail(e)
		}
	}
	if r := mapValue(o.evidence["runtime_evidence"]); r != nil {
		if e := checkHelperContainers(o.root, maps(r["containers"]), nil); e != nil {
			return fail(e)
		}
	}
	before, ok := freeBytes(o.root)
	if len(o.files) > 0 {
		if e = mark(o.action, "mutation_started", false); e != nil {
			return fail(e)
		}
		started = true
		// All removals in a cursor operation have been staged. Its
		// mutation_observed checkpoint commits the files and journal.
		if group {
			if e = mark(o.action, "mutation_observed", true); e != nil {
				return fail(e)
			}
			modified = true
		}
		for _, f := range o.files {
			if e = held.dispose(f); e != nil {
				return fail(e)
			}
			if !modified {
				modified = true
				if e = mark(o.action, "mutation_observed", true); e != nil {
					return fail(e)
				}
			}
		}
	}
	if e = held.close(); e != nil {
		return fail(e)
	}
	if releaseRuntime != nil {
		releaseRuntime()
	}
	var delta any
	if after, measured := freeBytes(o.root); ok && measured {
		delta = after - before
	}
	remaining, e := o.remaining()
	if e != nil {
		return fail(e)
	}
	if len(remaining) > 0 {
		return fail(errors.New("maintenance_frozen_artifacts_reappeared"))
	}
	if e = mark(o.action, "verified", modified); e != nil {
		return fail(e)
	}
	return o.outcome(remaining, delta, "complete", "", modified), nil
}

func apply(opts map[string][]string) (object, error) {
	j, e := loadJournal(opts)
	if e != nil {
		return nil, e
	}
	approved := last(opts, "plan_sha256")
	if j.Receipt != nil {
		if j.Receipt["plan_sha256"] != approved {
			return nil, errors.New("maintenance_approved_hash_required")
		}
		return receipt(j)
	}
	if approved != value(j.Plan["plan_sha256"]) {
		return nil, errors.New("maintenance_approved_hash_required")
	}
	if last(opts, "clients_closed") != "true" {
		return nil, errors.New("maintenance_clients_closed_ack_required")
	}
	if !isWindows {
		return nil, errors.New("maintenance_windows_exclusion_required")
	}
	imp, e := implementation()
	if e != nil || !eq(j.Plan["implementation"], imp) {
		return nil, errors.New("maintenance_implementation_changed_replan")
	}
	if j.State["goal_status"] == "complete" {
		return query("verify", opts)
	}
	if j.State["mutation_started"] == true {
		return query("status", opts)
	}
	o, e := bound(j.Plan)
	if e != nil {
		return nil, e
	}
	var r object
	if o.client == "workbuddy" && o.evidence["approved_directory_metadata"] != nil {
		r, e = o.executeCrashGroup(workBuddyClosed)
	} else if o.hasBundleGroup() {
		r, e = o.executeBundleGroup(o.bundleClosed)
	} else {
		r, e = legacy.ExecuteBatch(o.root, o.doc, o.execute)
	}
	if e != nil {
		return nil, e
	}
	if r["schema_version"] == "larj.agent-receipt.v1" {
		return receipt(legacy.BatchJournal{Receipt: r})
	}
	return public(r), nil
}
func operationCommand(verb string, opts map[string][]string) (any, int) {
	var result object
	var e error
	uncertain := false
	switch verb {
	case "plan", "run":
		if verb == "run" && last(opts, "clients_closed") != "true" {
			return blocked("maintenance_clients_closed_ack_required", false)
		}
		result, e = plan(opts)
		if e == nil && verb == "run" {
			opts = map[string][]string{"plan": {value(result["plan_path"])}, "plan_sha256": {value(result["plan_sha256"])}, "clients_closed": {"true"}}
			uncertain = true
			result, e = apply(opts)
		}
	case "apply":
		uncertain = true
		result, e = apply(opts)
	case "status", "verify":
		uncertain = true
		result, e = query(verb, opts)
	default:
		return blocked("maintenance_command_invalid", false)
	}
	if e != nil {
		var r any
		var code int
		r, code = blocked(opError(e), uncertain)
		if uncertain && last(opts, "plan") != "" {
			if j, err := loadJournal(opts); err == nil && j.State != nil {
				out := r.(object)
				out["mutation_started"] = j.State["mutation_started"]
				out["modified"] = j.State["modified"]
				if j.State["mutation_started"] == false {
					out["goal_status"] = "blocked"
				}
			}
		}
		return r, code
	}
	code := 0
	if contains([]string{"unknown", "blocked", "completed_with_residuals"}, value(result["goal_status"])) {
		code = 3
	}
	return result, code
}
