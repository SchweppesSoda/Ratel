package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const nativeParentSchema = "ratel.native-operation-owner.v1"

func nativeParentOptions(o options, allowed string) error {
	fields := strings.Fields("json format " + allowed)
	for k, values := range o {
		if len(values) > 0 && !slices.Contains(fields, k) {
			return errors.New("the native parent plan cannot qualify --" + strings.ReplaceAll(k, "_", "-"))
		}
	}
	return nil
}

func topDeleteAction(c *catalog, p manualPlan, storage string, witness doc) doc {
	a := p.approvals[0]
	sid, aid := p.ids[0], str(a["action_id"])
	// The public conversation fingerprint uses the inventory whitelist. Keep
	// every raw row column covered by the separate immutable writer evidence.
	affected := a["affected_thread_ids"].([]string)
	public := c.publicRows(affected)
	summary := public.summary(sid)
	payload := doc{"schema_version": 1}
	for _, k := range strings.Fields("thread_id indexed archived is_subagent parent_thread_ids cwd project_label git_origin_url originator name title agent_nickname agent_role agent_path metadata_sources metadata_conflicts metadata_evidence_fingerprints") {
		if summary[k] != nil {
			payload[k] = summary[k]
		}
	}
	impact := shallow(a["expected_scope"].(doc))
	fingerprints := make([]string, 0, len(affected))
	for _, member := range affected {
		fingerprints = append(fingerprints, member+"="+str(public.summary(member)["metadata_fingerprint"]))
	}
	impact["conversation_metadata_fingerprints"] = fingerprints
	impact["affected_thread_ids"] = affected
	for _, k := range strings.Fields("desktop_database_paths desktop_global_state_paths external_artifact_paths frontend_database_paths frontend_project_database_paths frontend_project_evidence frontend_reference_evidence frontend_session_database_paths frontend_session_evidence legacy_residual_thread_ids relation_database_paths relation_evidence") {
		impact[k] = []string{}
	}
	for _, k := range strings.Fields("desktop_catalog_record_count desktop_global_state_reference_count external_artifact_count frontend_reference_count frontend_residual_count legacy_residual_line_count") {
		impact[k] = 0
	}
	impact["index_record_count"], impact["rollout_file_count"] = len(affected), len(affected)
	impact["descendant_thread_count"] = len(affected) - 1
	impact["frontend_references_preserved"] = true
	impact["external_engine"], impact["external_storage_root"], impact["external_action_payload"] = "codex", c.root, payload
	// The legacy child hashes the action projection from its own parent.
	// Include the physical writer evidence there so the same record ID cannot
	// substitute another parent's runtime, neighbor set or approval.
	fp := v1(doc{"parent_writer": witness, "record_snapshot": a["snapshot_fingerprint"]})
	target := doc{"storage_id": storage, "thread_id": sid}
	capability := doc{"kind": "delete_conversation", "implemented": true, "mutation_family": "delete_conversation", "requires_clients_closed": true, "verifies_by": "native_thread_artifacts_absent"}
	binding := doc{"action_id": aid, "affected_thread_ids": affected, "capability": capability, "impact": impact, "kind": "delete_conversation", "observation_ids": []string{}, "snapshot_fingerprint": fp, "storage_id": storage, "thread_id": sid, "native_owner_sha256": hash(witness)}
	return doc{"action_id": aid, "available": true, "binding": binding, "classification": "healthy", "impact": impact, "kind": "delete_conversation", "observation_ids": []string{}, "requires_explicit_selection": true, "resource": doc{"kind": "conversation", "target": target}, "risk": "high", "snapshot_fingerprint": fp, "target": target}
}

// A parent authorizes one provider request. Every descendant the provider
// would remove must have its own explicit selector, including for delete run.
func (c *catalog) selectedFamily(ids []string) (string, error) {
	var root string
	for i, id := range ids {
		if i > 0 && id == ids[i-1] {
			return "", errors.New("select each native UUID only once")
		}
		if !rolloutUUID.MatchString(id) || c.rows[id] == nil || len(c.rollouts[id]) != 1 || len(c.legacy[id]) != 0 {
			return "", errors.New("each selected UUID needs a healthy index row and one consistent rollout")
		}
		if len(c.summary(id)["metadata_conflicts"].([]string)) > 0 {
			return "", errors.New("selected native records have conflicting metadata")
		}
		if len(c.parents[id]) == 0 {
			if root != "" {
				return "", errors.New("a native parent can authorize only one independent conversation tree")
			}
			root = id
		}
	}
	if root == "" || c.row(root)["classification"] != "healthy" {
		return "", errors.New("select the native root conversation")
	}
	return root, nil
}

func buildTopDelete(root, binary string, ids []string, id, path string, engines []string) (doc, manualPlan, error) {
	return buildBoundDelete(root, binary, ids, id, path, engines, frontendApproval{})
}

func buildBoundDelete(root, binary string, ids []string, id, path string, engines []string, front frontendApproval) (doc, manualPlan, error) {
	var p manualPlan
	if hostfs.Local(root) == "" || hostfs.Local(binary) == "" || len(engines) > 1 || len(engines) == 1 && engines[0] != "codex" {
		return nil, p, errors.New("supply one explicit local Codex home and the exact local Codex executable")
	}
	root, e := legacy.PhysicalPath(root)
	if e != nil {
		return nil, p, e
	}
	binary = hostfs.Local(binary)
	c := preparedSnapshot(root)
	sid, e := c.selectedFamily(ids)
	if e != nil {
		return nil, p, e
	}
	opts := options{"codex_home": {root}, "codex_bin": {binary}, "thread_id": {sid}}
	p, e = approveBoundManual(c, opts, front)
	if e != nil {
		return nil, p, e
	}
	if p.proof == nil || len(p.ids) != 1 || p.ids[0] != sid || !slices.Equal(p.approvals[0]["affected_thread_ids"].([]string), ids) {
		return nil, p, errors.New("select the root and every native descendant explicitly with --record-id")
	}
	if e = nativeWriteEligible(c, p); e != nil {
		return nil, p, e
	}
	stat, _, e := identity(binary)
	if e != nil {
		return nil, p, e
	}
	witness := doc{"schema": nativeParentSchema, "parent_operation_id": id, "native_scope": p.proof.wire(), "runtime": doc{"path": binary, "device": stat.Device, "file_id": stat.Inode, "sha256": p.imageSHA}}
	if front.digest != "" {
		witness["joint_frontend_sha256"] = front.digest
	}
	store := "storage-" + sha([]byte(root))[:16]
	action := topDeleteAction(c, p, store, witness)
	scope := doc{"client": "native", "all_projects": false, "projects": []string{}, "record_ids": ids, "engines": append([]string{}, engines...)}
	batch := doc{"batch_id": store + ":delete_conversation:" + root, "child_operation_id": id + "-1", "storage_id": store, "mutation_family": "delete_conversation", "resource_key": []string{root}, "action_ids": []string{str(action["action_id"])}, "action_count": 1, "project_paths": []string{}, "engine": "codex", "location": root}
	projects := map[string]bool{}
	for _, member := range ids {
		if project := str(c.summary(member)["cwd"]); project != "" {
			projects[project] = true
		}
	}
	paths := keys(projects)
	batch["project_paths"] = paths
	if len(paths) == 1 {
		batch["project"] = paths[0]
	}
	caps := doc{"client": "native", "engine": "codex", "inventory": true, "mode": "partial", "native_delete": true, "verify": true, "remote_delete": false, "frontend_project_delete": false, "frontend_reference_delete": false, "frontend_session_delete": false, "blocker_codes": []string{}, "blockers": []doc{}, "reason": nil}
	d := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "operation_id": id, "plan_path": path,
		"actions": []doc{action}, "blockers": []doc{}, "capabilities": doc{"codex": caps}, "child_batches": []doc{batch}, "cleanup_plan_fingerprint": "",
		"counts": doc{"action_count": 1, "batch_count": 1, "blocked_count": 0}, "goal_status": "ready", "related_stores": doc{"magpie": doc{"scope": "excluded", "included": false, "excluded": []string{"other_profiles", "request_archives", "remote_sync_and_backups", "webview_and_os_caches"}}},
		"scope": scope, "snapshot_id": "snapshot:v1:" + hash(doc{"catalog": hash(p.proof.leaves), "actions": []string{str(action["snapshot_fingerprint"])}}),
		"storages": []doc{{"errors": []string{}, "label": "Codex data directory", "path": root, "scan_status": "ok", "storage_id": store}}, "native_parent_writer": witness}
	// The v1 child normally commits only to its selected actions. Bind the
	// rest of this parent inside that projection before hashing the final plan.
	commitment, e := legacy.PlanHash(d)
	if e != nil {
		return nil, p, e
	}
	action["binding"].(doc)["parent_content_sha256"] = commitment
	d["plan_sha256"], e = legacy.PlanHash(d)
	return d, p, e
}

func nativeParentFailure(command, verb, id, hash, code string, e error) (any, int, bool) {
	r := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": command, "subcommand": verb, "operation_id": id, "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false, "scope": doc{}, "blockers": []doc{{"blocker_code": code, "scope": "operation", "severity": "error", "retryable": true, "message": e.Error()}}}
	if hash != "" {
		r["plan_sha256"] = hash
	}
	return r, 3, true
}

func newTopDelete(o options) (any, int, bool) {
	deny := func(e error) (any, int, bool) {
		return nativeParentFailure("delete", "plan", "", "", "native_operation_plan_unqualified", e)
	}
	if e := nativeParentOptions(o, "delete_action client record_id codex_home codex_bin engine out"); e != nil {
		return deny(e)
	}
	if len(o["record_id"]) == 0 {
		return deny(errors.New("select the exact native conversation UUIDs"))
	}
	var random [5]byte
	if _, e := rand.Read(random[:]); e != nil {
		return deny(e)
	}
	id := "native-" + time.Now().Format("20060102T150405") + "-" + hex.EncodeToString(random[:])
	path, e := legacy.PlanLocation(id, val(o, "out"))
	if e != nil {
		return deny(e)
	}
	members := slices.Clone(o["record_id"])
	slices.Sort(members)
	d, _, e := buildTopDelete(val(o, "codex_home"), val(o, "codex_bin"), members, id, path, o["engine"])
	if e != nil {
		return deny(e)
	}
	if e = legacy.SavePlan(path, d); e != nil {
		return deny(e)
	}
	result := shallow(d)
	result["capabilities"] = doc{"codex": compact(d["capabilities"].(doc)["codex"].(doc))}
	result["command"], result["subcommand"], result["goal_satisfied"] = "delete", "plan", false
	return result, 0, true
}

type nativeParent struct {
	doc, batch, child, owner, scope, runtime doc
	proof                                    writeProof
	record                                   string
	engines, members                         []string
}

// ApprovedTree validates the same parent, child commitment and membership
// used by local apply before a worker publishes a remote approval.
func ApprovedTree(plan map[string]any) (string, []string, error) {
	parent, err := parentOf(plan)
	if err != nil {
		return "", nil, err
	}
	return parent.record, parent.members, nil
}

func parentOf(d doc) (nativeParent, error) {
	return parseNativeParent(d, frontendApproval{})
}

func parseNativeParent(d doc, front frontendApproval) (nativeParent, error) {
	n := nativeParent{doc: d}
	n.owner, _ = d["native_parent_writer"].(doc)
	if digest, joint := n.owner["joint_frontend_sha256"]; joint != (front.digest != "") || joint && digest != front.digest {
		return n, errors.New("a joint native batch requires its original frontend approval")
	}
	n.scope, _ = n.owner["native_scope"].(doc)
	n.runtime, _ = n.owner["runtime"].(doc)
	query, _ := d["scope"].(doc)
	ids, _ := query["record_ids"].([]any)
	engines, _ := query["engines"].([]any)
	batches, _ := d["child_batches"].([]any)
	actions, _ := d["actions"].([]any)
	if d["schema_version"] != "larj.operation-plan.v1" || query["client"] != "native" || d["goal_status"] != "ready" || len(ids) == 0 || len(batches) != 1 || len(actions) != 1 || n.owner["schema"] != nativeParentSchema || n.owner["parent_operation_id"] != d["operation_id"] {
		return n, unproven
	}
	if hostfs.Local(str(n.runtime["path"])) == "" {
		return n, unproven
	}
	for _, item := range engines {
		n.engines = append(n.engines, str(item))
	}
	var e error
	n.proof, e = frozenProof(n.scope)
	n.proof.frontend = front
	if e != nil {
		return n, e
	}
	if len(n.proof.selected) != 1 {
		return n, unproven
	}
	n.record = n.proof.selected[0]
	n.members = n.proof.affected(n.record)
	slices.Sort(n.members)
	for _, member := range n.members {
		if !rolloutUUID.MatchString(member) {
			return n, unproven
		}
	}
	n.batch, _ = batches[0].(doc)
	a, _ := actions[0].(doc)
	b, _ := a["binding"].(doc)
	target, _ := a["target"].(doc)
	impact, _ := a["impact"].(doc)
	if canonical(ids) != canonical(n.members) || canonical(b["affected_thread_ids"]) != canonical(ids) || canonical(impact["affected_thread_ids"]) != canonical(ids) || canonical(b["impact"]) != canonical(impact) {
		return n, unproven
	}
	descendants := append([]string{}, n.proof.cascades[n.record]...)
	if canonical(impact["descendant_thread_ids"]) != canonical(descendants) || canonical(impact["descendant_thread_count"]) != canonical(len(descendants)) {
		return n, unproven
	}
	aid := n.proof.selectedActions[n.record]
	if target["thread_id"] != n.record || b["thread_id"] != n.record || b["action_id"] != aid || a["action_id"] != aid || b["native_owner_sha256"] != hash(n.owner) {
		return n, unproven
	}
	if str(n.batch["child_operation_id"]) != str(d["operation_id"])+"-1" || n.batch["mutation_family"] != "delete_conversation" || n.batch["location"] != n.proof.root || n.batch["engine"] != "codex" || canonical(n.batch["action_ids"]) != canonical([]string{aid}) {
		return n, unproven
	}
	commitment := b["parent_content_sha256"]
	delete(b, "parent_content_sha256")
	content, err := legacy.PlanHash(d)
	b["parent_content_sha256"] = commitment
	if err != nil || content != commitment {
		return n, errors.New("the child does not bind the complete original parent document")
	}
	n.child, e = legacy.ChildDocument(d, n.batch)
	return n, e
}

func (n nativeParent) view(command, verb string, fact doc) (any, int, bool) {
	g := str(fact["goal_status"])
	batch := shallow(n.batch)
	batch["status"] = g
	if g == "ready" {
		batch["status"] = "pending"
	}
	blocks := fact["blockers"]
	if blocks == nil {
		blocks = []doc{}
	}
	d := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": command, "subcommand": verb, "operation_id": n.doc["operation_id"], "plan_sha256": n.doc["plan_sha256"], "scope": n.doc["scope"], "goal_status": g, "goal_satisfied": g == "complete", "modified": fact["modified"] == true, "mutation_started": fact["mutation_started"] == true, "batches": []doc{batch}, "blockers": blocks}
	if verb != "status" {
		residual := []string{}
		if g == "completed_with_residuals" {
			residual = append(residual, n.proof.selectedActions[n.record])
		}
		d["related_stores"], d["residual_action_ids"] = n.doc["related_stores"], residual
		d["counts"] = doc{"batch_count": 1, "action_count": 1, "residual_count": len(residual)}
	}
	rc := 1
	if g == "ready" || g == "complete" {
		rc = 0
	} else if g == "blocked" || g == "completed_with_residuals" {
		rc = 3
	}
	return d, rc, true
}

func (n nativeParent) command(command, verb string, o options) (any, int, bool) {
	id, approvedHash := str(n.doc["operation_id"]), str(n.doc["plan_sha256"])
	deny := func(code string, e error) (any, int, bool) {
		return nativeParentFailure(command, verb, id, approvedHash, code, e)
	}
	if val(o, "operation_id") != id {
		return deny("operation_id_mismatch", errors.New("the submitted operation ID differs from the reviewed parent"))
	}
	allowed := "operation_id plan codex_home operation_home"
	if verb == "apply" {
		allowed += " delete_action authorized_plan_sha256 clients_closed codex_bin timeout client record_id engine"
		if val(o, "authorized_plan_sha256") != approvedHash {
			return deny("authorization_hash_mismatch", errors.New("supply the exact reviewed parent plan_sha256"))
		}
		if val(o, "clients_closed") != "true" {
			return deny("clients_closed_ack_required", errors.New("confirm closure with --clients-closed"))
		}
		members := slices.Clone(o["record_id"])
		slices.Sort(members)
		if v := val(o, "client"); v != "" && v != "native" || len(members) > 0 && !slices.Equal(members, n.members) || len(o["engine"]) > 0 && !slices.Equal(o["engine"], n.engines) {
			return deny("native_operation_scope_mismatch", errors.New("the submitted selection differs from the reviewed scope"))
		}
	} else if verb == "verify" {
		allowed += " verify_timeout"
	}
	if e := nativeParentOptions(o, allowed); e != nil {
		return deny("unsupported_native_scope", e)
	}
	for _, key := range []string{"codex_home", "operation_home"} {
		if root := val(o, key); root != "" && legacy.PathSpelling(root) != legacy.PathSpelling(n.proof.root) {
			return deny("native_store_mismatch", unproven)
		}
	}
	if bin := val(o, "codex_bin"); bin != "" && legacy.PathSpelling(bin) != legacy.PathSpelling(str(n.runtime["path"])) {
		return deny("native_runtime_mismatch", unproven)
	}
	root, childID, childHash := n.proof.root, str(n.child["operation_id"]), str(n.child["plan_sha256"])
	j, e := legacy.LookupBatch(root, childID)
	missing := errors.Is(e, os.ErrNotExist)
	fact := doc{"goal_status": "ready", "modified": false, "mutation_started": false}
	uncertain := func(e error) (any, int, bool) {
		m, s := legacy.ContendedBatchFacts(root, childID, childHash)
		m2, s2, _ := legacy.InterruptedFacts(root, childID, childHash)
		fact["goal_status"], fact["modified"], fact["mutation_started"] = "unknown", m || m2 || fact["modified"] == true, s || s2 || fact["mutation_started"] == true
		fact["blockers"] = []doc{{"blocker_code": "recovery_required", "scope": "child:" + childID, "severity": "error", "retryable": true, "message": e.Error()}}
		return n.view(command, verb, fact)
	}
	if !missing {
		if e != nil {
			return uncertain(e)
		}
		anchor := j.Plan
		if anchor == nil {
			anchor = j.Receipt
		}
		if anchor["plan_sha256"] != childHash {
			return uncertain(errors.New("the accepted child differs from the reviewed parent action"))
		}
		for _, last := range []doc{j.State, j.Result, j.Receipt} {
			if last != nil {
				if last["goal_status"] != nil {
					fact["goal_status"] = last["goal_status"]
				}
				fact["modified"] = fact["modified"] == true || last["modified"] == true
				fact["mutation_started"] = fact["mutation_started"] == true || last["mutation_started"] == true
				if last["blockers"] != nil {
					fact["blockers"] = last["blockers"]
				}
			}
		}
		if j.Locked {
			return uncertain(errors.New("the original child has an unresolved apply lock"))
		}
	}
	if e := n.proof.validateSource(options{}); e != nil {
		return uncertain(e)
	}
	if verb == "status" {
		return n.view(command, verb, fact)
	}
	started := fact["mutation_started"] == true
	if verb == "verify" || started || fact["modified"] == true || j.Receipt != nil {
		if !started {
			if !missing && verb == "apply" {
				return n.view(command, verb, fact)
			}
			_, current, e := n.proof.inspect(options{})
			if e != nil {
				return uncertain(e)
			}
			if str(n.scope["original_leaf_digest"]) != hash(current) {
				return uncertain(changed)
			}
			fact["goal_status"] = "completed_with_residuals"
			fact["blockers"] = []doc{{"blocker_code": "residual_records", "scope": "operation", "message": "approved records remain"}}
			return n.view(command, verb, fact)
		}
		// A lost reply requires explicit verification. Repeated apply always
		// returns its durable outcome and never dispatches the child again.
		if verb == "apply" && fact["goal_status"] != "complete" {
			return n.view(command, verb, fact)
		}
		r, e := legacy.VerifyBatch(root, n.child, func(j legacy.BatchJournal) (legacy.BatchResult, error) {
			return n.proof.verifyEnd(j.State["mutation_started"] == true, str(n.scope["keeper_digest"]))
		})
		if e != nil {
			return uncertain(e)
		}
		if r["receipt_sha256"] != nil {
			if e = legacy.WithApprovedReceipt(root, childID, childHash, func() error { _, err := n.proof.verifyEnd(started, str(n.scope["keeper_digest"])); return err }); e != nil {
				return uncertain(e)
			}
		}
		return n.view(command, verb, r)
	}
	// Reconstruct the entire public parent with the same ID and original
	// path. A changed source, selected row, runtime or neighbor changes it.
	opts := options{"codex_home": {root}, "codex_bin": {str(n.runtime["path"])}, "thread_id": {n.record}, "timeout": o["timeout"]}
	d, p, e := buildBoundDelete(root, str(n.runtime["path"]), n.members, id, str(n.doc["plan_path"]), n.engines, n.proof.frontend)
	if e != nil {
		return deny("native_operation_plan_changed", e)
	}
	if str(d["plan_sha256"]) != approvedHash {
		return deny("native_operation_plan_changed", changed)
	}
	deadline, e := rpcDeadline(opts)
	if e != nil {
		return deny("invalid_timeout", e)
	}
	if e = desktopClosure(); e != nil {
		return deny("native_clients_running", e)
	}
	r, e := executeNativeBatch(opts, p, deadline, n.child, func(s *server) error {
		observed, opened, err := identity(str(n.runtime["path"]))
		if err != nil {
			return err
		}
		held, err := s.image.Stat()
		if err != nil || !os.SameFile(opened, held) || canonical(observed.Device) != canonical(n.runtime["device"]) || observed.Inode != n.runtime["file_id"] {
			return errors.New("the opened Codex executable differs from the approved physical file")
		}
		return desktopClosureExcept(s.cmd.Process.Pid)
	})
	if e != nil {
		return uncertain(e)
	}
	return n.view(command, verb, r)
}

func topDeleteOperation(words []string, o options) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	command := words[0]
	verb := val(o, "delete_action")
	if command == "delete" && verb == "run" && val(o, "client") == "native" {
		return runTopDelete(o)
	}
	if command == "delete" && verb == "plan" && val(o, "client") == "native" {
		return newTopDelete(o)
	}
	if command == "operation" && len(words) == 2 {
		verb = words[1]
	} else if command != "delete" || verb != "apply" {
		return nil, 0, false
	}
	if verb != "apply" && verb != "status" && verb != "verify" {
		return nil, 0, false
	}
	id, path := val(o, "operation_id"), val(o, "plan")
	if path == "" {
		if !strings.HasPrefix(id, "native-") {
			return nil, 0, false
		}
		path, _ = legacy.PlanLocation(id, "")
	}
	d, e := legacy.ReadPlan(path)
	if e != nil {
		return nil, 0, false
	}
	scope, _ := d["scope"].(doc)
	if d["schema_version"] != "larj.operation-plan.v1" || scope["client"] != "native" {
		return nil, 0, false
	}
	if d["native_parent_writer"] == nil {
		ids, _ := scope["record_ids"].([]any)
		batches, _ := d["child_batches"].([]any)
		var batch doc
		if len(batches) == 1 {
			batch, _ = batches[0].(doc)
		}
		if verb == "apply" && len(ids) == 1 && rolloutUUID.MatchString(str(ids[0])) && batch["engine"] == "codex" && batch["mutation_family"] == "delete_conversation" {
			if val(o, "authorized_plan_sha256") != d["plan_sha256"] {
				return nativeParentFailure(command, verb, str(d["operation_id"]), str(d["plan_sha256"]), "authorization_hash_mismatch", errors.New("supply the exact reviewed parent plan_sha256"))
			}
			return nativeParentFailure(command, verb, str(d["operation_id"]), str(d["plan_sha256"]), "legacy_native_writer_identity_unproven", errors.New("this earlier parent plan does not freeze its Codex executable, physical store or surviving neighbors; review a fresh native delete plan"))
		}
		return nil, 0, false
	}
	n, e := parentOf(d)
	if e != nil {
		return nativeParentFailure(command, verb, id, str(d["plan_sha256"]), "native_parent_binding_invalid", e)
	}
	return n.command(command, verb, o)
}
