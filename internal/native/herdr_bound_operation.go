package native

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const hbSchema = "ratel.herdr-bound-preview.v1"
const hbWriteBlock = "herdr_frontend_and_native_exclusion_unqualified"

func hbBase(command, verb, id string) doc {
	return doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": command, "subcommand": verb, "operation_id": id,
		"goal_status": "blocked", "goal_satisfied": false, "mutation_started": false, "modified": false, "execution_supported": false, "blockers": []doc{}}
}
func hbFail(r doc, reason string, unknown bool) (any, int, bool) {
	r["goal_satisfied"] = false
	r["blockers"] = []doc{{"blocker_code": reason, "scope": "herdr", "severity": "error", "retryable": false}}
	if unknown || r["modified"] == true || r["mutation_started"] == true {
		r["goal_status"] = "unknown"
		return r, 1, true
	}
	r["goal_status"] = "blocked"
	return r, 3, true
}
func hbOptions(o options, allowed string) bool {
	a := strings.Fields("json format progress " + allowed)
	for k, v := range o {
		if len(v) != 0 && (!slices.Contains(a, k) || len(v) > 1) {
			return false
		}
	}
	return true
}
func hbEqual(a, b any) bool {
	x, e := legacy.CanonicalJSON(a)
	y, err := legacy.CanonicalJSON(b)
	return e == nil && err == nil && string(x) == string(y)
}
func hbPreviewObservation(path, engine, id string) (doc, error) {
	file, raw, e := hbFile(path, 1<<20, true)
	if e != nil {
		return nil, hbErr("binding_manifest_unverified")
	}
	m, e := parseHerdrManifest(raw)
	if e != nil {
		return nil, e
	}
	seen, e := hbObserve(m, engine, id)
	if e != nil {
		return nil, e
	}
	if len(seen["selected_panes"].([]doc)) == 0 {
		return nil, hbErr("bound_record_not_observed")
	}
	file["path"] = path
	seen["manifest_file"] = file
	return seen, nil
}
func hbOutSafe(path string, p doc) bool {
	if hostfs.Local(path) == "" {
		return false
	}
	excluded := []string{str(p["profile_root"])}
	for _, s := range p["native_stores"].([]doc) {
		b := hbObj(s["binding"])
		excluded = append(excluded, str(b["root"]))
		if q := str(b["agent_dir"]); q != "" {
			excluded = append(excluded, q)
		}
	}
	for _, root := range excluded {
		r, e := filepath.Rel(root, path)
		if e == nil && (r == "." || filepath.IsLocal(r)) {
			return false
		}
	}
	return true
}
func hbPlan(o options, verb string) (any, int, bool) {
	r := hbBase("delete", verb, "")
	if !hbOptions(o, "delete_action out client record_id engine herdr_bindings operation_id yes clients_closed timeout verify_timeout") || len(o["record_id"]) != 1 ||
		!slices.Contains([]string{"codex", "claude", "pi"}, val(o, "engine")) {
		return hbFail(r, "herdr_exact_engine_and_record_required", false)
	}
	id, engine, path := val(o, "record_id"), val(o, "engine"), val(o, "herdr_bindings")
	if !validID(id) || hostfs.Local(path) == "" {
		return hbFail(r, "herdr_exact_engine_and_record_required", false)
	}
	observed, e := hbPreviewObservation(path, engine, id)
	if e != nil {
		return hbFail(r, e.Error(), false)
	}
	r["bound_observation"] = observed
	if verb == "run" {
		return hbFail(r, hbWriteBlock, false)
	}
	op := val(o, "operation_id")
	if op == "" {
		var b [12]byte
		if _, e = rand.Read(b[:]); e != nil {
			return hbFail(r, "herdr_operation_id_unavailable", false)
		}
		op = "herdr-preview-" + hex.EncodeToString(b[:])
	}
	dest, e := legacy.PlanLocation(op, val(o, "out"))
	if e != nil || !hbOutSafe(dest, observed) {
		return hbFail(r, "herdr_preview_destination_unverified", false)
	}
	plan := doc{"schema_version": hbSchema, "document_type": "bound_reference_preview", "command": "delete", "subcommand": "plan", "goal_status": "ready", "goal_satisfied": false,
		"operation_id": op, "plan_path": dest, "execution_supported": false, "mutation_started": false, "modified": false, "actions": []doc{}, "child_batches": []doc{}, "blockers": []doc{}, "write_blocker": hbWriteBlock,
		"scope": doc{"client": "herdr", "record_ids": []string{id}, "engines": []string{engine}, "herdr_bindings": path}, "bound_observation": observed, "counts": doc{"selected_pane_count": len(observed["selected_panes"].([]doc)), "action_count": 0, "batch_count": 0}}
	again, e := hbPreviewObservation(path, engine, id)
	if e != nil || !hbEqual(observed, again) {
		return hbFail(r, "herdr_bound_projection_changed", false)
	}
	plan["plan_sha256"], e = legacy.PlanHash(plan)
	if e != nil {
		return hbFail(r, "herdr_preview_integrity_unverified", false)
	}
	if e = legacy.SavePlan(dest, plan); e != nil {
		return hbFail(r, "herdr_preview_publication_failed", false)
	}
	return plan, 0, true
}
func HerdrBoundOperation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	command, verb := words[0], val(o, "delete_action")
	if command == "delete" && (verb == "plan" || verb == "run") && val(o, "client") == "herdr" && val(o, "herdr_bindings") != "" {
		if len(o["record_id"]) == 0 && verb == "plan" {
			return nil, 0, false
		}
		return hbPlan(o, verb)
	}
	if command == "operation" && len(words) == 2 {
		verb = words[1]
	} else if command != "delete" || verb != "apply" {
		return nil, 0, false
	}
	if verb != "status" && verb != "verify" && verb != "apply" {
		return nil, 0, false
	}
	id, requested := val(o, "operation_id"), val(o, "plan")
	if id == "" {
		return nil, 0, false
	}
	path, e := legacy.PlanLocation(id, requested)
	if e != nil {
		return nil, 0, false
	}
	p, e := legacy.ReadPlan(path)
	scope := hbObj(p["scope"])
	if e != nil || scope["client"] != "herdr" {
		return nil, 0, false
	}
	if p["schema_version"] != hbSchema {
		return hbHistorical(command, verb, o, path, p)
	}
	r := hbBase(command, verb, id)
	r["plan_sha256"], r["plan_path"], r["scope"] = p["plan_sha256"], path, scope
	if id != p["operation_id"] || !hbOptions(o, "operation_id plan delete_action authorized_plan_sha256 clients_closed timeout verify_timeout") {
		return hbFail(r, "herdr_approval_mismatch", false)
	}
	if verb == "apply" {
		if val(o, "authorized_plan_sha256") != p["plan_sha256"] {
			return hbFail(r, "herdr_approval_mismatch", false)
		}
		return hbFail(r, hbWriteBlock, false)
	}
	if verb == "status" {
		r["goal_status"] = "ready"
		r["verification_scope"] = "recorded_preview"
		return r, 0, true
	}
	engines, ids := hbArray(scope["engines"]), hbArray(scope["record_ids"])
	if len(engines) != 1 || len(ids) != 1 {
		return hbFail(r, "herdr_exact_engine_and_record_required", true)
	}
	current, e := hbPreviewObservation(str(scope["herdr_bindings"]), str(engines[0]), str(ids[0]))
	if e != nil {
		return hbFail(r, e.Error(), true)
	}
	r["bound_observation"] = current
	if !hbEqual(current, p["bound_observation"]) {
		return hbFail(r, "herdr_bound_projection_changed", true)
	}
	r["goal_status"] = "ready"
	r["preview_revalidated"] = true
	r["verification_scope"] = "current_bound_references"
	return r, 0, true
}
