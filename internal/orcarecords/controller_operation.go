package orcarecords

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const controllerSchema = "ratel.orca-controller-preview.v1"
const controllerWriteBlock = "orca_controller_conditional_write_unavailable"

var controllerDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func controllerResult(command, verb, id string) doc {
	return doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": command, "subcommand": verb,
		"operation_id": id, "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false,
		"execution_supported": false, "scope": doc{}, "counts": doc{}, "blockers": []doc{}}
}

func controllerDeny(d doc, reason string, unknown bool) (any, int, bool) {
	d["blockers"] = []doc{{"blocker_code": reason, "scope": "orca_controller", "severity": "error", "retryable": false}}
	d["goal_satisfied"] = false
	if unknown || d["modified"] == true || d["mutation_started"] == true {
		d["goal_status"] = "unknown"
		return d, 1, true
	}
	d["goal_status"] = "blocked"
	return d, 3, true
}

func controllerOpts(o map[string][]string, verb string) bool {
	keys := strings.Fields("json format timeout verify_timeout progress operation_id operation_home orca_root client record_id orca_controller_only")
	switch verb {
	case "plan", "run":
		keys = append(keys, "delete_action", "out")
		if verb == "run" {
			keys = append(keys, "yes", "clients_closed")
		}
	case "apply":
		keys = append(keys, "delete_action", "plan", "authorized_plan_sha256", "clients_closed")
	case "status", "verify":
		keys = append(keys, "plan")
	default:
		return false
	}
	for k, values := range o {
		if len(values) > 0 && (!slices.Contains(keys, k) || k != "orca_controller_only" && len(values) > 1) {
			return false
		}
	}
	return last(o, "client") == "" || last(o, "client") == "orca"
}

func controllerPlan(verb string, o map[string][]string, d doc) (any, int, bool) {
	selection := o["orca_controller_only"]
	if !controllerOpts(o, verb) || last(o, "client") != "orca" || len(selection) != 2 || !validText(selection[0], 512) || !validText(selection[1], 512) || !sessionID.MatchString(last(o, "record_id")) || last(o, "operation_home") != "" {
		return controllerDeny(d, "orca_controller_exact_scope_required", false)
	}
	candidates, e := roots(o)
	if e != nil || len(candidates) != 1 {
		return controllerDeny(d, "orca_controller_one_physical_root_required", false)
	}
	s := controllerSelection{candidates[0], last(o, "record_id"), selection[0], selection[1]}
	snapshot, e := controllerObservation(s)
	if e != nil {
		return controllerDeny(d, e.Error(), false)
	}
	d["controller_observation"] = snapshot
	if snapshot["selected_ref_count"] == 0 {
		return controllerDeny(d, "orca_controller_session_not_found", false)
	}
	id := last(o, "operation_id")
	if id == "" {
		var nonce [8]byte
		if _, e := rand.Read(nonce[:]); e != nil {
			return controllerDeny(d, "orca_controller_operation_id_unavailable", false)
		}
		id = fmt.Sprintf("orca-%s-%x", time.Now().UTC().Format("20060102T150405"), nonce)
	}
	d["operation_id"] = id
	d["scope"] = doc{"client": "orca", "all_projects": false, "engines": []string{}, "projects": []string{},
		"record_ids": []string{s.sid}, "orca_controller_only": []string{s.environment, s.workspace}}
	d["counts"] = doc{"controller_reference_count": snapshot["selected_ref_count"], "action_count": 0, "batch_count": 0}
	if verb == "run" {
		return controllerDeny(d, controllerWriteBlock, false)
	}
	path, e := legacy.PlanLocation(id, last(o, "out"))
	if e != nil || hostfs.Local(path) == "" || samePath(s.root, path) || inDir(path, s.root) {
		return controllerDeny(d, "orca_controller_plan_destination_unverified", false)
	}
	p := doc{"schema_version": controllerSchema, "document_type": "orca_controller_preview", "operation_id": id, "plan_path": path, "goal_status": "ready",
		"scope": d["scope"], "counts": d["counts"], "ready_for": "inspect_controller_projection", "execution_supported": false,
		"capabilities":           doc{"orca": doc{"native_delete": false, "controller_write": false}},
		"controller_observation": snapshot, "actions": []doc{}, "child_batches": []doc{}, "blockers": []doc{}, "write_blocker": controllerWriteBlock}
	p["plan_sha256"], e = legacy.PlanHash(p)
	if e != nil {
		return controllerDeny(d, "orca_controller_plan_integrity_unverified", false)
	}
	again, e := controllerObservation(s)
	if e != nil || compact(again) != compact(snapshot) {
		return controllerDeny(d, "orca_controller_projection_changed", false)
	}
	if e = legacy.SavePlan(path, p); e != nil {
		return controllerDeny(d, "orca_controller_plan_publication_failed", false)
	}
	return p, 0, true
}

func asControllerDoc(v any) doc   { m, _ := v.(doc); return m }
func controllerItems(v any) []any { a, _ := v.([]any); return a }
func controllerList(v any, items ...string) bool {
	a, ok := v.([]any)
	if !ok || len(a) != len(items) {
		return false
	}
	for i, it := range items {
		if a[i] != it {
			return false
		}
	}
	return true
}

func controllerBound(p doc) (controllerSelection, doc, doc, bool) {
	fail := func() (controllerSelection, doc, doc, bool) { return controllerSelection{}, nil, nil, false }
	scope := asControllerDoc(p["scope"])
	pair := controllerItems(scope["orca_controller_only"])
	ids := controllerItems(scope["record_ids"])
	if !controllerFields(scope, "client", "all_projects", "engines", "projects", "record_ids", "orca_controller_only") || scope["client"] != "orca" || scope["all_projects"] != false || !controllerList(scope["engines"]) || !controllerList(scope["projects"]) || len(pair) != 2 || len(ids) != 1 ||
		!sessionID.MatchString(text(ids[0])) || !validText(pair[0], 512) || !validText(pair[1], 512) {
		return fail()
	}
	var owner, batch doc
	switch p["schema_version"] {
	case controllerSchema:
		if p["document_type"] != "orca_controller_preview" || p["execution_supported"] != false || p["ready_for"] != "inspect_controller_projection" || p["goal_status"] != "ready" || !controllerList(p["actions"]) || !controllerList(p["child_batches"]) {
			return fail()
		}
		owner = asControllerDoc(asControllerDoc(p["controller_observation"])["remote_owner"])
	case "larj.operation-plan.v2":
		actions, batches, stores := controllerItems(p["actions"]), controllerItems(p["child_batches"]), controllerItems(p["storages"])
		if p["document_type"] != "operation_plan" || len(actions) != 1 || len(batches) != 1 || len(stores) != 1 {
			return fail()
		}
		act := asControllerDoc(actions[0])
		batch = asControllerDoc(batches[0])
		store := asControllerDoc(stores[0])
		target := asControllerDoc(act["target"])
		payload := asControllerDoc(asControllerDoc(act["impact"])["external_action_payload"])
		evidence := asControllerDoc(payload["orca_frontend_evidence"])
		owner = asControllerDoc(evidence["remote_owner"])
		root, storage := text(owner["root"]), text(store["storage_id"])
		if act["kind"] != "delete_orca_frontend" || target["thread_id"] != ids[0] || payload["frontend_session_id"] != ids[0] || !controllerList(evidence["session_ids"], text(ids[0])) || batch["mutation_family"] != "delete_orca_frontend" ||
			!controllerList(batch["action_ids"], text(act["action_id"])) || storage == "" || root == "" || evidence["root"] != root || store["path"] != root || batch["location"] != root ||
			target["storage_id"] != storage || batch["storage_id"] != storage {
			return fail()
		}
	default:
		return fail()
	}
	s := controllerSelection{text(owner["root"]), text(ids[0]), text(pair[0]), text(pair[1])}
	if s.root == "" || hostfs.Local(s.root) != s.root || !controllerDigest.MatchString(text(owner["profile_id"])) || !controllerDigest.MatchString(text(owner["authority"])) || owner["controller_only"] != true || owner["sid"] != s.sid || owner["environment"] != s.environment || owner["workspace"] != s.workspace ||
		owner["host"] != controllerHost(s.environment) || present(owner, "request") || !controllerList(owner["deleted_native_ids"]) {
		return fail()
	}
	return s, owner, batch, true
}

// ControllerOperation writes only an immutable, explicitly non-executable
// inspection document. It has no transport, native provider, or profile writer.
func ControllerOperation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	cmd, verb := words[0], ""
	switch {
	case cmd == "delete":
		verb = last(o, "delete_action")
	case cmd == "operation" && len(words) == 2:
		verb = words[1]
	default:
		return nil, 0, false
	}
	requested := len(o["orca_controller_only"]) != 0
	id := last(o, "operation_id")
	d := controllerResult(cmd, verb, id)
	if cmd == "delete" && (verb == "plan" || verb == "run") {
		if !requested {
			return nil, 0, false
		}
		return controllerPlan(verb, o, d)
	}
	if verb != "apply" && verb != "status" && verb != "verify" {
		return nil, 0, false
	}
	path, e := legacy.PlanLocation(id, last(o, "plan"))
	var plan doc
	if e == nil {
		plan, e = legacy.ReadPlan(path)
	}
	if e != nil || plan["schema_version"] != controllerSchema && !present(asControllerDoc(plan["scope"]), "orca_controller_only") {
		if requested {
			return controllerDeny(d, "orca_controller_approval_mismatch", false)
		}
		return nil, 0, false
	}
	if plan["operation_id"] != id {
		return controllerDeny(d, "orca_controller_approval_mismatch", false)
	}
	s, owner, batch, ok := controllerBound(plan)
	if !ok {
		return controllerDeny(d, "orca_controller_exact_scope_required", false)
	}
	d["plan_sha256"], d["plan_path"], d["scope"], d["counts"] = plan["plan_sha256"], path, plan["scope"], plan["counts"]
	old := plan["schema_version"] != controllerSchema
	var status doc
	statusCode := 0
	if old {
		st, rc := legacy.Run([]string{"operation", "status"}, map[string][]string{"operation_id": {id}, "plan": {path}})
		status = asControllerDoc(st)
		statusCode = rc
		if status["plan_sha256"] != plan["plan_sha256"] {
			return controllerDeny(d, "orca_controller_historical_journal_unverified", true)
		}
		for _, k := range []string{"modified", "mutation_started", "batches"} {
			if present(status, k) {
				d[k] = status[k]
			}
		}
		d["historical_goal_status"] = status["goal_status"]
		if status["goal_status"] == "unknown" {
			if child, e := legacy.ChildDocument(plan, batch); e == nil {
				m, h := legacy.ContendedBatchFacts(s.root, text(child["operation_id"]), text(child["plan_sha256"]))
				d["modified"] = d["modified"] == true || m
				d["mutation_started"] = d["mutation_started"] == true || h
			}
		}
	}
	if !controllerOpts(o, verb) || len(o["record_id"]) > 0 && last(o, "record_id") != s.sid ||
		requested && !slices.Equal(o["orca_controller_only"], []string{s.environment, s.workspace}) {
		return controllerDeny(d, "orca_controller_exact_scope_required", false)
	}
	for _, name := range []string{"orca_root", "operation_home"} {
		if v := last(o, name); v != "" && (hostfs.Local(v) == "" || legacy.PathSpelling(filepath.Clean(v)) != legacy.PathSpelling(s.root)) {
			return controllerDeny(d, "orca_controller_physical_root_mismatch", false)
		}
	}
	if verb == "apply" && last(o, "authorized_plan_sha256") != plan["plan_sha256"] {
		return controllerDeny(d, "orca_controller_approval_mismatch", false)
	}
	if verb == "status" {
		if old {
			d["goal_status"], d["goal_satisfied"], d["blockers"] = status["goal_status"], status["goal_satisfied"], status["blockers"]
			d["verification_scope"] = "historical_child_journal"
			return d, statusCode, true
		}
		d["verification_scope"] = "recorded_preview"
		d["goal_status"] = "ready"
		return d, 0, true
	}
	if verb == "apply" {
		return controllerDeny(d, controllerWriteBlock, false)
	}
	physical, e := controllerRootID(s.root)
	if e != nil || physical != owner["profile_id"] {
		return controllerDeny(d, "orca_controller_physical_root_mismatch", true)
	}
	current, e := controllerObservation(s)
	if e != nil {
		return controllerDeny(d, e.Error(), true)
	}
	again, e := controllerObservation(s)
	if e != nil || compact(again) != compact(current) {
		return controllerDeny(d, "orca_controller_projection_changed", true)
	}
	d["controller_observation"] = current
	if compact(asControllerDoc(current["remote_owner"])) != compact(owner) {
		return controllerDeny(d, "orca_controller_pairing_changed", true)
	}
	if old {
		d["verification_scope"] = "current_controller_projection"
		return controllerDeny(d, "orca_controller_legacy_completion_unverified", true)
	}
	if compact(current) != compact(plan["controller_observation"]) {
		return controllerDeny(d, "orca_controller_projection_changed", true)
	}
	d["goal_status"] = "ready"
	d["preview_revalidated"] = true
	d["verification_scope"] = "current_controller_projection"
	return d, 0, true
}
