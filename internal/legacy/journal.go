package legacy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

var detailFiles = []string{"result.json", "events.jsonl", "state.json", "plan.json"}

func knownFile(name string) bool {
	return has(name, "plan.json", "events.jsonl", "state.json", "result.json", "receipt.json", "apply.lock")
}

type journal struct {
	id, dir, root                string
	files                        []doc
	bytes                        int
	raw                          map[string][]byte
	plan, state, result, receipt doc
	events                       []doc
	locked                       bool
}

func (s store) snapshot(id string) (*journal, error) {
	j := &journal{id: id, root: s.root, dir: filepath.Join(s.operations, id), raw: map[string][]byte{}, files: []doc{}}
	if !operationID(id) {
		return j, errors.New("Invalid operation ID")
	}
	if err := dirPath(j.dir); err != nil {
		return j, err
	}
	entries, e := os.ReadDir(j.dir)
	if e != nil {
		return j, e
	}
	for _, x := range entries {
		if !knownFile(x.Name()) {
			return j, errors.New("Journal contains unexpected files; preserve for recovery")
		}
	}
	for _, x := range entries {
		b, e := readFile(filepath.Join(j.dir, x.Name()))
		if e != nil {
			return j, e
		}
		j.raw[x.Name()] = b
		j.bytes += len(b)
		j.files = append(j.files, doc{"name": x.Name(), "size": len(b), "sha256": hashBytes(b)})
	}
	_, j.locked = j.raw["apply.lock"]
	return j, nil
}
func (j *journal) parse() error {
	var e error
	for _, field := range []struct {
		name string
		dst  *doc
	}{{"receipt.json", &j.receipt}, {"plan.json", &j.plan}, {"state.json", &j.state}, {"result.json", &j.result}} {
		data, ok := j.raw[field.name]
		if !ok {
			continue
		}
		v, err := decode(data)
		if err != nil {
			return err
		}
		*field.dst = obj(v)
		if *field.dst == nil {
			return fmt.Errorf("invalid object in %s", field.name)
		}
	}
	if j.receipt != nil {
		if e = validateReceipt(j.receipt, j.id); e != nil {
			return e
		}
	}
	if j.plan != nil {
		if e = j.validatePlan(); e != nil {
			return e
		}
		if j.receipt != nil && text(j.receipt["plan_sha256"]) != text(j.plan["plan_sha256"]) {
			return errors.New("receipt no longer binds the journal plan")
		}
	} else if j.receipt == nil {
		return errors.New("Operation journal is missing its frozen plan")
	}
	planHash := text(j.plan["plan_sha256"])
	if j.receipt != nil {
		planHash = text(j.receipt["plan_sha256"])
	}
	if raw, ok := j.raw["events.jsonl"]; ok {
		// Python writes one UTF-8 object followed by LF per append.
		lines := bytes.Split(raw, []byte{'\n'})
		if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
			lines = lines[:len(lines)-1]
		}
		for i, l := range lines {
			v, err := decode(l)
			if err != nil {
				return err
			}
			row := obj(v)
			if row == nil || !numberEq(row["sequence"], i+1) || text(row["operation_id"]) != j.id ||
				text(row["plan_sha256"]) != planHash || !nonempty(row["event"]) {
				return errors.New("Operation event journal binding or sequence is invalid")
			}
			if parent, ok := row["parent_operation_id"]; ok && j.plan != nil && text(parent) != text(j.plan["parent_operation_id"]) {
				return errors.New("event parent does not match frozen child")
			}
			j.events = append(j.events, row)
		}
		if len(j.events) == 0 || text(j.events[0]["event"]) != "plan_accepted" {
			return errors.New("Journal has no trusted initial event")
		}
	}
	if j.state != nil {
		m := j.state
		goal := text(m["goal_status"])
		if text(m["operation_id"]) != j.id || text(m["schema_version"]) != "larj.agent-state.v1" || text(m["plan_sha256"]) != planHash ||
			!has(goal, "unknown", "blocked", "complete", "completed_with_residuals") || !has(text(m["phase"]), "preflight", "blocked", "executing", "finished", "recovery_required") ||
			!boolean(m["modified"]) || !boolean(m["mutation_started"]) || m["goal_satisfied"] != (goal == "complete") {
			return errors.New("Operation state schema or binding is invalid")
		}
		if _, remainingEvents := j.raw["events.jsonl"]; j.receipt == nil || remainingEvents {
			if !numberEq(m["next_event_sequence"], len(j.events)+1) {
				return errors.New("Journal state is behind its durable events")
			}
		}
		for _, event := range j.events {
			if has(text(event["event"]), "mutation_started", "orca_runtime_startup") && m["mutation_started"] != true {
				return errors.New("Operation state contradicts the durable mutation gate")
			}
		}
	}
	if j.result != nil {
		r := j.result
		goal := text(r["goal_status"])
		if text(r["schema_version"]) != "larj.agent-result.v1" || r["document_type"] != "operation_result" || r["command"] != "agent" || r["mode"] != "agent" ||
			text(r["operation_id"]) != j.id || text(r["plan_sha256"]) != planHash || !has(goal, "blocked", "unknown", "complete", "completed_with_residuals") ||
			!boolean(r["modified"]) || !boolean(r["mutation_started"]) || r["goal_satisfied"] != (goal == "complete") ||
			obj(r["counts"]) == nil || list(r["blockers"]) == nil {
			return errors.New("Operation result schema or binding is invalid")
		}
		if len(j.events) == 0 || text(j.events[len(j.events)-1]["goal_status"]) != goal || text(j.state["goal_status"]) != goal {
			return errors.New("Operation result is not backed by the durable event journal")
		}
		if goal == "complete" && (len(list(obj(j.plan["authorization"])["blockers"])) > 0 || obj(r["verification"])["all_satisfied"] != true ||
			obj(r["final_scope_verification"])["all_satisfied"] != true) {
			return errors.New("Complete result lacks successful exact and target verification")
		}
	}
	if j.receipt != nil {
		for _, detail := range []doc{j.state, j.result} {
			// An earlier checkpoint can predate a cumulative result. It
			// cannot contain a positive fact omitted by the receipt.
			if detail != nil && (text(detail["goal_status"]) != text(j.receipt["goal_status"]) ||
				detail["modified"] == true && j.receipt["modified"] != true ||
				detail["mutation_started"] == true && j.receipt["mutation_started"] != true) {
				return errors.New("retained checkpoint contradicts receipt")
			}
		}
		if j.result != nil && (j.result["modified"] != j.receipt["modified"] ||
			j.result["mutation_started"] != j.receipt["mutation_started"]) {
			return errors.New("retained terminal result contradicts receipt")
		}
	}
	return nil
}
func (j *journal) validatePlan() error {
	p := j.plan
	if text(p["operation_id"]) != j.id || !hashOK(p, "plan_sha256") {
		return errors.New("Operation plan integrity validation failed")
	}
	target := obj(p["target"])
	path := text(target["codex_home"])
	if !local(path) {
		return errors.New("Operation plan requires an absolute store")
	}
	root, e := physicalRoot(path)
	if e != nil {
		return e
	}
	storageMatches := text(target["storage_id"]) == storageID(j.root)
	if !storageMatches && target["storage_id"] == nil && p["writer"] == "client-artifact-maintenance" && p["mutation_family"] == "cleanup_client_artifacts" && p["schema_version"] == "larj.child-operation-plan.v1" {
		scope, evidence := obj(p["scope"]), obj(p["artifact_evidence"])
		actions := list(p["actions"])
		storageMatches = scope["root"] == path && evidence["root"] == path && nonempty(scope["client"]) && scope["client"] == evidence["client"] && len(actions) == 1 && obj(actions[0])["kind"] == "cleanup_client_artifacts" && obj(actions[0])["action_id"] == "cleanup_client_artifacts:"+j.id
	}
	if !storageMatches && target["storage_id"] == nil {
		storageMatches = agyStorageBinding(p, path, j.id)
	}
	if routeSpelling(root) != routeSpelling(j.root) || !storageMatches {
		return errors.New("Operation plan target does not match its store")
	}
	var actions []any
	switch p["schema_version"] {
	case "larj.child-operation-plan.v1":
		actions = list(p["actions"])
	case "larj.agent-plan.v1":
		actions = list(obj(p["authorization"])["root_actions"])
	default:
		return errors.New("Journal plan schema requires a qualified recovery adapter")
	}
	if actions == nil {
		return errors.New("Journal has no trustworthy frozen action scope")
	}
	for _, a := range actions {
		if obj(a) == nil {
			return errors.New("Journal plan has no trustworthy frozen action scope")
		}
	}
	return nil
}
func validSHA(v any) bool {
	s := text(v)
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func validateReceipt(r doc, id string) error {
	goal := text(r["goal_status"])
	completed, e1 := time.Parse(time.RFC3339Nano, text(r["completed_at"]))
	expires, e2 := time.Parse(time.RFC3339Nano, text(r["receipt_expires_at"]))
	if text(r["schema_version"]) != "larj.agent-receipt.v1" || text(r["operation_id"]) != id || !validSHA(r["plan_sha256"]) || !hashOK(r, "receipt_sha256") ||
		!has(goal, "blocked", "complete", "completed_with_residuals") || e1 != nil || e2 != nil || !expires.After(completed) ||
		!boolean(r["modified"]) || !boolean(r["mutation_started"]) || list(r["blockers"]) == nil || obj(r["counts"]) == nil ||
		list(r["action_statuses"]) == nil || !boolean(r["exact_goal_satisfied"]) || !boolean(r["full_scope_satisfied"]) || !boolean(r["full_scope_scan_complete"]) {
		return errors.New("Operation receipt schema, binding, or hash is invalid")
	}
	prev := ""
	for _, v := range list(r["action_statuses"]) {
		a := obj(v)
		id := text(a["action_id"])
		if id <= prev || !has(text(a["status"]), "not_verified", "verified") {
			return errors.New("Operation receipt action IDs are invalid")
		}
		prev = id
	}
	if goal == "complete" && (r["exact_goal_satisfied"] != true || r["full_scope_satisfied"] != true) {
		return errors.New("Complete receipt lacks successful verification")
	}
	if previous, present := r["previously_completed"]; present && (previous != true || goal != "completed_with_residuals" || r["modified"] != true || r["mutation_started"] != true) {
		return errors.New("Invalid historical completion in receipt")
	}
	return nil
}
func (j *journal) terminal() bool {
	if j.state == nil || len(j.events) == 0 {
		return false
	}
	last := j.events[len(j.events)-1]
	goal := text(j.state["goal_status"])
	return j.state["phase"] == "finished" && has(goal, "complete", "completed_with_residuals") &&
		text(last["goal_status"]) == goal && has(text(last["event"]), "batch_finished", "operation_finished", "verification_finished")
}

func (j *journal) facts() (modified, started bool) {
	return j.public().MutationFacts()
}
func (j *journal) row(now time.Time) (doc, error) {
	row := doc{"operation_id": j.id, "action": "retain", "files": j.files, "bytes": j.bytes}
	if j.locked {
		return row, errors.New("Existing apply.lock must be preserved; status/verify is required")
	}
	if e := j.parse(); e != nil {
		return row, e
	}
	if r := j.receipt; r != nil {
		exp, _ := time.Parse(time.RFC3339Nano, text(r["receipt_expires_at"]))
		row["goal_status"], row["trusted_terminal"], row["receipt_expires_at"] = r["goal_status"], true, r["receipt_expires_at"]
		row["reason"] = "retained_receipt"
		if !exp.After(now) {
			row["action"], row["reason"] = "expire", "expired_receipt"
		} else if len(j.files) > 1 {
			row["action"] = "compact"
		}
		return row, nil
	}
	if j.state != nil {
		row["goal_status"] = j.state["goal_status"]
	}
	if !j.terminal() {
		return row, errors.New("Unresolved journal requires operation status/verify before maintenance")
	}
	row["trusted_terminal"] = true
	if j.result == nil {
		row["reason"] = "terminal_result_missing"
		row["message"] = "Retain checkpoint details until operation verify publishes a validated result"
	} else {
		row["action"], row["reason"] = "compact", "validated_terminal_journal"
	}
	return row, nil
}

func (j *journal) compactReceipt(now time.Time) (doc, error) {
	if !j.terminal() || j.result == nil || j.locked {
		return nil, errors.New("journal cannot be compacted without a durable terminal result")
	}
	r := j.result
	actions := list(j.plan["actions"])
	if actions == nil {
		actions = list(obj(j.plan["authorization"])["root_actions"])
	}
	verified := map[string]bool{}
	v := obj(r["verification"])
	final := obj(r["final_scope_verification"])
	for _, id := range list(v["verified_action_ids"]) {
		if nonempty(id) {
			verified[text(id)] = true
		}
	}
	ids := map[string]bool{}
	for _, a := range actions {
		if id := text(obj(a)["action_id"]); id != "" {
			ids[id] = true
		}
	}
	names := make([]string, 0, len(ids))
	for k := range ids {
		names = append(names, k)
	}
	sort.Strings(names)
	statuses := []any{}
	for _, id := range names {
		status := "not_verified"
		if verified[id] {
			status = "verified"
		}
		statuses = append(statuses, doc{"action_id": id, "status": status})
	}
	blockers := []any{}
	for _, raw := range list(r["blockers"]) {
		b := obj(raw)
		if b == nil {
			continue
		}
		compact := doc{}
		for _, k := range []string{"blocker_code", "scope", "action_id"} {
			if v, ok := b[k]; ok {
				compact[k] = v
			}
		}
		blockers = append(blockers, compact)
	}
	end := now.UTC().Truncate(time.Microsecond)
	date := func(t time.Time) string { return t.Format("2006-01-02T15:04:05.000000+00:00") }
	sub, phase := text(r["subcommand"]), text(r["phase"])
	if sub == "" {
		sub = "apply"
	}
	if phase == "" {
		phase = "finished"
	}
	out := doc{"schema_version": "larj.agent-receipt.v1", "source_subcommand": sub, "phase": phase, "operation_id": j.id,
		"plan_sha256": j.plan["plan_sha256"], "goal_status": r["goal_status"], "modified": r["modified"], "mutation_started": r["mutation_started"],
		"blockers": blockers, "counts": r["counts"], "action_statuses": statuses, "exact_goal_satisfied": v["all_satisfied"] == true,
		"full_scope_satisfied": final["all_satisfied"] == true, "full_scope_scan_complete": final["scan_complete"] == true,
		"completed_at": date(end), "receipt_expires_at": date(end.Add(7 * 24 * time.Hour))}
	if r["goal_status"] == "completed_with_residuals" && j.public().PreviouslyCompleted() {
		out["previously_completed"] = true
	}
	if e := j.compactIndexProof(out); e != nil {
		return nil, e
	}
	h, e := digest(out, "receipt_sha256")
	if e != nil {
		return nil, e
	}
	out["receipt_sha256"] = h
	return out, nil
}
