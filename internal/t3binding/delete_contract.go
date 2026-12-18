package t3binding

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const serverDeleteKind = "delete_t3code_server_thread"

var deleteCommandID = regexp.MustCompile(`^larj-delete-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var deletionMessages = map[string]string{
	"t3code_cascade_outside_selection":        "T3 can issue :cascade: commands for live side chats and nested subagents. The current projection includes unselected thread IDs.",
	"t3code_cascade_scope_unfrozen":           "The current projection does not establish a deletion-time precondition for the exact approved cascade. T3 can generate :cascade: commands for newly attached nested threads.",
	"t3code_legacy_cascade_scope_unfrozen":    "The v1 approval freezes one thread and checks outgoing fork side chats. It does not bind the reachable nested threads or their :cascade: command IDs.",
	"t3code_cascade_verification_unavailable": "The original approval did not freeze the pre-delete nested set. The current rows and matching :cascade: events cannot prove that every unselected thread survived.",
	"t3code_cascade_event_outside_approval":   "The current projection contains a thread.deleted event for another thread with the original command ID or one of its exact cascade suffixes.",
	"t3code_cascade_projection_unverified":    "The selected T3 lineage and its live cascade could not be read from one qualified local projection.",
	"t3code_cascade_scope_mismatch":           "The requested T3 scope does not match a local built-in thread operation.",
	"t3code_cascade_approval_mismatch":        "The operation ID, plan integrity or supplied approval SHA does not match the original T3 plan.",
}

func deleteBlock(code string) object {
	return object{"blocker_code": code, "scope": "operation", "severity": "error", "retryable": false, "message": deletionMessages[code]}
}
func deleteResponse(command, verb, id string) object {
	if id == "" {
		id = "unaccepted"
	}
	return object{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": command,
		"subcommand": verb, "operation_id": id, "scope": object{}, "counts": object{}, "goal_status": "blocked", "goal_satisfied": false,
		"mutation_started": false, "modified": false, "blockers": []object{}}
}
func denyDeletion(d object, code string) (any, int, bool) {
	d["blockers"] = []object{deleteBlock(code)}
	d["goal_satisfied"] = false
	d["goal_status"] = "blocked"
	if d["mutation_started"] == true || d["modified"] == true || d["historical_goal_status"] == "unknown" {
		d["goal_status"] = "unknown"
		return d, 1, true
	}
	return d, 3, true
}

func localDeleteOptions(o map[string][]string, verb string) bool {
	keys := strings.Fields("json format progress timeout verify_timeout operation_id t3code_root client record_id operation_home")
	switch verb {
	case "plan", "run":
		keys = append(keys, "delete_action", "t3code_only", "out")
		if verb == "run" {
			keys = append(keys, "yes", "clients_closed")
		}
	case "apply":
		keys = append(keys, "delete_action", "t3code_only", "plan", "authorized_plan_sha256", "clients_closed")
	case "status", "verify":
		keys = append(keys, "plan")
	default:
		return false
	}
	for k, vals := range o {
		if len(vals) != 0 && !slices.Contains(keys, k) {
			return false
		}
	}
	return len(o["t3code_root"]) <= 1 && (option(o, "client") == "" || option(o, "client") == "t3code")
}

func deleteProfile(value string) (string, error) {
	if value != "" {
		return ordinary(value)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	base := filepath.Join(home, ".t3")
	if v, ok := os.LookupEnv("T3CODE_HOME"); ok {
		base, err = envHome(v, home)
		if err != nil {
			return "", err
		}
	}
	return ordinary(base)
}

func diagnoseNew(d object, verb string, o map[string][]string) (any, int, bool) {
	ids := o["record_id"]
	if !localDeleteOptions(o, verb) || option(o, "client") != "t3code" || len(ids) == 0 || len(ids) > maxRows || verb == "plan" && len(ids) != 1 {
		return denyDeletion(d, "t3code_cascade_scope_mismatch")
	}
	selected := map[string]bool{}
	for _, id := range ids {
		if !valid(id) || selected[id] {
			return denyDeletion(d, "t3code_cascade_scope_mismatch")
		}
		selected[id] = true
	}
	d["scope"] = object{"client": "t3code", "t3code_only": true, "record_ids": ids, "projects": []string{}, "all_projects": false, "engines": []string{}}
	root, err := deleteProfile(option(o, "t3code_root"))
	if err != nil {
		return denyDeletion(d, "t3code_cascade_projection_unverified")
	}
	if supplied := option(o, "operation_home"); supplied != "" && (clean(supplied) == "" || !sameLocation(root, supplied)) {
		return denyDeletion(d, "t3code_cascade_scope_mismatch")
	}
	rows, err := cascadeSnapshot(root, ids, "")
	if err != nil {
		return denyDeletion(d, "t3code_cascade_projection_unverified")
	}
	d["cascade_observation"] = rows
	outside := false
	for _, row := range rows {
		if row["selected_projection"] != "live" {
			return denyDeletion(d, "t3code_cascade_projection_unverified")
		}
		others, _ := row["current_cascade_thread_ids"].([]string)
		for _, id := range others {
			if !selected[id] {
				outside = true
			}
		}
	}
	if outside {
		return denyDeletion(d, "t3code_cascade_outside_selection")
	}
	return denyDeletion(d, "t3code_cascade_scope_unfrozen")
}

func asObject(v any) object { m, _ := v.(map[string]any); return m }
func onlyObject(v any) object {
	xs, _ := v.([]any)
	if len(xs) != 1 {
		return nil
	}
	return asObject(xs[0])
}
func singleID(v any, id string) bool { xs, _ := v.([]any); return len(xs) == 1 && xs[0] == id }

type oldDeletion struct {
	root, id, command string
	evidence, child   object
}

func oldDeletePlan(p object) (oldDeletion, bool) {
	var v oldDeletion
	scope := asObject(p["scope"])
	a, b, s := onlyObject(p["actions"]), onlyObject(p["child_batches"]), onlyObject(p["storages"])
	impact := asObject(a["impact"])
	ev := asObject(asObject(impact["external_action_payload"])["t3code_server_evidence"])
	id, root, cmd := str(ev["thread_id"]), str(ev["root"]), str(ev["command_id"])
	binding := asObject(a["binding"])
	sid, aid := str(s["storage_id"]), str(a["action_id"])
	if p["document_type"] != "operation_plan" || p["schema_version"] != "larj.operation-plan.v1" ||
		scope["client"] != "t3code" || scope["t3code_only"] != true || !singleID(scope["record_ids"], id) ||
		scope["all_projects"] != false || !reflect.DeepEqual(scope["projects"], []any{}) || !reflect.DeepEqual(scope["engines"], []any{}) ||
		!valid(id) || clean(root) == "" || ev["schema_version"] != "larj.t3code-server-delete.v1" || !deleteCommandID.MatchString(cmd) ||
		ev["deletion_semantics"] != "t3_soft_delete" || ev["provider_history"] != "preserved" || ev["worktree_policy"] != "detach_and_preserve" ||
		a["kind"] != serverDeleteKind || b["mutation_family"] != serverDeleteKind || aid == "" || sid == "" || aid != str(binding["action_id"]) ||
		!singleID(impact["affected_thread_ids"], id) || !singleID(binding["affected_thread_ids"], id) ||
		!reflect.DeepEqual(impact, binding["impact"]) || !singleID(b["action_ids"], str(a["action_id"])) ||
		asObject(a["target"])["thread_id"] != id || asObject(a["target"])["storage_id"] != sid ||
		b["storage_id"] != sid || s["path"] != root || b["location"] != root || asObject(ev["before"])["thread_id"] != id {
		return v, false
	}
	child, err := legacy.ChildDocument(p, b)
	if err != nil {
		return v, false
	}
	return oldDeletion{root, id, cmd, ev, child}, true
}

func (v oldDeletion) boundProjection() bool {
	info, err := observe(v.root, "dir")
	if err != nil {
		return false
	}
	id, err := proof(v.root, info)
	numbers, _ := v.evidence["root_identity"].([]any)
	if err != nil || len(numbers) != 2 {
		return false
	}
	dev, a := numbers[0].(json.Number)
	ino, b := numbers[1].(json.Number)
	if !a || !b || fmt.Sprint(id.Device) != dev.String() || id.File != ino.String() {
		return false
	}
	raw, _, err := readRes(filepath.Join(v.root, "userdata", "environment-id"), 256, true)
	return err == nil && valid(v.evidence["environment_id"]) && strings.TrimSpace(string(raw)) == v.evidence["environment_id"]
}

func (v oldDeletion) observe(d object) {
	if !v.boundProjection() {
		d["cascade_observation_status"] = "physical_root_or_environment_unverified"
		return
	}
	rows, err := cascadeSnapshot(v.root, []string{v.id}, v.command)
	if err == nil && v.boundProjection() {
		d["cascade_observation"] = rows
		d["cascade_observation_status"] = "observed"
	} else {
		d["cascade_observation_status"] = "projection_unverified"
	}
}

// DeleteOperation only reports scope and existing checkpoints. It has no
// product invocation or write path, even for an original, hash-valid approval.
func DeleteOperation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	cmd, verb := words[0], ""
	switch {
	case cmd == "delete":
		verb = option(o, "delete_action")
	case cmd == "operation" && len(words) == 2:
		verb = words[1]
	default:
		return nil, 0, false
	}
	flag := option(o, "t3code_only") == "true"
	id := option(o, "operation_id")
	d := deleteResponse(cmd, verb, id)
	if cmd == "delete" && (verb == "plan" || verb == "run") {
		if !flag {
			return nil, 0, false
		}
		return diagnoseNew(d, verb, o)
	}
	if verb != "apply" && verb != "status" && verb != "verify" {
		return nil, 0, false
	}
	path, err := legacy.PlanLocation(id, option(o, "plan"))
	var p object
	if err == nil {
		p, err = legacy.ReadPlan(path)
	}
	if err != nil || asObject(p["scope"])["t3code_only"] != true {
		if flag {
			return denyDeletion(d, "t3code_cascade_approval_mismatch")
		}
		return nil, 0, false
	}
	if p["operation_id"] != id {
		return denyDeletion(d, "t3code_cascade_approval_mismatch")
	}
	v, ok := oldDeletePlan(p)
	if !ok {
		return denyDeletion(d, "t3code_cascade_scope_mismatch")
	}
	d["scope"], d["plan_sha256"], d["plan_path"], d["counts"] = p["scope"], p["plan_sha256"], p["plan_path"], p["counts"]
	// Status is evidence from the original child journal. It remains visible
	// separately from the present-day projection and its incomplete history.
	status, rc := legacy.Run([]string{"operation", "status"}, map[string][]string{"operation_id": {id}, "plan": {path}})
	st := asObject(status)
	if st["plan_sha256"] != p["plan_sha256"] {
		d["goal_status"] = "unknown"
		d["blockers"] = []object{deleteBlock("t3code_cascade_approval_mismatch")}
		return d, 1, true
	}
	for _, k := range []string{"modified", "mutation_started", "batches"} {
		if st[k] != nil {
			d[k] = st[k]
		}
	}
	if st["goal_status"] == "unknown" {
		m, s := legacy.ContendedBatchFacts(v.root, str(v.child["operation_id"]), str(v.child["plan_sha256"]))
		d["modified"] = d["modified"] == true || m
		d["mutation_started"] = d["mutation_started"] == true || s
	}
	d["historical_goal_status"] = st["goal_status"]
	if !localDeleteOptions(o, verb) || len(o["record_id"]) > 0 && (len(o["record_id"]) != 1 || o["record_id"][0] != v.id) {
		return denyDeletion(d, "t3code_cascade_scope_mismatch")
	}
	for _, k := range []string{"t3code_root", "operation_home"} {
		if given := option(o, k); given != "" && (clean(given) == "" || !sameLocation(given, v.root)) {
			return denyDeletion(d, "t3code_cascade_scope_mismatch")
		}
	}
	if verb == "status" {
		d["goal_status"], d["goal_satisfied"], d["blockers"] = st["goal_status"], st["goal_satisfied"], st["blockers"]
		d["verification_scope"] = "historical_child_journal"
		return d, rc, true
	}
	if verb == "apply" && option(o, "authorized_plan_sha256") != p["plan_sha256"] {
		return denyDeletion(d, "t3code_cascade_approval_mismatch")
	}
	v.observe(d)
	if verb == "apply" {
		return denyDeletion(d, "t3code_legacy_cascade_scope_unfrozen")
	}
	d["goal_status"] = "unknown"
	blocks := []object{deleteBlock("t3code_cascade_verification_unavailable")}
	if rows, ok := d["cascade_observation"].([]object); ok && len(rows) == 1 {
		if others, _ := rows[0]["other_thread_deleted_event_ids"].([]string); len(others) != 0 {
			blocks = append(blocks, deleteBlock("t3code_cascade_event_outside_approval"))
		}
	}
	d["blockers"] = blocks
	return d, 1, true
}
