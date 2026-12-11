package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

const remoteNativeGuard = "ratel.remote-native-single-store.v1"
const remoteTreeGuard = "ratel.remote-native-tree.v1"

// Both the controller's options and decoded requests use canonical order.
// A repeated record must fail instead of shrinking the approved membership.
func nativeTreeIDs(raw any) []string {
	ids, ok := raw.([]string)
	if !ok {
		items, _ := raw.([]any)
		for _, item := range items {
			ids = append(ids, str(item))
		}
	}
	for i, id := range ids {
		if !native.IsThreadID(id) || i > 0 && id <= ids[i-1] {
			return nil
		}
	}
	return ids
}

// Match frozen_files.read_file, including its single-link check and Python's
// Windows permission spelling. The native writer separately fences the actual
// opened image and checks the database and surviving rows at dispatch time.
func nativeImage(path string) (object, error) {
	if path == "" {
		found, e := exec.LookPath("codex")
		if e != nil {
			return nil, errors.New("remote_codex_binary_required")
		}
		path = found
	}
	path = hostfs.Local(path)
	if path == "" {
		return nil, errors.New("remote_codex_absolute_binary_required")
	}
	st, id, e := inspectPath(path, false)
	if e != nil {
		return nil, errors.New("remote_native_executable_required")
	}
	mode := int(st.Mode().Perm())
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(filepath.Ext(path), ".exe") {
			return nil, errors.New("remote_native_executable_required")
		}
		mode &^= 0111
	} else if mode&0111 == 0 {
		return nil, errors.New("remote_native_executable_required")
	}
	h := sha256.New()
	if e = hostfs.CopyVerified(path, st, 512<<20, h); e != nil {
		return nil, errors.New("remote_codex_runtime_changed")
	}
	return object{"path": path, "identity": object{"path": filepath.Base(path), "identity": []any{id.Device, json.Number(id.File)}, "size": st.Size(), "mode": mode, "mtime_ns": st.ModTime().UnixNano(), "sha256": hex.EncodeToString(h.Sum(nil))}}, nil
}

func nativeCoverage(p, owner object, requested []string) (object, object, error) {
	fail := errors.New("remote_exact_native_action_required")
	scope := sessionMap(p["scope"])
	ids := nativeTreeIDs(scope["record_ids"])
	if p["schema_version"] != "larj.operation-plan.v1" || p["document_type"] != "operation_plan" || p["goal_status"] != "ready" || len(sessionItems(p, "blockers")) != 0 || scope["client"] != "native" || scope["all_projects"] != false || len(sessionItems(scope, "projects")) != 0 || len(sessionItems(scope, "engines")) != 0 || len(ids) == 0 {
		return nil, nil, fail
	}
	if len(requested) > 0 && !slices.Equal(requested, ids) {
		return nil, nil, fail
	}
	sid := ids[0]
	if len(ids) > 1 {
		root, members, err := native.ApprovedTree(p)
		if err != nil || !slices.Equal(members, ids) {
			return nil, nil, fail
		}
		sid = root
	}
	acts, stores, batches := sessionItems(p, "actions"), sessionItems(p, "storages"), sessionItems(p, "child_batches")
	if len(acts) != 1 || len(stores) != 1 || len(batches) != 1 {
		return nil, nil, fail
	}
	a, st, b := sessionMap(acts[0]), sessionMap(stores[0]), sessionMap(batches[0])
	t, i := sessionMap(a["target"]), sessionMap(a["impact"])
	key := str(st["storage_id"])
	root := str(owner["root"])
	if a["kind"] != "delete_conversation" || t["thread_id"] != sid || key == "" || t["storage_id"] != key || b["storage_id"] != key || b["mutation_family"] != "delete_conversation" || b["engine"] != "codex" || !sameRoot(root, str(st["path"])) || !sameRoot(root, str(b["location"])) ||
		len(sessionItems(i, "frontend_reference_evidence")) != 0 || len(sessionItems(i, "frontend_session_evidence")) != 0 || len(sessionItems(i, "descendant_thread_ids")) != len(ids)-1 {
		return nil, nil, fail
	}
	if !slices.Equal(nativeTreeIDs(i["affected_thread_ids"]), ids) {
		return nil, nil, fail
	}
	return object{"completion_scope": "provider_native", "native_locator": sid, "record_id": sid, "native_ids": ids}, a, nil
}

func imageInParent(plan, im, owner object, rootID string) bool {
	w := sessionMap(plan["native_parent_writer"])
	scope := sessionMap(w["native_scope"])
	runtimeW := sessionMap(w["runtime"])
	p := sessionMap(im["identity"])
	physical := sessionItems(p, "identity")
	return len(physical) == 2 && w["schema"] == "ratel.native-operation-owner.v1" && w["parent_operation_id"] == plan["operation_id"] && sameRoot(str(owner["root"]), str(scope["root"])) &&
		len(sessionMap(scope["selected"])) == 1 && str(sessionMap(scope["selected"])[rootID]) != "" && hashPattern.MatchString(str(scope["keeper_digest"])) && hashPattern.MatchString(str(scope["original_leaf_digest"])) &&
		hashPattern.MatchString(str(runtimeW["sha256"])) && runtimeW["sha256"] == p["sha256"] && sameRoot(str(im["path"]), str(runtimeW["path"])) && digest(physical[0]) == digest(runtimeW["device"]) && str(runtimeW["file_id"]) == stringOfNumber(physical[1])
}
func stringOfNumber(v any) string {
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	return ""
}
func nativeLocal(words []string, o map[string][]string) (object, int) {
	v, rc, ok := native.Operation(words, o)
	if !ok && len(words) == 2 && words[0] == "operation" {
		v, rc = legacy.Run(words, o)
		ok = true
	}
	if !ok || sessionMap(v) == nil {
		return object{"goal_status": "blocked", "error": "local_native_operation_unavailable", "modified": false, "mutation_started": false}, 1
	}
	return sessionMap(v), rc
}
func currentNativeRecords(root string, ids []string) (int, error) {
	rows, e := native.RemoteRecords(root)
	if e != nil {
		return 0, e
	}
	count := 0
	for _, r := range rows {
		if _, found := slices.BinarySearch(ids, str(r["record_id"])); found {
			count++
		}
	}
	return count, nil
}
func nativeHistory(p object, root, path string) (object, int) {
	id := str(p["operation_id"])
	report, rc := nativeLocal([]string{"operation", "status"}, map[string][]string{"operation_id": {id}, "plan": {path}})
	if report["goal_status"] == "unknown" {
		batches := sessionItems(p, "child_batches")
		if len(batches) == 1 {
			if child, e := legacy.ChildDocument(p, sessionMap(batches[0])); e == nil {
				m, s := legacy.ContendedBatchFacts(root, str(child["operation_id"]), str(child["plan_sha256"]))
				report["modified"] = report["modified"] == true || m
				report["mutation_started"] = report["mutation_started"] == true || s
			}
		}
	}
	return report, rc
}
func nativeWireFailure(binding object, status object, reason string, ambiguous bool) (object, int) {
	goal := "blocked"
	if ambiguous || status["modified"] == true || status["mutation_started"] == true {
		goal = "unknown"
	}
	binding["goal_status"], binding["error"] = goal, reason
	if status != nil {
		status["goal_status"], status["goal_satisfied"] = goal, false
		binding["result"] = status
	}
	return binding, 1
}
func nativeWorker(q, owner object, hostname string) (object, int) {
	verb, root := str(q["verb"]), str(owner["root"])
	if has(q, "cindy_hosted") || has(q, "controller_approval") || has(q, "provider_only") || has(owner, "cindy_ssh_provider") || q["frontend_only"] == true || q["bindings"] != nil {
		return refused(q, "remote_frontend_or_executor_binding_required"), 1
	}
	id := str(q["operation_id"])
	requested := nativeTreeIDs(q["record_ids"])
	if verb == "plan" && !has(q, "record_ids") {
		requested = []string{str(q["record_id"])}
	}
	binding := object{"protocol": protocol, "destination": q["destination"], "owner": owner}
	var image object
	var e error
	if verb == "plan" {
		found, err := currentNativeRecords(root, requested)
		if err != nil {
			return refused(q, "remote_native_inventory_incomplete"), 1
		}
		if found != len(requested) {
			return refused(q, "remote_exact_record_not_found"), 1
		}
		image, e = nativeImage(str(q["codex_bin"]))
		if e != nil {
			return refused(q, e.Error()), 1
		}
		opts := map[string][]string{"delete_action": {"plan"}, "client": {"native"}, "codex_home": {root}, "record_id": requested, "codex_bin": {str(image["path"])}}
		res, rc := nativeLocal([]string{"delete"}, opts)
		if rc != 0 || res["goal_status"] != "ready" {
			binding["goal_status"], binding["result"] = "blocked", res
			return binding, 1
		}
		id = str(res["operation_id"])
	}
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		return refused(q, "remote_frozen_scope_invalid"), 1
	}
	p, e := legacy.ReadPlan(path)
	if e != nil || p["operation_id"] != id || !sameRoot(path, str(p["plan_path"])) {
		return refused(q, "remote_frozen_scope_invalid"), 1
	}
	projection, action, e := nativeCoverage(p, owner, requested)
	if e != nil {
		return refused(q, e.Error()), 1
	}
	sid := str(projection["record_id"])
	ids := nativeTreeIDs(projection["native_ids"])
	if len(ids) > 1 && verb != "status" && !has(q, "record_ids") {
		return refused(q, "remote_exact_native_tree_required"), 1
	}
	name := filepath.Join(filepath.Dir(path), "remote-bindings", filepath.Base(path))
	owned := sessionMap(p["native_parent_writer"]) != nil
	if verb != "plan" {
		stored, e := loadEnvelope(name)
		if e != nil || digest(stored) != str(q["approval"]) {
			return refused(q, "remote_plan_approval_mismatch"), 1
		}
		image = sessionMap(stored["codex_runtime"])
	}
	if image == nil || hostfs.Local(str(image["path"])) == "" || !hashPattern.MatchString(str(sessionMap(image["identity"])["sha256"])) {
		return refused(q, "remote_codex_runtime_unverified"), 1
	}
	env := object{"protocol": protocol, "destination": q["destination"], "owner": owner, "operation_id": id, "plan_sha256": p["plan_sha256"], "codex_runtime": image}
	if owned {
		// Decode the newly sampled identity into the same integer representation
		// as a persisted envelope before comparing its 128-bit file number.
		data, err := canonical(image)
		if err != nil {
			return refused(q, "remote_codex_runtime_unverified"), 1
		}
		im, err := decode(data)
		if err != nil || !imageInParent(p, im, owner, sid) {
			return refused(q, "remote_native_writer_binding_invalid"), 1
		}
		env["native_parent_writer_sha256"] = digest(p["native_parent_writer"])
		if len(ids) > 1 {
			env["native_write_guard"], env["record_id"], env["native_ids"] = remoteTreeGuard, sid, ids
		}
	} else if verb == "plan" {
		return refused(q, "remote_native_writer_binding_invalid"), 1
	}
	approval := digest(env)
	if !sessionOwnerMatches(q, owner, hostname) {
		return refused(q, "remote_owner_changed"), 1
	}
	if verb == "plan" {
		latest, err := nativeImage(str(image["path"]))
		if err != nil || digest(latest) != digest(image) {
			return refused(q, "remote_codex_runtime_changed"), 1
		}
		if e = publishEnvelope(name, env); e != nil {
			return refused(q, "remote_envelope_publication_failed"), 1
		}
	} else if approval != str(q["approval"]) {
		return refused(q, "remote_operation_owner_mismatch"), 1
	}
	for k, v := range projection {
		binding[k] = v
	}
	binding["operation_id"], binding["approval"], binding["plan_sha256"], binding["scope"], binding["plan_path_on_owner"] = id, approval, p["plan_sha256"], p["scope"], path
	binding["codex_runtime"] = image
	if owned {
		binding["native_write_guard"], binding["native_parent_writer_sha256"] = remoteNativeGuard, env["native_parent_writer_sha256"]
		if len(ids) > 1 {
			binding["native_write_guard"] = remoteTreeGuard
		}
	}
	if verb == "plan" {
		i := sessionMap(action["impact"])
		binding["actions"] = []any{object{"kind": action["kind"], "target": action["target"], "affected_thread_ids": i["affected_thread_ids"], "descendant_thread_ids": i["descendant_thread_ids"], "artifact_paths": i["external_artifact_paths"], "resource_path": i["resource_path"]}}
		binding["storages"], binding["goal_status"] = p["storages"], "ready"
		return binding, 0
	}
	status, rc := nativeHistory(p, root, path)
	if status["plan_sha256"] != p["plan_sha256"] {
		return nativeWireFailure(binding, status, "native_receipt_unverified", true)
	}
	if verb == "status" {
		binding["result"], binding["goal_status"] = status, status["goal_status"]
		return binding, rc
	}
	if !owned {
		return nativeWireFailure(binding, status, "remote_legacy_native_survivor_identity_unproven", verb == "verify")
	}
	opts := map[string][]string{"operation_id": {id}, "plan": {path}}
	words := []string{"operation", verb}
	if verb == "apply" {
		if q["clients_closed"] != true {
			return nativeWireFailure(binding, status, "clients_closed_ack_required", false)
		}
		if status["mutation_started"] == true || status["modified"] == true {
			// An interrupted apply can only be observed at its own original ID.
			if status["goal_status"] != "complete" {
				return nativeWireFailure(binding, status, "native_operation_already_started", true)
			}
			words = []string{"operation", "verify"}
		} else {
			if rc != 0 || status["goal_status"] != "ready" || status["mutation_started"] != false || status["modified"] != false {
				return nativeWireFailure(binding, status, "native_preflight_status_unverified", true)
			}
			latest, err := nativeImage(str(image["path"]))
			if err != nil || digest(latest) != digest(image) {
				return nativeWireFailure(binding, status, "remote_codex_runtime_changed", false)
			}
			opts["delete_action"] = []string{"apply"}
			opts["authorized_plan_sha256"] = []string{str(p["plan_sha256"])}
			opts["clients_closed"] = []string{"true"}
			opts["codex_bin"] = []string{str(image["path"])}
			words = []string{"delete"}
		}
	} else if verb == "verify" && status["mutation_started"] != true {
		return nativeWireFailure(binding, status, "native_receipt_unverified", true)
	}
	if !sessionOwnerMatches(q, owner, hostname) {
		return nativeWireFailure(binding, status, "remote_owner_changed", true)
	}
	result, code := nativeLocal(words, opts)
	for _, k := range []string{"mutation_started", "modified"} {
		if status[k] == true {
			result[k] = true
		}
	}
	if !sessionOwnerMatches(q, owner, hostname) {
		return nativeWireFailure(binding, result, "remote_owner_changed", true)
	}
	if result["goal_status"] == "complete" {
		if result["plan_sha256"] != p["plan_sha256"] || result["modified"] != true || result["mutation_started"] != true {
			return nativeWireFailure(binding, result, "native_receipt_unverified", true)
		}
		present, err := currentNativeRecords(root, ids)
		if err != nil || present != 0 {
			return nativeWireFailure(binding, result, "native_absence_unverified", true)
		}
	}
	binding["result"], binding["goal_status"] = result, result["goal_status"]
	return binding, code
}

// A controller can decline to dispatch and still show the unaltered durable
// observation, including completed batches and any cumulative mutations.
func stopBeforeDispatch(q, observed object, reason string) (object, int) {
	result := object{"destination": q["destination"], "operation_id": q["operation_id"], "approval": q["approval"], "goal_status": "blocked", "error": reason, "mutation_request_dispatched": false}
	if has(observed, "request_sha256") {
		result["preflight_request_sha256"] = observed["request_sha256"]
	}
	if observed["goal_status"] == "unknown" || observed["goal_status"] == "complete" || observed["error"] == "remote_request_or_connection_unverified" || q["verb"] == "verify" {
		result["goal_status"] = "unknown"
	}
	if fact := sessionMap(observed["result"]); fact != nil {
		result["result"] = fact
		if fact["mutation_started"] == true || fact["modified"] == true {
			result["goal_status"] = "unknown"
		}
	}
	return result, 1
}

func nativeBoundReply(q, reply object) bool {
	owner := sessionMap(reply["owner"])
	if reply["protocol"] != protocol || !hashPattern.MatchString(str(reply["native_parent_writer_sha256"])) || !hashPattern.MatchString(str(reply["plan_sha256"])) ||
		owner["client"] != "native" || owner["store_id"] != q["owner"] || !sameRoot(str(q["root"]), str(owner["root"])) || reply["destination"] != q["destination"] ||
		str(reply["operation_id"]) == "" || has(q, "operation_id") && reply["operation_id"] != q["operation_id"] || has(q, "approval") && reply["approval"] != q["approval"] {
		return false
	}
	envelope := object{}
	for _, key := range []string{"protocol", "destination", "owner", "operation_id", "plan_sha256", "codex_runtime", "native_parent_writer_sha256"} {
		envelope[key] = reply[key]
	}
	if reply["native_write_guard"] == remoteTreeGuard {
		ids := nativeTreeIDs(reply["native_ids"])
		sid := str(reply["record_id"])
		if len(ids) < 2 || !slices.Contains(ids, sid) || reply["native_locator"] != sid ||
			!slices.Equal(ids, nativeTreeIDs(sessionMap(reply["scope"])["record_ids"])) ||
			(q["verb"] == "plan" || has(q, "record_ids")) && !slices.Equal(ids, nativeTreeIDs(q["record_ids"])) {
			return false
		}
		if q["verb"] == "plan" {
			actions := sessionItems(reply, "actions")
			if len(actions) != 1 {
				return false
			}
			action := sessionMap(actions[0])
			descendants := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == sid })
			if action["kind"] != "delete_conversation" || sessionMap(action["target"])["thread_id"] != sid ||
				!slices.Equal(ids, nativeTreeIDs(action["affected_thread_ids"])) ||
				!slices.Equal(descendants, nativeTreeIDs(action["descendant_thread_ids"])) {
				return false
			}
		}
		envelope["native_write_guard"], envelope["record_id"], envelope["native_ids"] = remoteTreeGuard, sid, ids
	} else if reply["native_write_guard"] != remoteNativeGuard || has(q, "record_ids") || len(sessionItems(sessionMap(reply["scope"]), "record_ids")) > 1 {
		return false
	}
	return digest(envelope) == str(reply["approval"])
}

// A current controller may read an earlier worker's plan and evidence. A
// read-only status against the original envelope must attest to the physical
// survivor/image contract before the controller sends one mutation request.
func nativeExchange(q object, via transport) (object, int) {
	if q["verb"] != "apply" && q["verb"] != "verify" {
		reply, rc := exchange(q, via, false)
		if rc == 0 && (has(q, "record_ids") || reply["native_write_guard"] == remoteTreeGuard) && !nativeBoundReply(q, reply) {
			return stopBeforeDispatch(q, reply, "remote_native_tree_binding_invalid")
		}
		if q["verb"] == "plan" && rc == 0 && reply["goal_status"] == "ready" && !nativeBoundReply(q, reply) {
			reply["execution_supported"] = false
			reply["write_blocker"] = "remote_legacy_native_survivor_identity_unproven"
		}
		return reply, rc
	}
	if e := validate(q, false); e != nil {
		return refused(q, e.Error()), 1
	}
	check := object{}
	for k, v := range q {
		if k != "clients_closed" && k != "record_ids" {
			check[k] = v
		}
	}
	check["verb"] = "status"
	status, rc := exchange(check, via, false)
	if status["offline_joint"] == jointGuard {
		q["offline_joint"] = jointGuard
		return jointExchange(q, via, "")
	}
	if !nativeBoundReply(q, status) {
		reason := str(status["error"])
		if reason == "" {
			reason = "remote_native_worker_guard_unverified"
		}
		return stopBeforeDispatch(q, status, reason)
	}
	fact := sessionMap(status["result"])
	if fact["operation_id"] != q["operation_id"] || fact["plan_sha256"] != status["plan_sha256"] || fact["goal_status"] != status["goal_status"] {
		return stopBeforeDispatch(q, status, "remote_native_preflight_unverified")
	}
	if status["native_write_guard"] == remoteTreeGuard {
		check["record_ids"] = status["native_ids"]
	}
	if q["verb"] == "apply" && q["clients_closed"] != true {
		return stopBeforeDispatch(q, status, "clients_closed_ack_required")
	}
	if q["verb"] == "verify" || fact["modified"] == true || fact["mutation_started"] == true {
		// A repeated apply is a read-only reconciliation, even when the worker
		// was interrupted after dispatch. A missing reply never licenses replay.
		check["verb"] = "verify"
	} else if rc != 0 || has(status, "error") || !pendingOperation(fact) {
		return stopBeforeDispatch(q, status, "remote_native_preflight_unverified")
	} else {
		check["verb"], check["clients_closed"] = "apply", true
	}
	reply, code := exchange(check, via, false)
	if !nativeBoundReply(check, reply) || !operationReplyMatches(q, fact, reply, code) {
		if check["verb"] == "apply" {
			return connectionFailure(check)
		}
		return stopBeforeDispatch(q, status, "remote_native_verification_unavailable")
	}
	return reply, code
}
