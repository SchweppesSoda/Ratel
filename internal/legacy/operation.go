package legacy

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func blocker(code, scope, msg string) doc {
	return doc{"blocker_code": code, "scope": scope, "severity": "error", "retryable": true, "message": msg}
}

func planPath(id string, opts map[string][]string) (string, error) {
	if !operationID(id) {
		return "", errors.New("Invalid operation ID")
	}
	if p := opt(opts, "plan"); p != "" {
		return filepath.Abs(p)
	}
	co, e := checkout()
	if e != nil {
		return "", e
	}
	var paths []string
	for _, key := range []string{"operation_home", "codex_home"} {
		v := opt(opts, key)
		if v == "" {
			continue
		}
		root, e := filepath.Abs(v)
		if e != nil {
			return "", e
		}
		switch strings.ToLower(filepath.Base(root)) {
		case strings.ToLower(id):
			paths = append(paths, filepath.Join(root, "plan.json"))
		case "operations":
			paths = append(paths, filepath.Join(root, id, "plan.json"))
		case ".local-agent-manager":
			paths = append(paths, filepath.Join(root, "operations", id, "plan.json"))
		default:
			s, e := locate(root)
			if e != nil {
				return "", e
			}
			paths = append(paths, filepath.Join(s.operations, id, "plan.json"))
		}
		paths = append(paths, filepath.Join(root, id, "plan.json"), filepath.Join(root, "operations", id, "plan.json"))
	}
	paths = append(paths, filepath.Join(co, ".agent-manager-state", "plans", id+".json"))
	for _, p := range paths {
		ok, e := existing(p)
		if e != nil {
			return "", e
		}
		if ok {
			return p, nil
		}
	}
	return "", errors.New("operation plan is required (pass plan path, operation home or native home)")
}
func query(verb string, opts map[string][]string) (any, int) {
	id := opt(opts, "operation_id")
	r := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": "operation", "subcommand": verb, "operation_id": id,
		"goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false, "scope": doc{}, "blockers": []any{}, "counts": doc{}}
	p, e := planPath(id, opts)
	var m doc
	if e == nil {
		m, e = readDoc(p)
	}
	if e == nil && (!hashOK(m, "plan_sha256") || text(m["operation_id"]) != id) {
		e = errors.New("operation ID or plan integrity validation failed")
	}
	if e == nil {
		if m["schema_version"] == "larj.child-operation-plan.v1" {
			e = queryChild(r, p, m, opts)
		} else {
			e = queryParent(r, m, opts)
		}
	}
	if e != nil {
		code := "operation_query_unavailable"
		if verb == "verify" {
			code = "operation_verify_failed"
		}
		r["blockers"] = []any{blocker(code, "operation", e.Error())}
		if r["plan_sha256"] != nil {
			r["goal_status"] = "unknown"
		}
	}
	goal := text(r["goal_status"])
	r["goal_satisfied"] = goal == "complete"
	switch goal {
	case "complete", "ready":
		return r, 0
	case "blocked", "completed_with_residuals":
		return r, 3
	default:
		return r, 1
	}
}

func queryChild(r doc, path string, p doc, opts map[string][]string) error {
	id := text(p["operation_id"])
	s, e := locate(text(obj(p["target"])["codex_home"]))
	if e != nil {
		return e
	}
	expected := filepath.Join(s.operations, id, "plan.json")
	if routeSpelling(path) != routeSpelling(expected) {
		return errors.New("child recovery requires the original journal plan location")
	}
	if other := opt(opts, "codex_home"); other != "" {
		root, e := physicalRoot(other)
		if e != nil {
			return e
		}
		if routeSpelling(root) != routeSpelling(s.root) {
			return errors.New("explicit native home differs from child journal")
		}
	}
	r["plan_sha256"] = p["plan_sha256"]
	r["parent_operation_id"] = p["parent_operation_id"]
	r["plan_path"] = expected
	r["recovery_scope"] = "child_only"
	delete(r, "scope")
	return s.locked(func(held bool) error {
		if !held {
			return errors.New("child recovery control disappeared before inspection")
		}
		j, e := s.snapshot(id)
		if e != nil {
			return e
		}
		if e = j.parse(); e != nil {
			return e
		}
		if !nonempty(p["parent_operation_id"]) || text(j.plan["plan_sha256"]) != text(p["plan_sha256"]) || j.state == nil || j.receipt != nil || len(j.events) == 0 {
			return errors.New("child checkpoint is incomplete")
		}
		r["modified"], r["mutation_started"] = j.facts()
		actions := list(p["actions"])
		if p["mutation_family"] != "delete_conversation" || len(actions) == 0 || p["startup_boundary"] != nil {
			return errors.New("standalone recovery requires a v1 native conversation child")
		}
		seen := map[string]bool{}
		for _, value := range actions {
			a := obj(value)
			target := obj(a["target"])
			impact := obj(a["impact"])
			aid := text(a["action_id"])
			tid := text(target["thread_id"])
			if aid == "" || seen[aid] || tid == "" || a["kind"] != "delete_conversation" || text(target["storage_id"]) != storageID(s.root) ||
				!containsText(list(impact["affected_thread_ids"]), tid) {
				return errors.New("child action identity or mutation family is unproven")
			}
			seen[aid] = true
			if engine := text(impact["external_engine"]); engine != "" && engine != "codex" {
				return errors.New("child contains a non-native engine binding")
			}
			payload := obj(impact["external_action_payload"])
			if len(list(payload["frontend_references"])) > 0 || len(list(payload["cindy_references"])) > 0 || nonempty(payload["frontend_session_id"]) || len(list(impact["external_artifact_paths"])) > 0 {
				return errors.New("child has frontend dependencies; use the parent plan")
			}
		}
		r["counts"] = doc{"action_count": len(actions), "batch_count": 1}
		if j.locked {
			return errors.New("existing apply.lock keeps the child outcome unknown")
		}
		if r["subcommand"] == "verify" {
			return errors.New("live native store verification requires the qualified provider adapter")
		}
		goal := text(j.state["goal_status"])
		if has(goal, "complete", "completed_with_residuals") && !j.terminal() {
			return errors.New("child terminal state lacks a trusted completion event")
		}
		r["goal_status"] = goal
		if goal == "unknown" {
			r["blockers"] = []any{doc{"blocker_code": "recovery_required", "scope": "child", "message": "run operation verify for this child journal", "retryable": true}}
		}
		return nil
	})
}

func containsText(values []any, x string) bool {
	for _, v := range values {
		if text(v) == x {
			return true
		}
	}
	return false
}

func metadata(v any, preserve bool) any {
	switch a := v.(type) {
	case doc:
		d := doc{}
		for k, q := range a {
			if has(strings.ToLower(k), "body", "chat_body", "message_body", "messages", "transcript", "prompt", "response", "content") {
				continue
			}
			keep := preserve || has(k, "workbuddy_session_evidence", "office_session_evidence", "orca_frontend_evidence", "orca_target_evidence", "herdr_evidence", "paseo_evidence", "t3code_evidence")
			if q != nil || preserve {
				d[k] = metadata(q, keep)
			}
		}
		return d
	case []any:
		out := make([]any, len(a))
		for i, v := range a {
			out[i] = metadata(v, preserve)
		}
		return out
	default:
		return a
	}
}
func queryParent(r, p doc, opts map[string][]string) error {
	if !has(text(p["schema_version"]), "larj.operation-plan.v1", "larj.operation-plan.v2", "larj.operation-plan.v3") || p["document_type"] != "operation_plan" ||
		obj(p["scope"]) == nil || list(p["actions"]) == nil || list(p["child_batches"]) == nil || list(p["blockers"]) == nil {
		return errors.New("operation plan schema is invalid")
	}
	if _, e := checkout(); e != nil {
		return e
	}
	r["plan_sha256"] = p["plan_sha256"]
	r["scope"] = metadata(p["scope"], false)
	delete(r, "counts")
	batches := []any{}
	blocks := []any{}
	stores := map[string]string{}
	for _, v := range list(p["storages"]) {
		s := obj(v)
		sid := text(s["storage_id"])
		path := text(s["path"])
		if sid == "" || !local(path) || stores[sid] != "" {
			return errors.New("invalid storage binding in parent plan")
		}
		stores[sid] = path
	}
	actions := map[string]doc{}
	for _, value := range list(p["actions"]) {
		a := obj(value)
		id := text(a["action_id"])
		if id == "" || actions[id] != nil {
			return errors.New("invalid action identity in parent plan")
		}
		actions[id] = a
	}
	seen := map[string]bool{}
	states := map[string]int{}
	for _, v := range list(p["child_batches"]) {
		b := obj(v)
		cid := text(b["child_operation_id"])
		sid := text(b["storage_id"])
		view := obj(metadata(b, false))
		if view == nil {
			view = doc{}
		}
		batches = append(batches, view)
		status, modified, started, e := inspectBatch(p, b, stores[sid], actions, seen[cid])
		seen[cid] = true
		if modified {
			r["modified"] = true
		}
		if started {
			r["mutation_started"] = true
		}
		if e != nil {
			status = "unknown"
			blocks = append(blocks, blocker("recovery_required", "child:"+cid, e.Error()))
		}
		view["status"] = status
		states[status]++
	}
	r["batches"] = batches
	goal := "ready"
	switch {
	case states["unknown"] > 0:
		goal = "unknown"
	case states["blocked"] > 0:
		goal = "blocked"
	case states["completed_with_residuals"] > 0:
		goal = "completed_with_residuals"
	case len(batches) > 0 && states["complete"] == len(batches):
		goal = "complete"
	case p["goal_status"] == "blocked":
		goal = "blocked"
		blocks = append(blocks, list(metadata(p["blockers"], false))...)
	case len(batches) == 0 && len(actions) > 0:
		return errors.New("parent plan has actions without child batches")
	}
	if p["schema_version"] == "larj.operation-plan.v3" || len(list(p["target_safety_evidence"])) > 0 || opt(opts, "recover_joint_reservations") == "true" ||
		opt(opts, "recover_t3_partial") == "true" || r["subcommand"] == "verify" && !(p["goal_status"] == "blocked" && len(actions) == 0 && len(batches) == 0) {
		goal = "unknown"
		blocks = append(blocks, blocker("operation_verify_unavailable", "operation", "fresh provider and runtime evidence is required to settle this operation"))
	}
	r["goal_status"], r["blockers"] = goal, blocks
	return nil
}
func inspectBatch(p, b doc, root string, actions map[string]doc, duplicate bool) (status string, modified, started bool, err error) {
	cid := text(b["child_operation_id"])
	sid := text(b["storage_id"])
	if !operationID(cid) || duplicate || root == "" || !nonempty(b["mutation_family"]) {
		return "", false, false, errors.New("untrusted child identity or storage binding")
	}
	s, e := locate(root)
	if e != nil {
		return "", false, false, e
	}
	if sid != storageID(s.root) {
		return "", false, false, errors.New("frozen storage ID differs from the physical store")
	}
	children := []any{}
	ids := list(b["action_ids"])
	selected := map[string]bool{}
	if len(ids) == 0 {
		return "", false, false, errors.New("child batch has no actions")
	}
	for _, v := range ids {
		aid := text(v)
		a := actions[aid]
		if a == nil || selected[aid] {
			return "", false, false, errors.New("child action is absent or repeated in its parent plan")
		}
		selected[aid] = true
		children = append(children, metadata(a, false))
	}
	projected := doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": cid, "target": doc{"codex_home": filepath.Clean(root), "storage_id": sid},
		"parent_operation_id": p["operation_id"], "mutation_family": b["mutation_family"], "actions": children}
	expected, e := digest(projected, "plan_sha256")
	if e != nil {
		return "", false, false, e
	}
	err = s.locked(func(held bool) error {
		if !held {
			status = "pending"
			return nil
		}
		exists, e := existing(filepath.Join(s.operations, cid))
		if e != nil {
			return e
		}
		if !exists {
			status = "pending"
			return nil
		}
		j, e := s.snapshot(cid)
		if e != nil {
			return e
		}
		if e = j.parse(); e != nil {
			return e
		}
		candidate := j.plan
		if j.receipt != nil {
			candidate = j.receipt
		}
		if text(candidate["plan_sha256"]) != expected {
			return fmt.Errorf("child %s is bound to a different approved plan", cid)
		}
		modified, started = j.facts()
		if j.locked {
			return errors.New("child operation is currently locked by another apply")
		}
		if j.receipt != nil {
			status = text(j.receipt["goal_status"])
			return nil
		}
		if j.terminal() {
			status = text(j.state["goal_status"])
			return nil
		}
		if j.state != nil && j.state["current_action_state"] == "not_started" && !started && !modified && len(j.events) > 0 {
			switch j.state["phase"] {
			case "preflight":
				status = "pending"
				return nil
			case "blocked":
				status = "blocked"
				return nil
			}
		}
		return errors.New("child has an unresolved or incomplete checkpoint; run verify before another apply")
	})
	return
}
