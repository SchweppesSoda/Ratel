package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const nativeParentSchema = "ratel.native-operation-owner.v1"

func nativeParentOptions(o options, allowed string) error {
	fields := strings.Fields("json format progress " + allowed)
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
	if index := p.proof.titleIndex; index != nil {
		ids := []string{}
		for _, id := range affected {
			if c.legacy[id] != nil {
				ids = append(ids, id)
			}
		}
		impact["legacy_residual_thread_ids"] = ids
		impact["legacy_residual_line_count"] = index["lines"]
	}
	impact["index_record_count"], impact["rollout_file_count"] = len(affected), len(impact["rollout_paths"].([]string))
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

// An explicit UUID never operates on its historical working directory. Keep
// both spellings in the approval even if the project has since been removed.
func (c *catalog) missingProjectSpelling(id string, conflicts []string) bool {
	if runtime.GOOS != "windows" || len(conflicts) != 1 || !strings.HasPrefix(conflicts[0], "cwd differs between threads and other metadata:") || len(c.rollouts[id]) != 1 {
		return false
	}
	plain := str(c.rollouts[id][0]["cwd"])
	extended := str(c.rows[id]["cwd"])
	if extended != `\\?\`+plain || hostfs.Local(plain) != plain || plain == "" || filepath.Dir(plain) == plain {
		return false
	}
	if !sameWindowsCWD(filepath.Dir(extended), filepath.Dir(plain)) {
		return false
	}
	_, e := observed(plain, "dir")
	_, other := os.Lstat(extended)
	return errors.Is(e, os.ErrNotExist) && errors.Is(other, os.ErrNotExist)
}

// A parent authorizes one family. Every descendant needs its own selector.
func (c *catalog) selectedFamily(ids []string) (string, error) {
	var root string
	for i, id := range ids {
		if i > 0 && id == ids[i-1] {
			return "", errors.New("select each native UUID only once")
		}
		if !rolloutUUID.MatchString(id) || c.rows[id] == nil || len(c.rollouts[id]) != 1 && !c.missingGuardian(id) {
			return "", errors.New("each selected UUID needs a healthy index row and one consistent rollout")
		}
		if conflicts := c.summary(id)["metadata_conflicts"].([]string); len(conflicts) > 0 && !c.missingProjectSpelling(id, conflicts) {
			field, _, _ := strings.Cut(conflicts[0], " ")
			return "", errors.New("selected native record " + id + " has conflicting " + field + " metadata")
		}
		if len(c.parents[id]) == 0 {
			if root != "" {
				return "", errors.New("a native parent can authorize only one independent conversation tree")
			}
			root = id
		}
	}
	if root == "" || c.row(root)["classification"] != "healthy" && !c.missingGuardian(root) {
		return "", errors.New("select the native root conversation")
	}
	return root, nil
}

func buildTopDelete(root, binary string, ids []string, id, path string, engines []string) (doc, manualPlan, error) {
	return buildBoundDelete(root, binary, ids, id, path, engines, frontendApproval{})
}

// Validate the exact sorted selection, even for a singleton with a stray
// child from a different tree. Never add descendants to an authorization.
func (c *catalog) checkedFamily(ids []string, explicit bool) (string, []string, error) {
	root, err := c.selectedFamily(ids)
	if err != nil {
		return "", nil, err
	}
	members := append([]string{root}, c.descendants(root)...)
	slices.Sort(members)
	if !slices.Equal(members, ids) {
		return "", nil, errors.New("select the root and every native descendant explicitly with --record-id")
	}
	if len(ids) == 1 {
		return root, nil, c.exclusiveLocator(root)
	}
	requests, err := c.familyRequests(root, explicit)
	return root, requests, err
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
	if len(c.failures) > 0 {
		return nil, p, errors.New("native plan inventory: " + str(c.failures[0]["message"]))
	}
	if c.claims = c.collectClaims(); c.claims.err != nil {
		return nil, p, c.claims.err
	}
	sid, requests, e := c.checkedFamily(ids, front.client == "" || front.client == "native" || front.cindyJoint())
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
	p.requests = requests
	if e = nativeWriteEligible(c, p); e != nil {
		return nil, p, e
	}
	witness := doc{"schema": nativeParentSchema, "parent_operation_id": id, "native_scope": p.proof.wire(), "runtime": p.image.wire()}
	if len(requests) > 1 {
		witness["thread_delete_requests"] = requests
	}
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
	var obstacles frontendObstacles
	if errors.As(e, &obstacles) {
		r["blockers"] = obstacles.reports()
		if command == "delete" && verb == "plan" && id == "" {
			r["preflight_stage"] = "frontend_protection"
			r["counts"] = doc{"action_count": 0, "batch_count": 0, "blocked_count": len(obstacles)}
		}
	}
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
	if g != "complete" && fact["previously_completed"] == true {
		d["previously_completed"], batch["previously_completed"] = true, true
	}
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

// Check the exact parent and tree before looking up or accepting a child.
func (n nativeParent) checkRequest(verb string, o options) *selectionError {
	if val(o, "operation_id") != str(n.doc["operation_id"]) {
		return &selectionError{"operation_id_mismatch", "the submitted operation ID differs from the reviewed parent"}
	}
	allowed := "operation_id plan codex_home operation_home"
	if verb == "apply" {
		allowed += " delete_action authorized_plan_sha256 clients_closed codex_bin timeout client record_id engine"
		if val(o, "authorized_plan_sha256") != str(n.doc["plan_sha256"]) {
			return &selectionError{"authorization_hash_mismatch", "supply the exact reviewed parent plan_sha256"}
		}
		if val(o, "clients_closed") != "true" {
			return &selectionError{"clients_closed_ack_required", "confirm closure with --clients-closed"}
		}
		members := slices.Clone(o["record_id"])
		slices.Sort(members)
		if v := val(o, "client"); v != "" && v != "native" || len(members) > 0 && !slices.Equal(members, n.members) || len(o["engine"]) > 0 && !slices.Equal(o["engine"], n.engines) {
			return &selectionError{"native_operation_scope_mismatch", "the submitted selection differs from the reviewed scope"}
		}
	} else if verb == "verify" {
		allowed += " verify_timeout"
	}
	if e := nativeParentOptions(o, allowed); e != nil {
		return &selectionError{"unsupported_native_scope", e.Error()}
	}
	for _, key := range []string{"codex_home", "operation_home"} {
		if root := val(o, key); root != "" && legacy.PathSpelling(root) != legacy.PathSpelling(n.proof.root) {
			return &selectionError{"native_store_mismatch", unproven.Error()}
		}
	}
	if bin := val(o, "codex_bin"); bin != "" && legacy.PathSpelling(bin) != legacy.PathSpelling(str(n.runtime["path"])) {
		return &selectionError{"native_runtime_mismatch", unproven.Error()}
	}
	return nil
}

// A Guardian request has an observation only after a full intermediate
// comparison. A final cold scan records one more. Only settle a flat,
// explicitly requested prefix, never an arbitrary subset or a root RPC.
func (n nativeParent) verifyGuardianPrefix(j legacy.BatchJournal, c *catalog) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "unknown", Modified: true}
	z := n.proof
	raw, _ := n.owner["thread_delete_requests"].([]any)
	if len(raw) < 2 || len(raw) != len(n.members) || raw[len(raw)-1] != n.record || c.writeSchemaIssue != "" || len(c.failures) > 0 {
		return r, unproven
	}
	requests := make([]string, len(raw))
	for i, v := range raw {
		requests[i] = str(v)
	}
	ordered := slices.Clone(requests)
	slices.Sort(ordered)
	if !slices.Equal(ordered, n.members) {
		return r, changed
	}
	starts, observed := 0, 0
	for _, ev := range j.Events {
		switch ev["event"] {
		case "mutation_started", "mutation_observed":
			if ev["action_id"] != z.selectedActions[n.record] {
				return r, unproven
			}
			if ev["event"] == "mutation_started" {
				starts++
			} else if ev["modified"] == true && starts == 1 {
				observed++
			} else {
				return r, unproven
			}
		case "plan_accepted", "operation_finished", "verification_finished":
		default:
			return r, unproven
		}
	}
	count := observed - 1
	if starts != 1 || count <= 0 || count >= len(requests) {
		return r, unproven
	}
	removed, remaining := requests[:count], slices.Clone(requests[count:])
	slices.Sort(remaining)
	c.claims = c.collectClaims()
	if c.claims.err != nil {
		return r, c.claims.err
	}
	root, suffix, err := c.checkedFamily(remaining, true)
	if err != nil || root != n.record || len(remaining) > 1 && !slices.Equal(suffix, requests[count:]) {
		return r, changed
	}
	titles, err := freezeTitleIndex(c, []string{root})
	if err != nil || titles["after"] != z.titleIndex["after"] || titles != nil && (canonical(titles["lines"]) != canonical(len(remaining)) || canonical(z.titleIndex["lines"]) != canonical(len(requests))) {
		return r, changed
	}
	// Reconstruct only the derived child set for the original root hash.
	// A remaining row, edge, rollout or index line still contributes a
	// separate leaf and cannot disappear from the keeper comparison.
	if c.children[root] == nil {
		c.children[root] = map[string]bool{}
	}
	for _, id := range removed {
		c.children[root][id] = true
	}
	leaves, err := digestLeaves(c, true)
	if err != nil {
		return r, err
	}
	for _, id := range remaining {
		if leaves[id] == "" || leaves[id] != z.selectedBefore[id] {
			return r, changed
		}
		delete(leaves, id)
	}
	if hash(leaves) != n.scope["keeper_digest"] {
		return r, changed
	}
	r.Goal, r.ScanComplete = "completed_with_residuals", true
	r.Details = doc{"verified_guardian_prefix": removed, "remaining_thread_ids": remaining}
	return r, nil
}

// An unstarted approval describes the original physical store, including
// selected and retained rows and the title index. After dispatch the expected
// state is different and only verifyEnd can establish success.
func (n nativeParent) checkOriginal() error {
	_, current, err := n.proof.inspect(nil)
	if err != nil {
		return err
	}
	if str(n.scope["original_leaf_digest"]) != hash(current) {
		return changed
	}
	return n.proof.checkTitleIndex(false)
}

func (n nativeParent) command(command, verb string, o options) (any, int, bool) {
	id, approvedHash := str(n.doc["operation_id"]), str(n.doc["plan_sha256"])
	deny := func(code string, e error) (any, int, bool) {
		return nativeParentFailure(command, verb, id, approvedHash, code, e)
	}
	if failure := n.checkRequest(verb, o); failure != nil {
		return deny(failure.kind, failure)
	}
	root, childID, childHash := n.proof.root, str(n.child["operation_id"]), str(n.child["plan_sha256"])
	closure := targetClosure
	if n.proof.frontend.cindyJoint() {
		closure = cindyTargetClosure
	}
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
		if !j.BoundTo(childHash) {
			return uncertain(errors.New("the accepted child differs from the reviewed parent action"))
		}
		fact["previously_completed"] = j.PreviouslyCompleted()
		fact["modified"], fact["mutation_started"] = j.MutationFacts()
		for _, last := range []doc{j.State, j.Result, j.Receipt} {
			if last["goal_status"] != nil {
				fact["goal_status"] = last["goal_status"]
			}
			if last["blockers"] != nil {
				fact["blockers"] = last["blockers"]
			}
		}
		if j.Locked {
			return uncertain(errors.New("the original child has an unresolved apply lock"))
		}
	}
	started := fact["mutation_started"] == true
	if !started && (verb == "verify" || verb == "status" && fact["goal_status"] == "ready") {
		if err := n.checkOriginal(); err != nil {
			return uncertain(err)
		}
	} else if e := n.proof.validateSource(nil); e != nil {
		return uncertain(e)
	}
	if verb == "status" {
		// A cold unstarted approval must not advertise a replaced provider.
		// Started operations remain queryable even after uninstall or upgrade.
		if !started && fact["goal_status"] == "ready" && (n.proof.frontend.client == "native" || n.proof.frontend.cindyJoint()) {
			if e := closure(root, 0); e != nil {
				return deny("native_clients_running", e)
			}
		}
		if missing && fact["goal_status"] == "ready" {
			image, err := observeRuntime(str(n.runtime["path"]))
			if err != nil || canonical(image.wire()) != canonical(n.runtime) {
				return deny("native_runtime_mismatch", errors.New("approved Codex executable is unavailable or changed"))
			}
		}
		return n.view(command, verb, fact)
	}
	if verb == "verify" || started || fact["modified"] == true || j.Receipt != nil {
		if !started {
			if !missing && verb == "apply" {
				return n.view(command, verb, fact)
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
			result, err := n.proof.verifyEnd(j.State["mutation_started"] == true, str(n.scope["keeper_digest"]))
			if err != nil && verb == "verify" && result.ScanComplete && result.Modified && n.proof.frontend.client == "native" && n.owner["thread_delete_requests"] != nil && !j.PreviouslyCompleted() {
				if e := targetClosure(root, 0); e != nil {
					return result, e
				}
				if e := n.proof.validateSource(nil); e != nil {
					return result, e
				}
				return n.verifyGuardianPrefix(j, preparedSnapshot(root))
			}
			return result, err
		})
		if e != nil {
			return uncertain(e)
		}
		if r["receipt_sha256"] != nil {
			if e = legacy.WithApprovedReceipt(root, childID, childHash, r, func() error {
				_, err := n.proof.verifyEnd(r["mutation_started"] == true, str(n.scope["keeper_digest"]))
				return err
			}); e != nil {
				return uncertain(e)
			}
		}
		if r["goal_status"] != "complete" && fact["previously_completed"] == true {
			r = shallow(r)
			r["previously_completed"] = true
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
	check := desktopClosureExcept
	if n.proof.frontend.client == "native" || n.proof.frontend.cindyJoint() {
		check = func(pid int) error { return closure(root, pid) }
	}
	if e = check(0); e != nil {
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
		return check(s.cmd.Process.Pid)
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
