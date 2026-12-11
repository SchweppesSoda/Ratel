package remote

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

func sessionMap(v any) object                 { m, _ := v.(map[string]any); return m }
func sessionItems(m object, key string) []any { x, _ := m[key].([]any); return x }
func sessionOwnerMatches(q, before object, hostname string) bool {
	after, e := owner(q, hostname)
	return e == nil && digest(after) == digest(before)
}
func loadEnvelope(path string) (object, error) {
	info, _, e := inspectPath(path, false)
	if e != nil {
		return nil, e
	}
	raw, e := hostfs.ReadMetadata(path, info, maxRequest)
	if e != nil {
		return nil, e
	}
	return decode(raw)
}
func publishEnvelope(path string, envelope object) error {
	dir := filepath.Dir(path)
	// The frozen plan was already published in this manager's verified plans
	// directory. Only its one named remote-bindings child may be created.
	parent := filepath.Dir(dir)
	leave, e := hostfs.FenceDirectory(parent)
	if e != nil {
		return e
	}
	defer leave()
	if _, _, e = inspectPath(parent, true); e != nil {
		return e
	}
	if e = os.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
		return e
	}
	_, id, e := inspectPath(dir, true)
	if e != nil {
		return e
	}
	raw, e := canonical(envelope)
	if e != nil {
		return e
	}
	_, e = hostfs.PublishNew(path, id, append(raw, '\n'))
	if e != nil {
		return e
	}
	observed, e := loadEnvelope(path)
	if e != nil || digest(observed) != digest(envelope) {
		return errors.New("remote_envelope_publication_unverified")
	}
	return nil
}
func sessionCoverage(plan, identity object, recordID string) (object, object, error) {
	fail := errors.New("remote_exact_native_action_required")
	engine, root := str(identity["client"]), str(identity["root"])
	scope := sessionMap(plan["scope"])
	ids := sessionItems(scope, "record_ids")
	if plan["schema_version"] != "larj.operation-plan.v1" || plan["document_type"] != "operation_plan" || plan["goal_status"] != "ready" || len(sessionItems(plan, "blockers")) != 0 || len(ids) != 1 || str(ids[0]) == "" || scope["client"] != engine || scope["all_projects"] != false || len(sessionItems(scope, "projects")) != 0 || len(sessionItems(scope, "engines")) != 0 {
		return nil, nil, fail
	}
	record := str(ids[0])
	if recordID != "" && recordID != record {
		return nil, nil, fail
	}
	actions, stores := sessionItems(plan, "actions"), sessionItems(plan, "storages")
	if len(actions) != 1 || len(stores) != 1 {
		return nil, nil, fail
	}
	a := sessionMap(actions[0])
	impact := sessionMap(a["impact"])
	target := sessionMap(a["target"])
	storage := sessionMap(stores[0])
	payload := sessionMap(impact["external_action_payload"])
	if a["kind"] != "delete_"+engine+"_session" || target["thread_id"] != record || storage["storage_id"] != target["storage_id"] || payload["session_id"] != record || len(sessionItems(impact, "frontend_reference_evidence")) > 0 || len(sessionItems(impact, "frontend_session_evidence")) > 0 || len(sessionItems(impact, "descendant_thread_ids")) > 0 {
		return nil, nil, fail
	}
	affected := sessionItems(impact, "affected_thread_ids")
	if len(affected) != 1 || affected[0] != record {
		return nil, nil, fail
	}
	locator := record
	physical := str(storage["path"])
	if engine == "pi" {
		physical = str(payload["session_root"])
		locator = str(payload["path"])
		if legacy.PathSpelling(str(payload["pi_root"])) != legacy.PathSpelling(str(identity["agent_dir"])) || legacy.PathSpelling(str(storage["path"])) != legacy.PathSpelling(str(identity["agent_dir"])) {
			return nil, nil, errors.New("remote_pi_agent_directory_mismatch")
		}
		rel, e := filepath.Rel(root, locator)
		if e != nil || !filepath.IsLocal(rel) || rel == "." || hostfs.Local(locator) == "" {
			return nil, nil, errors.New("remote_native_locator_unverified")
		}
	} else if legacy.PathSpelling(str(payload["config_dir"])) != legacy.PathSpelling(root) {
		return nil, nil, errors.New("remote_native_root_mismatch")
	}
	if legacy.PathSpelling(physical) != legacy.PathSpelling(root) {
		return nil, nil, errors.New("remote_native_root_mismatch")
	}
	return object{"completion_scope": "provider_native", "native_locator": locator, "record_id": record, "native_ids": []string{record}}, a, nil
}
func localSessionCommand(words []string, opts map[string][]string) (object, int) {
	payload, c, h := records.Operation(words, opts)
	r := sessionMap(payload)
	if !h || r == nil {
		return object{"goal_status": "blocked", "error": "local_session_plan_needs_its_original_provider"}, 1
	}
	return r, c
}
func sessionWorker(q, identity object, hostname string) (object, int) {
	verb, client := str(q["verb"]), str(q["client"])
	if has(q, "cindy_hosted") || has(q, "controller_approval") || has(q, "provider_only") || has(identity, "cindy_ssh_provider") || q["frontend_only"] == true || q["bindings"] != nil || q["codex_bin"] != nil {
		return refused(q, "remote_frontend_or_executor_binding_required"), 1
	}
	root, agent := str(identity["root"]), str(identity["agent_dir"])
	record := str(q["record_id"])
	id := str(q["operation_id"])
	binding := object{"protocol": protocol, "destination": q["destination"], "owner": identity}
	if verb == "plan" {
		items, e := records.Remote(client, root, agent)
		if e != nil {
			return refused(q, "remote_native_inventory_incomplete"), 1
		}
		matches := 0
		for _, item := range items {
			if item["record_id"] == record {
				matches++
			}
		}
		if matches != 1 {
			return refused(q, "remote_exact_record_not_found"), 1
		}
		if !sessionOwnerMatches(q, identity, hostname) {
			return refused(q, "remote_owner_changed"), 1
		}
		o := map[string][]string{"delete_action": {"plan"}, "client": {client}, "record_id": {record}}
		if client == "pi" {
			o["pi_agent_dir"] = []string{agent}
			o["pi_session_dir"] = []string{root}
		} else {
			o["claude_config_dir"] = []string{root}
		}
		r, c := localSessionCommand([]string{"delete"}, o)
		if c != 0 || r["goal_status"] != "ready" {
			binding["goal_status"] = "blocked"
			binding["result"] = r
			return binding, 1
		}
		id = str(r["operation_id"])
	}
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		return refused(q, "remote_frozen_scope_invalid"), 1
	}
	plan, e := legacy.ReadPlan(path)
	if e != nil || plan["operation_id"] != id {
		return refused(q, "remote_frozen_scope_invalid"), 1
	}
	pathFromPlan := str(plan["plan_path"])
	if pathFromPlan != "" && legacy.PathSpelling(pathFromPlan) != legacy.PathSpelling(path) {
		return refused(q, "remote_frozen_scope_invalid"), 1
	}
	coverage, action, e := sessionCoverage(plan, identity, record)
	if e != nil {
		return refused(q, e.Error()), 1
	}
	envelope := object{"protocol": protocol, "destination": q["destination"], "owner": identity, "operation_id": id, "plan_sha256": plan["plan_sha256"], "codex_runtime": nil}
	approval := digest(envelope)
	envelopePath := filepath.Join(filepath.Dir(path), "remote-bindings", filepath.Base(path))
	if !sessionOwnerMatches(q, identity, hostname) {
		return refused(q, "remote_owner_changed"), 1
	}
	if verb == "plan" {
		if e = publishEnvelope(envelopePath, envelope); e != nil {
			return refused(q, "remote_envelope_publication_unverified"), 1
		}
	} else {
		stored, e := loadEnvelope(envelopePath)
		if e != nil {
			return refused(q, "remote_plan_approval_mismatch"), 1
		}
		if q["approval"] != digest(stored) {
			return refused(q, "remote_plan_approval_mismatch"), 1
		}
		if digest(stored) != approval {
			return refused(q, "remote_operation_owner_mismatch"), 1
		}
	}
	binding["operation_id"] = id
	binding["approval"] = approval
	binding["plan_sha256"] = plan["plan_sha256"]
	binding["scope"] = plan["scope"]
	binding["plan_path_on_owner"] = path
	for k, v := range coverage {
		binding[k] = v
	}
	if verb == "plan" {
		impact := sessionMap(action["impact"])
		binding["actions"] = []object{{"kind": action["kind"], "target": action["target"], "affected_thread_ids": impact["affected_thread_ids"], "descendant_thread_ids": []string{}, "artifact_paths": impact["external_artifact_paths"], "resource_path": impact["resource_path"]}}
		binding["storages"] = plan["storages"]
		binding["goal_status"] = "ready"
		return binding, 0
	}
	opts := map[string][]string{"operation_id": {id}, "plan": {path}}
	word := []string{"operation", verb}
	if verb == "verify" {
		status, c := localSessionCommand([]string{"operation", "status"}, opts)
		if c != 0 || status["plan_sha256"] != plan["plan_sha256"] || status["mutation_started"] != true {
			binding["goal_status"] = "unknown"
			binding["error"] = "native_receipt_unverified"
			binding["result"] = status
			return binding, 1
		}
	}
	if verb == "apply" {
		if q["clients_closed"] != true {
			return refused(q, "clients_closed_ack_required"), 1
		}
		word = []string{"delete"}
		opts["delete_action"] = []string{"apply"}
		opts["clients_closed"] = []string{"true"}
		opts["authorized_plan_sha256"] = []string{str(plan["plan_sha256"])}
	}
	if !sessionOwnerMatches(q, identity, hostname) {
		return refused(q, "remote_owner_changed"), 1
	}
	r, c := localSessionCommand(word, opts)
	binding["goal_status"] = r["goal_status"]
	binding["result"] = r
	if !sessionOwnerMatches(q, identity, hostname) {
		binding["goal_status"] = "unknown"
		binding["error"] = "remote_owner_changed"
		return binding, 1
	}
	if verb == "verify" && r["goal_status"] == "complete" {
		if r["modified"] != true || r["mutation_started"] != true || r["plan_sha256"] != plan["plan_sha256"] {
			binding["goal_status"] = "unknown"
			binding["error"] = "native_receipt_unverified"
			return binding, 1
		}
		// A compact receipt is a historical fact. Remote completion of a
		// verification additionally requires a fresh provider absence proof.
		items, e := records.Remote(client, root, agent)
		if e != nil {
			binding["goal_status"] = "unknown"
			binding["error"] = "native_inventory_unverified"
			return binding, 1
		}
		for _, v := range items {
			if v["record_id"] == coverage["record_id"] {
				binding["goal_status"] = "completed_with_residuals"
				binding["error"] = "native_record_present"
				return binding, 1
			}
		}
		if r["retained_completion_receipt"] == true && r["fresh_native_verification"] != true {
			binding["goal_status"] = "unknown"
			binding["error"] = "full_native_manifest_requires_original_journal"
			return binding, 1
		}
	}
	return binding, c
}
