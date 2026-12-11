package native

import (
	"errors"
	"path/filepath"
	"strings"
)

func nativeOptions(o options, extra string) error {
	allowed := map[string]bool{}
	for _, k := range strings.Fields("json format platform codex_home appdata " + extra) {
		allowed[k] = true
	}
	for k, v := range o {
		if len(v) > 0 && !allowed[k] {
			return errors.New("native operation cannot establish the requested scope for --" + strings.ReplaceAll(k, "_", "-"))
		}
	}
	return nil
}
func blocked(command, kind, message string) (any, int) {
	return doc{"command": command, "status": "blocked", "goal_status": "blocked", "modified": false, "mutation_started": false, "error": kind, "message": message}, 1
}

// Cleanup proposals for anomaly-specific native operations are kept separate
// from manual deletion. A manual approval cannot authorize quarantine,
// index repair, a relation repair, or a purge of all future anomalies.
func cleanup(command string, c *catalog, o options) (any, int) {
	if e := nativeOptions(o, "thread_id action_id clients_closed yes plan_fingerprint codex_bin timeout"); e != nil {
		return blocked(command, "unsupported_native_scope", e.Error())
	}
	if e := protection(c, o); e != nil {
		return blocked(command, "native_scope_unverified", e.Error())
	}
	if command == "purge" && (val(o, "yes") != "true" || val(o, "clients_closed") != "true") {
		return blocked(command, "confirmation_required", "Purge requires --yes and --clients-closed.")
	}
	scanReport, rc := scan(c, o)
	findings := scanReport["findings"].([]doc)
	if rc != 0 {
		return doc{"command": command, "status": "blocked", "goal_status": "blocked", "scan_complete": false, "modified": false, "mutation_started": false, "errors": scanReport["errors"]}, 1
	}
	if len(findings) > 0 {
		observations := []doc{}
		storageID := "storage-" + sha([]byte(c.root))[:16]
		for _, f := range findings {
			observations = append(observations, doc{"target": doc{"storage_id": storageID, "thread_id": f["thread_id"]}, "platform": "native", "finding_type": f["details"].(doc)["finding_type"], "reason": f["reason"], "details": f["details"]})
		}
		r := doc{"command": command, "status": "blocked", "goal_status": "blocked", "confirmation_required": false, "scan_complete": true, "storages": []doc{{"storage_id": storageID, "path": c.root, "label": filepath.Base(c.root) + " data directory"}}, "conversations": scanReport["conversations"], "observation_count": len(observations), "observations": observations, "action_count": 0, "actions": []doc{}, "selected_action_ids": []string{}, "modified": false, "mutation_started": false, "blockers": []doc{{"blocker_code": "native_anomaly_writer_unavailable", "message": "Anomaly-specific deletion, quarantine and relation repair require their own approved plan."}}}
		if result, code, handled := applyIndexedFindings(command, c, o, findings, r); handled {
			return result, code
		}
		if command == "clean" && val(o, "yes") != "true" {
			return r, 2
		}
		return r, 1
	}
	if len(o["action_id"]) > 0 {
		return blocked(command, "action_not_found", "The native scan did not produce the selected action.")
	}
	// Filtered no-ops must never appear as globally complete when the caller
	// has selected a record which is not in the catalog.
	if len(o["thread_id"]) > 0 {
		if _, e := resolveSelections(c, o); e != nil {
			return blocked(command, "selection_unverified", e.Error())
		}
	}
	empty := []doc{}
	plan := hash(doc{"storages": empty, "conversations": empty, "actions": empty, "errors": empty})
	if x := val(o, "plan_fingerprint"); x != "" && x != plan {
		return blocked(command, "fingerprint_mismatch", "The clean plan changed after approval.")
	}
	if command == "purge" {
		counts := doc{}
		for _, key := range strings.Fields("finding_count issue_group_count root_action_count affected_thread_count artifact_count blocked_group_count legacy_residual_line_count legacy_residual_unique_thread_count") {
			counts[key] = 0
		}
		return doc{"command": command, "status": "completed", "goal_status": "complete", "goal_satisfied": true, "modified": false, "batch_count": 0, "executed_action_count": 0, "remaining_blocked_or_unavailable_action_count": 0, "remaining_problem_count": 0, "counts": counts, "blockers": empty, "remaining_plan_fingerprint": plan, "batches": empty}, 0
	}
	return doc{"command": "clean", "confirmation_required": false, "storage_count": 0, "conversation_count": 0, "observation_count": 0, "action_count": 0, "storages": empty, "conversations": empty, "observations": empty, "actions": empty, "action_conversation_views": empty, "planned_actions": empty, "errors": empty, "scan_complete": true, "plan_fingerprint": plan, "selected_action_ids": []string{}}, 0
}
