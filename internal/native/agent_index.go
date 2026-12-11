package native

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const agentIndexPurpose = "agent_purge_index_missing_rollout"

var noAgentIndexFindings = errors.New("the approved native anomalies are absent")

func bindAgentIndexActions(p *manualPlan) error {
	if p.proof == nil {
		return errors.New("the native agent plan requires a bound executable")
	}
	for _, a := range p.approvals {
		id := str(a["thread_id"])
		aid := cleanActionID(p.proof.root, id)
		a["action_id"] = aid
		p.proof.selectedActions[id] = aid
	}
	slices.SortFunc(p.approvals, func(a, b doc) int { return strings.Compare(str(a["action_id"]), str(b["action_id"])) })
	for i, a := range p.approvals {
		p.ids[i] = str(a["thread_id"])
	}
	return nil
}

func agentIndexMetadata(plan doc, p manualPlan) {
	n := len(p.ids)
	counts := zeroCounts()
	for _, key := range []string{"finding_count", "issue_group_count", "root_action_count", "affected_thread_count", "artifact_count"} {
		counts[key] = n
	}
	plan["counts"] = counts
	plan["authorization"].(doc)["mutation_kind"] = "delete_conversation"
	plan["scan"] = doc{"scan_complete": true, "cleanup_plan_fingerprint": p.fingerprint, "errors": []doc{}}
	plan["scan_options"] = doc{"platforms": []string{"native"}, "codex_home": p.proof.root, "codex_bin": p.proof.runtime}
}

// Rebuild from the entire original store. An approval never expands when a new
// anomaly appears. Healthy records are part of the immutable survivor digest.
func scopedAgentIndex(c *catalog, o options) (manualPlan, error) {
	var empty manualPlan
	if len(c.failures) != 0 || !c.hasDB {
		return empty, errors.New("the original native index and complete catalog are required")
	}
	if e := protection(c, o); e != nil {
		return empty, e
	}
	report, rc := scan(c, options{})
	if rc != 0 {
		return empty, errors.New("native anomaly scan is incomplete")
	}
	found := report["findings"].([]doc)
	ids := make([]string, 0, len(found))
	for _, f := range found {
		details, _ := f["details"].(doc)
		id := str(f["thread_id"])
		if details["finding_type"] != "index_missing_rollout" || missingIndexedRollout(c, id) != nil {
			return empty, errors.New("the full batch must contain only isolated native index rows whose rollout is absent")
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return empty, noAgentIndexFindings
	}
	slices.Sort(ids)
	if len(o["thread_id"]) != 0 {
		selected, e := resolveSelections(c, o)
		if e != nil || !slices.Equal(selected, ids) {
			return empty, errors.New("the requested selection does not cover exactly the original native anomaly batch")
		}
	}
	return indexedPlan(c, o, ids, agentIndexPurpose)
}

func newAgentIndex(c *catalog, o options) (any, int, bool) {
	if val(o, "codex_bin") == "" {
		return nil, 0, false
	}
	deny := func(code string, e error) (any, int, bool) {
		v, rc := blocked("agent", code, e.Error())
		return v, rc, true
	}
	if e := nativeOptions(o, "codex_bin operation out thread_id limit"); e != nil {
		return deny("unsupported_native_scope", e)
	}
	if op := val(o, "operation"); op != "" && op != "purge" {
		return deny("unsupported_native_scope", errors.New("native agent cleanup requires the purge operation"))
	}
	binary := hostfs.Local(val(o, "codex_bin"))
	if val(o, "codex_home") == "" || binary == "" {
		return deny("native_scope_unverified", errors.New("supply an explicit local Codex home and absolute Codex executable"))
	}
	root, e := legacy.PhysicalPath(c.root)
	if e != nil {
		return deny("native_scope_unverified", e)
	}
	// Omit frontend/metadata projections from the snapshot used to freeze native
	// row bytes. The protection check in scopedAgentIndex admits the scope.
	c = preparedSnapshot(root)
	if !c.hasDB && len(c.failures) == 0 && len(c.legacy) == 0 && len(c.rollouts) == 0 {
		return nil, 0, false
	}
	o = maps.Clone(o)
	o["codex_bin"] = []string{binary}
	p, e := scopedAgentIndex(c, o)
	if errors.Is(e, noAgentIndexFindings) {
		return nil, 0, false // Preserve the existing empty-plan contract.
	}
	if e != nil {
		return deny("native_agent_plan_unqualified", e)
	}
	d, e := frozenDocument(p)
	if e != nil {
		return deny("invalid_native_plan", e)
	}
	id := str(d["operation_id"])
	path, e := legacy.PlanLocation(id, val(o, "out"))
	if e != nil {
		return deny("plan_write_failed", e)
	}
	existing, readErr := legacy.ReadPlan(path)
	if !(val(o, "out") == "" && readErr == nil && existing["plan_sha256"] == d["plan_sha256"]) {
		if e := legacy.SavePlan(path, d); e != nil {
			return deny("plan_write_failed", e)
		}
	}
	actions := make([]string, 0, len(p.approvals))
	for _, a := range p.approvals {
		actions = append(actions, str(a["action_id"]))
	}
	return doc{"schema_version": "larj.agent-plan-summary.v1", "document_type": "agent_plan_summary", "command": "agent",
		"subcommand": "plan", "mode": "agent", "phase": "completed", "operation": "purge", "operation_id": id, "plan_path": path,
		"plan_sha256": d["plan_sha256"], "counts": d["counts"], "blockers": []doc{}, "selected_action_ids": actions,
		"authorization_required": true, "mutation_kind": "delete_conversation"}, 0, true
}

func agentIndexRejection(hash, code, message string) (any, int, bool) {
	b := doc{"blocker_code": code, "scope": "plan", "severity": "error", "retryable": true, "remediation": message}
	return legacy.UnacceptedAgentResult("apply", "preflight", "blocked", hash, b), 3, true
}

func reportAgentIndex(value any, rc int, verb string) (any, int, bool) {
	d := shallow(value.(doc))
	d["command"], d["subcommand"] = "agent", verb
	if d["goal_status"] == "blocked" {
		rc = 3
	}
	return d, rc, true
}

func agentIndexQuery(verb string, o options, path, id string) (any, int, bool) {
	query := options{"plan": {path}, "operation_id": {id}, "operation_home": o["operation_home"], "codex_home": o["codex_home"]}
	v, rc, handled := Operation([]string{"operation", verb}, query)
	if !handled {
		v, rc = blocked("agent", "native_operation_unverified", "the original native journal is unavailable")
	}
	return reportAgentIndex(v, rc, verb)
}

func legacyNativeIndexPlan(plan doc) bool {
	target, _ := plan["target"].(doc)
	auth, _ := plan["authorization"].(doc)
	platforms, _ := target["platforms"].([]any)
	actions, _ := auth["root_actions"].([]any)
	if plan["schema_version"] != "larj.agent-plan.v1" || plan["operation"] != "purge" || plan["native_scope"] != nil ||
		len(platforms) != 1 || platforms[0] != "native" || auth["mutation_kind"] != "delete_conversation" || len(actions) == 0 {
		return false
	}
	for _, item := range actions {
		a, _ := item.(doc)
		impact, _ := a["impact"].(doc)
		indexed, _ := impact["indexed_thread_ids"].([]any)
		id := str(a["thread_id"])
		if a["kind"] != "delete_conversation" || !validID(id) || len(indexed) != 1 || str(indexed[0]) != id || canonical(impact["rollout_file_count"]) != "0" {
			return false
		}
	}
	return true
}

func agentIndexOperation(words []string, o options) (any, int, bool) {
	if len(words) != 2 || words[0] != "agent" || !slices.Contains([]string{"apply", "status", "verify"}, words[1]) {
		return nil, 0, false
	}
	id, path := val(o, "operation_id"), val(o, "plan")
	if path == "" && strings.HasPrefix(id, "native-") {
		root := val(o, "operation_home")
		if root == "" {
			root = val(o, "codex_home")
		}
		if root != "" {
			path, _ = legacy.BatchPlanLocation(root, id)
		}
	}
	if path == "" {
		return nil, 0, false
	}
	plan, e := legacy.ReadPlan(path)
	if e != nil {
		return nil, 0, false
	}
	hash := str(plan["plan_sha256"])
	if plan["native_anomaly_operation"] != agentIndexPurpose {
		if words[1] == "apply" && legacyNativeIndexPlan(plan) {
			if val(o, "authorized_plan_sha256") != hash {
				return agentIndexRejection(hash, "authorization_hash_mismatch", "Pass the exact plan_sha256 after review.")
			}
			return agentIndexRejection(hash, "legacy_native_writer_identity_unproven", "This earlier approval lacks physical runtime and full survivor evidence. Generate and review a new native agent plan.")
		}
		return nil, 0, false
	}
	if id != "" && id != plan["operation_id"] {
		v, rc := blocked("agent", "plan_binding_changed", "operation ID does not match the approved plan")
		return v, rc, true
	}
	id = str(plan["operation_id"])
	if words[1] != "apply" {
		return agentIndexQuery(words[1], o, path, id)
	}
	if val(o, "authorized_plan_sha256") != hash {
		return agentIndexRejection(hash, "authorization_hash_mismatch", "Pass the exact plan_sha256 after review.")
	}
	if val(o, "clients_closed") != "true" {
		return agentIndexRejection(hash, "clients_closed_ack_required", "Confirm closure with --clients-closed.")
	}
	// Additional protection roots change the previously frozen qualification.
	if len(o["orca_root"]) > 0 {
		return agentIndexRejection(hash, "native_agent_plan_scope_changed", "Review a new plan for the requested frontend roots.")
	}
	target, _ := plan["target"].(doc)
	scanOptions, _ := plan["scan_options"].(doc)
	root, binary := str(target["codex_home"]), str(scanOptions["codex_bin"])
	if hostfs.Local(root) == "" || hostfs.Local(binary) == "" || !strings.HasPrefix(id, "native-") {
		return agentIndexRejection(hash, "native_agent_plan_unqualified", "The plan does not identify an absolute native root and executable.")
	}
	j, err := legacy.LookupBatch(root, id)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		v, rc, _ := agentIndexQuery("status", o, path, id)
		return reportAgentIndex(v, rc, "apply")
	}
	if err == nil {
		stored := j.Plan
		if stored == nil {
			stored = j.Receipt
		}
		if stored["plan_sha256"] != hash {
			return agentIndexRejection(hash, "plan_binding_changed", "The original operation journal has another approval hash.")
		}
		for _, state := range []doc{j.Receipt, j.Result, j.State} {
			if state["mutation_started"] == true || state["modified"] == true || j.Locked {
				verb := "status"
				if state["goal_status"] == "complete" {
					verb = "verify"
				}
				result, code, _ := agentIndexQuery(verb, o, path, id)
				return reportAgentIndex(result, code, "apply")
			}
		}
	}
	args := options{"platform": {"native"}, "codex_home": {root}, "codex_bin": {binary}, "timeout": o["timeout"]}
	c := preparedSnapshot(root)
	p, e := scopedAgentIndex(c, args)
	if e != nil {
		return agentIndexRejection(hash, "native_agent_plan_changed", e.Error())
	}
	current, e := frozenDocument(p)
	if e != nil || current["plan_sha256"] != hash {
		return agentIndexRejection(hash, "native_agent_plan_changed", "Runtime, selected records, store or neighboring rows differ from the original plan.")
	}
	v, rc := dispatchManual(c, args, p, nil)
	return reportAgentIndex(v, rc, "apply")
}
