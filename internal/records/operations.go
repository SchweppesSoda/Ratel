package records

import (
	"errors"
	"fmt"
	"io/fs"

	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type sessionOperation struct {
	document, child doc
	scope           nativeScope
	selected        nativePlan
	top             bool
}

func nativeError(cmd, verb, id string, e error) (any, int, bool) {
	return doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": cmd, "subcommand": verb, "operation_id": id, "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false, "blockers": []doc{{"blocker_code": "native_scope_unverified", "scope": "operation", "severity": "error", "retryable": true, "message": e.Error()}}}, 1, true
}

func blockedDelete(verb string, plan doc) (any, int, bool) {
	return doc{
		"schema_version": "larj.operation-result.v1", "document_type": "operation_result",
		"command": "delete", "subcommand": verb, "operation_id": plan["operation_id"],
		"goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false,
		"scope": plan["scope"], "counts": plan["counts"], "blockers": plan["blockers"],
	}, 3, true
}

func emptyRefusal(d doc) bool {
	actions, _ := d["actions"].([]any)
	batches, _ := d["child_batches"].([]any)
	return d["schema_version"] == "larj.operation-plan.v1" && d["goal_status"] == "blocked" &&
		actions != nil && len(actions) == 0 && batches != nil && len(batches) == 0 && len(objectValues(d["blockers"])) > 0
}
func readSessionPlan(o options) (doc, string, error) {
	id := arg(o, "operation_id")
	if path := arg(o, "plan"); path != "" {
		if filepath.IsAbs(path) && hostfs.Local(path) == "" {
			return nil, "", errors.New("nonlocal plan path")
		}
		m, e := legacy.ReadPlan(path)
		return m, path, e
	}
	if id == "" {
		return nil, "", errors.New("an operation ID or explicit plan is required")
	}
	for _, key := range []string{"operation_home", "codex_home"} {
		if root := arg(o, key); root != "" {
			path, e := legacy.BatchPlanLocation(root, id)
			if e != nil {
				return nil, "", e
			}
			m, e := legacy.ReadPlan(path)
			if e == nil {
				return m, path, nil
			}
			if !errors.Is(e, fs.ErrNotExist) {
				return nil, "", e
			}
		}
	}
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		return nil, "", e
	}
	m, e := legacy.ReadPlan(path)
	return m, path, e
}
func frozenSession(d doc) (sessionOperation, error) {
	op := sessionOperation{document: d, child: d}
	var actions []doc
	switch d["schema_version"] {
	case "larj.operation-plan.v1":
		op.top = true
		if d["document_type"] != "operation_plan" || d["goal_status"] != "ready" || len(objectValues(d["blockers"])) != 0 {
			return op, errors.New("parent approval is not ready")
		}
		batches := objectValues(d["child_batches"])
		stores := objectValues(d["storages"])
		if len(batches) != 1 || len(stores) != 1 {
			return op, errors.New("native operation requires one authorized physical store and child")
		}
		c, e := legacy.ChildDocument(d, batches[0])
		if e != nil {
			return op, e
		}
		op.child = c
		actions = objectValues(d["actions"])
		if len(actions) != len(stringValues(batches[0]["action_ids"])) {
			return op, errors.New("child does not cover the whole parent approval")
		}
	case "larj.agent-plan.v1":
		if d["document_type"] != "agent_cleanup_plan" || d["operation"] != "purge" || d["mode"] != "agent" {
			return op, errors.New("unknown agent cleanup document")
		}
		auth := asObject(d["authorization"])
		if auth["authorization_required"] != true || len(objectValues(auth["blockers"])) != 0 {
			return op, errors.New("agent approval has blockers")
		}
		actions = objectValues(auth["root_actions"])
	default:
		return op, errors.New("unsupported session plan schema")
	}
	check := copyDoc(d)
	check["target"] = op.child["target"]
	s, e := decodeScope(check)
	if e != nil {
		return op, e
	}
	op.scope = s
	if op.top {
		scope := asObject(d["scope"])
		if scope["client"] != s.engine || op.child["mutation_family"] != "delete_"+s.engine+"_session" {
			return op, errors.New("parent and native storage families differ")
		}
	}
	fingerprint := stringAt(d, "native_plan_fingerprint")
	if !strings.HasPrefix(fingerprint, "sha256:") || len(fingerprint) != 71 || len(actions) == 0 {
		return op, errors.New("native plan identity is missing")
	}
	p := nativePlan{engine: s.engine, fingerprint: fingerprint}
	raw := []doc{}
	seen := map[string]bool{}
	for _, v := range actions {
		a := v
		if op.top {
			a = asObject(v["binding"])
			if a == nil || a["action_id"] != v["action_id"] || a["kind"] != v["kind"] || hashJSON(v["target"]) != hashJSON(a["target"]) || hashJSON(v["impact"]) != hashJSON(a["impact"]) {
				return op, errors.New("top-level action and binding differ")
			}
		}
		impact := asObject(a["impact"])
		payload := asObject(impact["external_action_payload"])
		id := stringAt(payload, "action_id")
		sid := stringAt(payload, "session_id")
		t := asObject(a["target"])
		if id == "" || sid == "" || seen[id] || id != a["action_id"] || t["thread_id"] != sid || t["storage_id"] != storageKey(s.owner) || a["kind"] != "delete_"+s.engine+"_session" || impact["external_engine"] != s.engine || impact["external_storage_root"] != s.owner || impact["frontend_references_preserved"] != true {
			return op, errors.New("a frozen session action disagrees with its physical owner")
		}
		if s.engine == "pi" && (payload["pi_root"] != norm(s.owner) || payload["session_root"] != norm(s.root)) || s.engine == "claude" && payload["config_dir"] != norm(s.root) {
			return op, errors.New("provider payload differs from its frozen native root")
		}
		seen[id] = true
		act := nativeAction{engine: s.engine, approval: payload, display: doc{"snapshot_fingerprint": a["snapshot_fingerprint"]}}
		nodes, e := plainNodes(s, act)
		if e != nil {
			return op, e
		}
		paths := []string{}
		for _, n := range nodes {
			paths = append(paths, norm(n.path))
		}
		if hashJSON(paths) != hashJSON(impact["external_artifact_paths"]) {
			return op, errors.New("approved native artifact locations differ from the exact manifest")
		}
		p.actions = append(p.actions, act)
		raw = append(raw, payload)
	}
	body := doc{"schema_version": 1, "actions": raw}
	if s.engine == "claude" {
		body["kind"] = "claude_delete_plan"
	}
	if p.fingerprint != "sha256:"+hashJSON(body) {
		return op, errors.New("frozen native approval payload fails its original fingerprint")
	}
	op.selected = p
	return op, nil
}
func (op sessionOperation) currentSelection() error {
	if !op.top {
		return nil
	}
	frozen := asObject(op.document["scope"])
	o := op.scope.options()
	for k, vs := range scopeOptions(frozen) {
		o[k] = vs
	}
	fresh, _, e := selectedClient(op.scope.engine, o)
	if e != nil {
		return e
	}
	if fresh.fingerprint != op.selected.fingerprint {
		return errors.New("the current client selection differs from the reviewed native manifest")
	}
	return nil
}
func (op sessionOperation) verifyScope() (legacy.BatchResult, error) {
	s := op.scope
	ids, e := verifyAbsence(s, op.selected.actions)
	if e != nil {
		return legacy.BatchResult{}, e
	}
	r := legacy.BatchResult{ScanComplete: true, Verified: ids, Goal: "completed_with_residuals"}
	if len(ids) != len(op.selected.actions) {
		return r, nil
	}
	if op.top {
		rows, e := catalogFor(s.engine, s.options())
		if e != nil {
			return legacy.BatchResult{}, e
		}
		scope := asObject(op.document["scope"])
		selectors := stringValues(scope["record_ids"])
		projects := stringValues(scope["projects"])
		for _, row := range rows {
			item := nativeTarget(s.engine, row)
			if scope["all_projects"] == true && item.project != nil {
				return r, nil
			}
			if item.project != nil {
				for _, p := range projects {
					if projectMatch(p, item.project) {
						return r, nil
					}
				}
			}
			for _, sel := range selectors {
				for _, v := range []string{stringAt(asObject(item.target["record_key"]), "value"), stringAt(row, "session_id"), stringAt(row, "action_id")} {
					if strings.HasPrefix(v, sel) {
						return r, nil
					}
				}
			}
		}
	}
	if e = s.check(); e != nil {
		return legacy.BatchResult{}, e
	}
	r.Goal = "complete"
	return r, nil
}
func operationView(command, verb, path string, d, inner doc) doc {
	r := copyDoc(inner)
	r["command"] = command
	r["subcommand"] = verb
	r["operation_id"] = d["operation_id"]
	r["plan_sha256"] = d["plan_sha256"]
	r["plan_path"] = path
	if scope := asObject(d["scope"]); scope != nil {
		r["schema_version"] = "larj.operation-result.v1"
		r["scope"] = scope
		r["counts"] = d["counts"]
		r["batches"] = []doc{{"child_operation_id": stringAt(inner, "operation_id"), "status": inner["goal_status"], "modified": inner["modified"], "mutation_started": inner["mutation_started"]}}
	}
	r["goal_satisfied"] = r["goal_status"] == "complete"
	return r
}
func stateEvidence(j legacy.BatchJournal) (string, bool, bool) {
	modified, started := false, false
	for _, d := range []doc{j.State, j.Result, j.Receipt} {
		modified = modified || d["modified"] == true
		started = started || d["mutation_started"] == true || d["attempted"] == true || d["mutation_attempted"] == true
	}
	for _, ev := range j.Events {
		started = started || ev["event"] == "mutation_started" || ev["event"] == "mutation_observed" && ev["modified"] == true
		modified = modified || ev["event"] == "mutation_observed" && ev["modified"] == true
	}
	if j.Locked {
		return "unknown", modified, started
	}
	if j.Receipt != nil {
		return stringAt(j.Receipt, "goal_status"), modified, started
	}
	if j.Result != nil {
		return stringAt(j.Result, "goal_status"), modified, started
	}
	if j.State["goal_status"] == "blocked" {
		return "blocked", modified, started
	}
	if !modified && !started && j.State["phase"] == "preflight" && j.State["current_action_state"] == "not_started" {
		return "ready", false, false
	}
	return "unknown", modified, started
}
func sessionExit(goal string) int {
	switch goal {
	case "ready", "complete":
		return 0
	case "blocked", "completed_with_residuals":
		return 3
	}
	return 1
}
func dispatchSession(command, verb, path string, d doc, o options) (any, int, bool) {
	id := stringAt(d, "operation_id")
	failure := func(e error) (any, int, bool) { return nativeError(command, verb, id, e) }
	if wanted := arg(o, "operation_id"); wanted != "" && wanted != id {
		return failure(errors.New("operation ID is not the reviewed plan ID"))
	}
	allowed := "plan operation_id"
	switch verb {
	case "apply":
		allowed += " authorized_plan_sha256 clients_closed"
		if command == "delete" {
			allowed += " delete_action"
		}
		if arg(o, "authorized_plan_sha256") != stringAt(d, "plan_sha256") {
			return failure(errors.New("the supplied approval hash differs from the frozen plan"))
		}
		if arg(o, "clients_closed") != "true" {
			return failure(errors.New("a clients-closed acknowledgement is required"))
		}
	case "status", "verify":
		allowed += " operation_home codex_home"
		if verb == "verify" {
			allowed += " verify_timeout"
		}
	default:
		return failure(errors.New("unsupported session operation verb"))
	}
	if e := acceptedOptions(o, allowed); e != nil {
		return failure(e)
	}
	if command == "delete" && emptyRefusal(d) {
		return blockedDelete(verb, d)
	}
	var op sessionOperation
	var e error
	if historicalProvider(d) != "" {
		op, e = historicalSession(d, verb)
		if e != nil {
			return historicLedgerView(command, verb, path, d, e)
		}
	} else {
		op, e = frozenSession(d)
		if e != nil {
			return failure(e)
		}
	}
	for _, k := range []string{"operation_home", "codex_home"} {
		if root := arg(o, k); root != "" && norm(canonical(root)) != norm(op.scope.owner) {
			return failure(errors.New("the explicit operation home differs from the physical plan owner"))
		}
	}
	root := op.scope.owner
	childID := stringAt(op.child, "operation_id")
	j, e := legacy.LookupBatch(root, childID)
	missing := errors.Is(e, fs.ErrNotExist)
	if e != nil && !missing {
		modified, started, _ := legacy.InterruptedFacts(root, childID, stringAt(op.child, "plan_sha256"))
		info := doc{"operation_id": childID, "goal_status": "unknown", "modified": modified, "mutation_started": started, "blockers": []doc{{"blocker_code": "recovery_required", "scope": "operation", "message": e.Error()}}}
		return operationView(command, verb, path, d, info), 1, true
	}
	anchor := j.Plan
	if anchor == nil {
		anchor = j.Receipt
	}
	if !missing && anchor["plan_sha256"] != op.child["plan_sha256"] {
		return failure(errors.New("accepted child has a different frozen plan hash"))
	}
	goal, modified, started := stateEvidence(j)
	if missing {
		goal = "ready"
		e = nil
	}
	info := doc{"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "mode": "agent", "operation_id": childID, "goal_status": goal, "modified": modified, "mutation_started": started, "blockers": []any{}}
	if j.Locked {
		info["blockers"] = []doc{{"blocker_code": "recovery_required", "scope": "operation", "message": "an apply.lock remains after an unresolved dispatch"}}
	}
	if j.Receipt != nil {
		info["retained_completion_receipt"] = true
	}
	if boundary := op.scope.check(); boundary != nil {
		goal = "blocked"
		if started || modified || j.Locked {
			goal = "unknown"
		}
		info["goal_status"] = goal
		info["blockers"] = []doc{{"blocker_code": "native_scope_unverified", "scope": "operation", "message": boundary.Error()}}
		return operationView(command, verb, path, d, info), sessionExit(goal), true
	}
	if j.Receipt != nil && verb == "verify" && !j.Locked {
		evidence, err := op.verifyScope()
		if err != nil {
			info["goal_status"] = "unknown"
			info["blockers"] = []doc{{"blocker_code": "compacted_native_evidence_unavailable", "message": err.Error()}}
			return operationView(command, verb, path, d, info), 1, true
		}
		info["fresh_native_verification"] = true
		info["goal_status"] = evidence.Goal
		info["verification"] = doc{"all_satisfied": evidence.Goal == "complete", "verified_action_ids": evidence.Verified}
		return operationView(command, verb, path, d, info), sessionExit(evidence.Goal), true
	}
	if verb == "status" || j.Locked || j.Receipt != nil {
		return operationView(command, verb, path, d, info), sessionExit(goal), true
	}
	var result doc
	if verb == "apply" {
		result, e = legacy.ExecuteBatch(root, op.child, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
			if err := op.currentSelection(); err != nil {
				return legacy.BatchResult{}, err
			}
			r, err := executeNative(op.scope, op.selected, mark)
			if err != nil || r.Goal != "complete" {
				return r, err
			}
			if op.top {
				fresh, err := op.verifyScope()
				if err != nil {
					return r, err
				}
				r.Goal = fresh.Goal
				r.ScanComplete = fresh.ScanComplete
			}
			return r, nil
		})
	} else {
		if missing || !started && !modified {
			v, err := op.verifyScope()
			if err != nil {
				e = err
			} else {
				result = copyDoc(info)
				result["goal_status"] = v.Goal
				result["verification"] = doc{"all_satisfied": v.Goal == "complete", "verified_action_ids": v.Verified}
				result["final_scope_verification"] = doc{"all_satisfied": v.Goal == "complete", "scan_complete": v.ScanComplete}
			}
		} else {
			result, e = legacy.VerifyBatch(root, op.child, func(legacy.BatchJournal) (legacy.BatchResult, error) { return op.verifyScope() })
		}
	}
	if e != nil {
		info["goal_status"] = "unknown"
		info["blockers"] = []doc{{"blocker_code": "native_operation_unresolved", "scope": "operation", "message": e.Error()}}
		if after, err := legacy.LookupBatch(root, childID); err == nil {
			_, m, s := stateEvidence(after)
			info["modified"] = modified || m
			info["mutation_started"] = started || s
		}
		return operationView(command, verb, path, d, info), 1, true
	}
	return operationView(command, verb, path, d, result), sessionExit(stringAt(result, "goal_status")), true
}

// Operation uses the reviewed plan and the checkout's original physical lock.
// Return handled=false for other providers and historical protocols.
func Operation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	command := words[0]
	verb := ""
	if command == "delete" {
		verb = arg(o, "delete_action")
	} else if (command == "agent" || command == "operation") && len(words) == 2 {
		verb = words[1]
	} else {
		return nil, 0, false
	}
	if command == "delete" && (verb == "plan" || verb == "run") || command == "agent" && verb == "plan" {
		engine := arg(o, "client")
		if command == "agent" {
			if len(o["platform"]) != 1 {
				return nil, 0, false
			}
			engine = arg(o, "platform")
		}
		if engine != "pi" && engine != "claude" {
			return nil, 0, false
		}
		if verb == "run" && arg(o, "clients_closed") != "true" {
			block := doc{"blocker_code": "clients_closed_ack_required", "scope": "operation", "severity": "error", "retryable": true, "message": "Confirm closure with --clients-closed."}
			return blockedDelete(verb, doc{"operation_id": "unaccepted", "scope": selectionScope(engine, o), "counts": doc{}, "blockers": []doc{block}})
		}
		response, _, e := createSessionPlan(command, engine, o)
		if e != nil {
			return nativeError(command, verb, arg(o, "operation_id"), e)
		}
		if response["goal_status"] == "blocked" {
			if verb == "plan" {
				return response, 3, true
			}
			return blockedDelete(verb, response)
		}
		if verb == "plan" {
			return response, 0, true
		}
		path := stringAt(response, "plan_path")
		d, e := legacy.ReadPlan(path)
		if e != nil {
			return nativeError(command, verb, stringAt(response, "operation_id"), e)
		}
		apply := options{"operation_id": {stringAt(d, "operation_id")}, "authorized_plan_sha256": {stringAt(d, "plan_sha256")}, "clients_closed": {"true"}}
		v, c, h := dispatchSession(command, "apply", path, d, apply)
		if m := asObject(v); m != nil {
			m["subcommand"] = "run"
		}
		return v, c, h
	}
	if verb != "apply" && verb != "status" && verb != "verify" {
		return nil, 0, false
	}
	d, path, e := readSessionPlan(o)
	if e != nil {
		return nil, 0, false
	}
	if asObject(d["session_owner"]) == nil && historicalProvider(d) == "" {
		return nil, 0, false
	}
	if command == "operation" && emptyRefusal(d) {
		// The ordinary parent reader can verify an empty refusal without a native journal.
		return nil, 0, false
	}
	if command == "agent" && arg(o, "plan") == "" && (verb == "status" || verb == "verify") && historicalProvider(d) != "" {
		query := map[string][]string{}
		for k, v := range o {
			query[k] = v
		}
		if arg(query, "operation_home") == "" && arg(query, "codex_home") == "" {
			query["operation_home"] = []string{stringAt(asObject(d["target"]), "codex_home")}
		}
		v, rc := legacy.AgentQuery(verb, query)
		// The historical ledger answers status, compact receipts and contention.
		// Only an unlocked detailed journal can request fresh native verification.
		if verb == "status" || rc == 0 {
			return v, rc, true
		}
		report := asObject(v)
		blockers, _ := report["blockers"].([]map[string]any)
		if len(blockers) != 1 || blockers[0]["blocker_code"] != "physical_verification_unavailable" {
			return v, rc, true
		}
	}
	if command == "delete" && (verb != "apply" || arg(o, "operation_id") == "") {
		return nativeError(command, verb, "", fmt.Errorf("delete apply requires an explicit operation ID"))
	}
	if command == "delete" && d["schema_version"] != "larj.operation-plan.v1" || command == "agent" && verb == "apply" && d["schema_version"] != "larj.agent-plan.v1" {
		return nativeError(command, verb, stringAt(d, "operation_id"), errors.New("operation command does not match its frozen plan family"))
	}
	return dispatchSession(command, verb, path, d, o)
}
