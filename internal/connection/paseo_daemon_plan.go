package connection

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func paseoOpArg(o map[string][]string, k string) string {
	if v := o[k]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}
func paseoHash(value any) string {
	raw, e := legacy.CanonicalJSON(value)
	if e != nil {
		return ""
	}
	return hash(raw)
}
func paseoScope(id string) doc {
	return doc{"client": "paseo", "paseo_only": true, "all_projects": false, "projects": []string{}, "engines": []string{}, "record_ids": []string{id}}
}
func paseoEngine(provider string) string {
	switch provider {
	case "codex", "claude", "pi":
		return provider
	}
	return "unsupported:" + strings.ReplaceAll(strings.ToLower(provider), "_", "-")
}

func paseoAction(ev doc) (doc, doc) {
	id, root := str(ev["agent_id"]), str(ev["root"])
	sid := "storage-" + hash([]byte(root))[:16]
	aid := paseoDelete + ":" + paseoHash([]string{root, id})[:32]
	proof := paseoHash(ev)
	impact := doc{"owner_client": "paseo", "owner_process_root": root, "external_engine": paseoEngine(str(ev["provider"])), "external_storage_root": root, "affected_thread_ids": []string{id}, "resource_path": root, "frontend_references_preserved": false, "external_action_payload": doc{"paseo_daemon_evidence": ev}}
	for _, k := range strings.Fields("conversation_metadata_fingerprints descendant_thread_ids desktop_database_paths desktop_global_state_paths external_artifact_paths frontend_database_paths frontend_project_database_paths frontend_project_evidence frontend_reference_evidence frontend_session_database_paths frontend_session_evidence indexed_thread_ids legacy_residual_thread_ids relation_database_paths relation_evidence rollout_paths rollout_state_fingerprints") {
		impact[k] = []any{}
	}
	for _, k := range strings.Fields("descendant_thread_count desktop_catalog_record_count desktop_global_state_reference_count external_artifact_count frontend_reference_count frontend_residual_count index_record_count legacy_residual_line_count rollout_file_count") {
		impact[k] = 0
	}
	target := doc{"storage_id": sid, "thread_id": id}
	bind := doc{"action_id": aid, "affected_thread_ids": []string{id}, "capability": doc{"implemented": true, "kind": paseoDelete, "mutation_family": paseoDelete, "requires_clients_closed": false, "verifies_by": "exact_paseo_agent_absent_from_daemon_and_registry"}, "impact": impact, "kind": paseoDelete, "observation_ids": []any{}, "snapshot_fingerprint": proof, "storage_id": sid, "thread_id": id}
	action := doc{"action_id": aid, "available": true, "binding": bind, "classification": "unverified", "impact": impact, "kind": paseoDelete, "observation_ids": []any{}, "requires_explicit_selection": true, "resource": doc{"kind": "conversation", "target": target}, "risk": "high", "snapshot_fingerprint": proof, "target": target}
	return action, doc{"storage_id": sid, "label": "Paseo daemon", "path": root, "scan_status": "ok", "errors": []any{}}
}
func paseoBatch(id string, ev, action, store doc) doc {
	root := str(ev["root"])
	sid := str(store["storage_id"])
	return doc{"action_count": 1, "action_ids": []any{action["action_id"]}, "batch_id": sid + ":" + paseoDelete + ":" + root, "child_operation_id": id + "-1", "engine": paseoEngine(str(ev["provider"])), "location": root, "mutation_family": paseoDelete, "project": nil, "project_paths": []any{}, "resource_key": []string{root}, "storage_id": sid}
}
func paseoParent(ev doc, operationID, path string) doc {
	action, store := paseoAction(ev)
	engine := paseoEngine(str(ev["provider"]))
	cap := doc{"blocker_codes": []string{}, "blockers": []any{}, "client": "paseo", "engine": engine, "frontend_project_delete": false, "frontend_reference_delete": false, "frontend_session_delete": true, "inventory": true, "mode": "partial", "native_delete": false, "reason": "Exact local built-in deletion; provider history preserved", "remote_delete": false, "verify": true}
	empty := []any{}
	scan := doc{"platforms": []string{"paseo"}, "storages": empty, "records": empty, "evidence": empty, "failures": empty}
	parent := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "operation_id": operationID, "plan_path": path, "scope": paseoScope(str(ev["agent_id"])), "storages": []any{store}, "actions": []any{action}, "child_batches": []any{paseoBatch(operationID, ev, action, store)}, "capabilities": doc{engine: cap}, "cleanup_plan_fingerprint": action["snapshot_fingerprint"], "snapshot_id": "snapshot:v1:" + paseoHash(scan), "counts": doc{"action_count": 1, "batch_count": 1, "blocked_count": 0}, "blockers": empty, "goal_status": "ready", "related_stores": doc{"magpie": doc{"included": false, "scope": "excluded", "excluded": []string{"other_profiles", "request_archives", "remote_sync_and_backups", "webview_and_os_caches"}}}}
	if ev["schema_version"] == paseoFileEvidence {
		action["available"] = false
		obj(obj(action["binding"])["capability"])["implemented"] = false
		cap["frontend_session_delete"] = false
		cap["mode"] = "inventory_only"
		cap["reason"] = "The local daemon does not support removal conditional on the frozen registry file identity."
		cap["blocker_codes"] = []string{paseoNoConditional}
		parent["goal_status"] = "blocked"
		parent["counts"].(doc)["blocked_count"] = 1
		parent["blockers"] = []doc{paseoBlock(code(paseoNoConditional))}
	}
	return parent
}

type paseoApproved struct {
	ev, child, parent                 doc
	root, id, aid, childID, childHash string
}

func validPaseoFileID(v any) bool {
	parts, ok := v.([]any)
	if !ok || len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		n, ok := part.(json.Number)
		if !ok {
			return false
		}
		val, valid := new(big.Int).SetString(n.String(), 10)
		if !valid || val.Sign() < 0 || val.BitLen() > 128 {
			return false
		}
	}
	return true
}

func validPaseoRuntime(ev doc) bool {
	parts, ok := ev["runtime"].([]any)
	if !ok || len(parts) != 3 || !validPaseoFileID(ev["root_identity"]) {
		return false
	}
	for i, name := range []string{"Paseo.exe", paseoArchive, paseoRunner} {
		p := obj(parts[i])
		size, hasSize := intValue(p["size"])
		mode, hasMode := intValue(p["mode"])
		_, hasMtime := intValue(p["mtime_ns"])
		if len(p) != 6 || p["path"] != name || !validPaseoFileID(p["identity"]) || !hasSize || size < 1 || size > 512<<20 || !hasMode || mode < 0 || mode > 07777 || !hasMtime || !paseoDigest.MatchString(str(p["sha256"])) {
			return false
		}
	}
	return true
}

func paseoBind(p doc) (*paseoApproved, error) {
	fail := code("paseo_daemon_plan_target_invalid")
	actions, _ := p["actions"].([]any)
	if len(actions) != 1 {
		return nil, fail
	}
	action := obj(actions[0])
	ev := obj(obj(obj(action["impact"])["external_action_payload"])["paseo_daemon_evidence"])
	id, root, provider := str(ev["agent_id"]), str(ev["root"]), str(ev["provider"])
	install, e := paseoInstall()
	if e != nil {
		return nil, e
	}
	valid := ev["schema_version"] == paseoEvidence && len(ev) == 11
	if ev["schema_version"] == paseoFileEvidence && len(ev) == 12 {
		row := obj(ev["registry_file"])
		size, hasSize := intValue(row["size"])
		mode, hasMode := intValue(row["mode"])
		_, hasMtime := intValue(row["mtime_ns"])
		sameContent := str(row["path"]) == str(ev["record_path"]) && str(row["sha256"]) == str(ev["record_sha256"])
		valid = len(row) == 6 && validPaseoFileID(row["identity"]) && sameContent && hasSize && size > 0 && size <= 4<<20 && hasMode && mode >= 0 && mode <= 07777 && hasMtime
	}
	if !valid || !uuid.MatchString(id) || hostfs.Local(root) != root || root == "" || !recordID.MatchString(provider) || !textVersion(str(ev["version"])) || ev["install"] != install || !paseoDigest.MatchString(str(ev["record_sha256"])) || !serverID.MatchString(str(ev["server_id"])) || !paseoRecordPath(str(ev["record_path"]), id) {
		return nil, fail
	}
	oid := str(p["operation_id"])
	if !validPaseoRuntime(ev) {
		return nil, fail
	}
	path := str(p["plan_path"])
	expected := paseoParent(ev, oid, path)
	// Reconstruct the exact product scope from the frozen evidence, including
	// both action copies used to build the legacy child approval.
	for _, k := range []string{"schema_version", "document_type", "scope", "actions", "storages", "child_batches", "cleanup_plan_fingerprint", "snapshot_id", "goal_status", "counts", "blockers", "related_stores"} {
		if !equalJSON(p[k], expected[k]) {
			return nil, fail
		}
	}
	if caps := obj(p["capabilities"]); !equalJSON(caps, expected["capabilities"]) {
		return nil, fail
	}
	b := obj(p["child_batches"].([]any)[0])
	c, e := legacy.ChildDocument(p, b)
	if e != nil {
		return nil, e
	}
	return &paseoApproved{ev: ev, child: c, parent: p, root: root, id: oid, aid: str(action["action_id"]), childID: str(c["operation_id"]), childHash: str(c["plan_sha256"])}, nil
}

func makePaseoPlan(root, id, oid, out string, timeout int) (doc, error) {
	if oid == "" {
		var token [16]byte
		if _, e := rand.Read(token[:]); e != nil {
			return nil, e
		}
		oid = fmt.Sprintf("paseo-%x", token)
	}
	path, e := legacy.PlanLocation(oid, out)
	if e != nil {
		return nil, e
	}
	if rel, e := filepath.Rel(root, path); e == nil && (rel == "." || filepath.IsLocal(rel)) {
		return nil, code("paseo_plan_path_overlaps_profile")
	}
	ev, e := freezePaseo(root, id, timeout)
	if e != nil {
		return nil, e
	}
	plan := paseoParent(ev, oid, path)
	plan["plan_sha256"], e = legacy.PlanHash(plan)
	if e != nil {
		return nil, e
	}
	if e = legacy.SavePlan(path, plan); e != nil {
		return nil, e
	}
	return legacy.ReadPlan(path)
}

func checkPaseoOptions(o map[string][]string, verb string) error {
	// Every supplied qualifier must participate in this operation. Flags with
	// unrelated provider roots or broader cleanup selectors cannot disappear.
	allowed := map[string]bool{"delete_action": true, "json": true, "format": true, "progress": true, "timeout": true, "verify_timeout": true, "operation_id": true, "paseo_root": true, "paseo_only": true, "client": true, "record_id": true, "operation_home": true}
	for _, k := range map[string][]string{"plan": {"out"}, "run": {"out", "yes"}, "apply": {"plan", "authorized_plan_sha256", "clients_closed"}, "verify": {"plan"}, "status": {"plan"}}[verb] {
		allowed[k] = true
	}
	for k, vs := range o {
		if len(vs) > 0 && !allowed[k] {
			return code("paseo_only_scope_mismatch")
		}
	}
	if len(o["paseo_root"]) > 1 || (paseoOpArg(o, "client") != "" && paseoOpArg(o, "client") != "paseo") {
		return code("paseo_only_scope_mismatch")
	}
	return nil
}

func boundPaseoOptions(a *paseoApproved, o map[string][]string, verb string) error {
	if e := checkPaseoOptions(o, verb); e != nil {
		return e
	}
	for _, k := range []string{"paseo_root", "operation_home"} {
		if s := paseoOpArg(o, k); s != "" && !sameDir(s, a.root) {
			return code("paseo_only_frozen_profile_mismatch")
		}
	}
	if ids := o["record_id"]; len(ids) > 0 && !equalJSON(ids, []string{str(a.ev["agent_id"])}) {
		return code("paseo_only_scope_mismatch")
	}
	if verb == "apply" && paseoOpArg(o, "authorized_plan_sha256") != a.parent["plan_sha256"] {
		return code("paseo_only_requires_approved_plan_sha256")
	}
	return nil
}

func unusedPaseoOutput(path string) bool { _, e := os.Lstat(path); return os.IsNotExist(e) }
