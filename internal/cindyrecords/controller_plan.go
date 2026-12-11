package cindyrecords

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func cindyObj(v any) doc { a, _ := v.(map[string]any); return a }
func soleCindy(v any) doc {
	a, _ := v.([]any)
	if len(a) != 1 {
		return nil
	}
	return cindyObj(a[0])
}
func cindyCopy(d doc) doc {
	r := doc{}
	for k, v := range d {
		r[k] = v
	}
	return r
}
func cindyAllowed(o options, names string) bool {
	allowed := " " + names + " json format "
	for k, v := range o {
		if len(v) > 0 && (!strings.Contains(allowed, " "+k+" ") || len(v) > 1) {
			return false
		}
	}
	return true
}
func cindyFailure(command, verb, id, hash string, err error, started, modified bool) (any, int, bool) {
	goal, code := "blocked", 3
	if started || modified {
		goal, code = "unknown", 1
	}
	reason := controllerError(err)
	r := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": command, "subcommand": verb, "operation_id": id, "goal_status": goal, "goal_satisfied": false, "modified": modified, "mutation_started": started, "scope": doc{}, "counts": doc{}, "blockers": []doc{{"blocker_code": reason, "scope": "operation", "severity": "error", "retryable": true, "message": reason}}}
	if hash != "" {
		r["plan_sha256"] = hash
	}
	return r, code, true
}

func controllerAction(s controllerSnapshot, store string, strong bool) (doc, error) {
	evidence := s.evidence
	h, e := cindyHash(evidence)
	if e != nil {
		return nil, e
	}
	aid := controllerFamily + ":" + h[:32]
	target := doc{"storage_id": store, "thread_id": s.id}
	impact := doc{
		"external_action_payload": doc{"completion_scope": controllerOnly, "frontend_session_id": s.id}, "external_engine": s.proof["engine"], "external_storage_root": filepath.Dir(s.database),
		"frontend_session_database_paths": []string{s.database}, "frontend_session_evidence": []doc{evidence}, "frontend_references_preserved": true,
		"owner_client": "cindy", "owner_process_root": s.profile, "resource_path": s.database,
	}
	for _, k := range strings.Fields("affected_thread_ids conversation_metadata_fingerprints descendant_thread_ids desktop_database_paths desktop_global_state_paths external_artifact_paths frontend_database_paths frontend_project_database_paths frontend_project_evidence frontend_reference_evidence indexed_thread_ids legacy_residual_thread_ids relation_database_paths relation_evidence rollout_paths rollout_state_fingerprints") {
		impact[k] = []string{}
	}
	for _, k := range strings.Fields("descendant_thread_count desktop_catalog_record_count desktop_global_state_reference_count external_artifact_count frontend_reference_count frontend_residual_count index_record_count legacy_residual_line_count rollout_file_count") {
		impact[k] = 0
	}
	capability := doc{"implemented": true, "kind": controllerFamily, "mutation_family": controllerFamily, "requires_clients_closed": true, "verifies_by": "approved_frontend_session_rows_and_dependencies_absent"}
	bind := doc{"action_id": aid, "affected_thread_ids": []string{s.id}, "capability": capability, "impact": impact, "kind": controllerFamily, "observation_ids": []string{}, "snapshot_fingerprint": h, "storage_id": store, "thread_id": s.id}
	if strong {
		bind["cindy_controller_witness"] = s.witness
	}
	resource := doc{"kind": "frontend_session", "target": target, "database_paths": []string{s.database}, "evidence": []doc{evidence}, "owner_client": "cindy", "owner_process_root": s.profile}
	return doc{"action_id": aid, "available": true, "binding": bind, "classification": "orphan_frontend", "impact": impact, "kind": controllerFamily, "observation_ids": []string{}, "requires_explicit_selection": true, "resource": resource, "risk": "high", "snapshot_fingerprint": h, "target": target}, nil
}
func cindyDocument(s controllerSnapshot, id, path string, strong bool) (doc, error) {
	root := filepath.Dir(s.database)
	store := "storage-" + sum([]byte(root))[:16]
	action, e := controllerAction(s, store, strong)
	if e != nil {
		return nil, e
	}
	scope := doc{"client": "cindy", "record_ids": []string{s.id}, "engines": []string{}, "projects": []string{}, "all_projects": false, controllerOnly: true}
	bd := doc{"batch_id": store + ":" + controllerFamily + ":" + root + ":" + s.database, "child_operation_id": id + "-1", "storage_id": store, "mutation_family": controllerFamily, "resource_key": []string{root, s.database}, "action_ids": []string{str(action["action_id"])}, "action_count": 1, "project": nil, "project_paths": []string{}, "engine": s.proof["engine"], "location": root}
	reason := "Native Codex/Pi/Claude deletion, exact Cindy reference cleanup, and terminal/explicitly selected session-row cleanup are supported; project-item deletion requires a registered writer"
	caps := doc{"client": "cindy", "engine": s.proof["engine"], "inventory": true, "native_delete": true, "frontend_session_delete": true, "frontend_reference_delete": true, "frontend_project_delete": false, "remote_delete": false, "verify": true, "mode": "partial", "reason": reason, "blocker_codes": []string{}, "blockers": []doc{}}
	if strong {
		caps["native_delete"] = false
		caps["frontend_reference_delete"] = false
		caps["reason"] = "This plan selects the local Cindy controller task and its qualified SQLite dependencies."
	}
	fp, e := cindyHash(s.proof)
	if e != nil {
		return nil, e
	}
	sid, e := cindyHash(doc{"platforms": []string{"cindy"}, "storages": []any{}, "records": []any{}, "evidence": []any{}, "failures": []any{}})
	if e != nil {
		return nil, e
	}
	p := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "operation_id": id, "plan_path": path, "scope": scope, "capabilities": doc{str(s.proof["engine"]): caps}, "actions": []doc{action}, "child_batches": []doc{bd}, "counts": doc{"action_count": 1, "blocked_count": 0, "batch_count": 1}, "storages": []doc{{"storage_id": store, "path": root, "label": "Cindy remote task database", "scan_status": "ok", "errors": []string{}}}, "snapshot_id": "snapshot:v1:" + sid, "cleanup_plan_fingerprint": fp, "blockers": []doc{}, "goal_status": "ready", "related_stores": doc{"magpie": doc{"scope": "excluded", "included": false, "excluded": []string{"other_profiles", "request_archives", "remote_sync_and_backups", "webview_and_os_caches"}}}}
	p["plan_sha256"], e = legacy.PlanHash(p)
	return p, e
}
func controllerNewPlan(o options) (any, int, bool) {
	fail := func(e error) (any, int, bool) { return cindyFailure("delete", "plan", "", "", e, false, false) }
	if !cindyAllowed(o, "delete_action client cindy_controller_only cindy_root cindy_db record_id out") || last(o, "cindy_controller_only") != "true" || len(o["record_id"]) != 1 {
		return fail(bad("cindy_controller_only_exact_remote_task_required"))
	}
	dbpath, profile, sid := last(o, "cindy_db"), last(o, "cindy_root"), last(o, "record_id")
	if strings.TrimSpace(sid) != sid || sid == "" || len(sid) > 512 || strings.ContainsAny(sid, "\x00\r\n") {
		return fail(bad("cindy_controller_only_exact_remote_task_required"))
	}
	if profile == "" {
		profile = filepath.Dir(dbpath)
	}
	if filepath.Clean(profile) != profile || filepath.Clean(dbpath) != dbpath || hostfs.Local(profile) == "" || hostfs.Local(dbpath) == "" || archived(filepath.Base(dbpath)) {
		return fail(bad("cindy_controller_physical_path_required"))
	}
	if legacy.PathSpelling(filepath.Dir(dbpath)) != legacy.PathSpelling(profile) {
		return fail(bad("cindy_controller_account_database_relation_unqualified"))
	}
	s, e := readController(dbpath, profile, sid, false)
	if e != nil {
		return fail(e)
	}
	preview := cindyFrozen{database: dbpath, profile: profile, id: sid, proof: s.proof, evidence: s.evidence}
	if _, e = transformController(preview, s.witness); e != nil {
		return fail(e)
	}
	var nonce [5]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return fail(e)
	}
	id := "cindy-" + time.Now().Format("20060102T150405") + "-" + hex.EncodeToString(nonce[:])
	requested := last(o, "out")
	path, e := legacy.PlanLocation(id, requested)
	if e != nil {
		return fail(e)
	}
	if rel, err := filepath.Rel(profile, path); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return fail(bad("cindy_controller_output_overlaps_store"))
	}
	p, e := cindyDocument(s, id, path, true)
	if e != nil {
		return fail(e)
	}
	if e = legacy.SavePlan(path, p); e != nil {
		return fail(e)
	}
	// Preserve access by original ID even when the operator exports a copy.
	authority, e := legacy.PlanLocation(id, "")
	if e != nil {
		return fail(e)
	}
	if path != authority {
		if e = legacy.SavePlan(authority, p); e != nil {
			return fail(e)
		}
	}
	result := cindyCopy(p)
	result["command"], result["subcommand"], result["goal_satisfied"] = "delete", "plan", false
	return result, 0, true
}

type cindyFrozen struct {
	plan, action, proof, evidence, witness, batch, child doc
	database, profile, id, op, path                      string
}

func cindyFrozenPlan(p doc) (cindyFrozen, error) {
	f := cindyFrozen{plan: p, op: str(p["operation_id"]), path: str(p["plan_path"])}
	f.action = soleCindy(p["actions"])
	f.batch = soleCindy(p["child_batches"])
	impact := cindyObj(f.action["impact"])
	f.evidence = soleCindy(impact["frontend_session_evidence"])
	f.proof = cindyObj(f.evidence["remote_native"])
	f.database, f.profile, f.id = str(f.proof["database"]), str(f.proof["profile_root"]), str(f.proof["session_id"])
	f.witness = cindyObj(cindyObj(f.action["binding"])["cindy_controller_witness"])
	if p["schema_version"] != "larj.operation-plan.v1" || f.proof["completion_scope"] != controllerOnly || f.id == "" || hostfs.Local(f.database) == "" || hostfs.Local(f.profile) == "" || filepath.Dir(f.database) != f.profile || f.proof["session_id"] != f.evidence["session_id"] || f.proof["database"] != f.evidence["database"] {
		return f, bad("cindy_controller_only_scope_invalid")
	}
	if f.witness != nil {
		if f.witness["schema"] != witnessType {
			return f, bad("cindy_controller_witness_unverified")
		}
		for _, k := range []string{"schema_sha256", "expected_rows_sha256", "original_rows_sha256", "original_file_sha256"} {
			v := str(f.witness[k])
			if len(v) != 64 {
				return f, bad("cindy_controller_witness_unverified")
			}
			if _, e := hex.DecodeString(v); e != nil {
				return f, bad("cindy_controller_witness_unverified")
			}
		}
	}
	s := controllerSnapshot{database: f.database, profile: f.profile, id: f.id, evidence: f.evidence, proof: f.proof, witness: f.witness}
	want, e := cindyDocument(s, f.op, f.path, f.witness != nil)
	if e != nil || !sameCindy(want, p) {
		return f, bad("cindy_controller_frozen_document_changed")
	}
	f.child, e = legacy.ChildDocument(p, f.batch)
	return f, e
}

func cindyJournalFacts(j legacy.BatchJournal) (bool, bool) {
	m, t := false, false
	for _, v := range []doc{j.Receipt, j.Result, j.State} {
		m = m || v["modified"] == true
		t = t || v["mutation_started"] == true || v["mutation_attempted"] == true
	}
	for _, v := range j.Events {
		t = t || v["event"] == "mutation_started"
		m = m || v["event"] == "mutation_observed" && v["modified"] == true
	}
	return m, t
}
func (f cindyFrozen) view(cmd, verb, goal string, m, t bool, err error) (any, int, bool) {
	if err != nil {
		v, code, handled := cindyFailure(cmd, verb, f.op, str(f.plan["plan_sha256"]), err, t, m)
		if goal == "unknown" {
			v.(doc)["goal_status"] = "unknown"
			code = 1
		}
		return v, code, handled
	}
	r := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": cmd, "subcommand": verb, "operation_id": f.op, "plan_sha256": f.plan["plan_sha256"], "plan_path": f.path, "scope": f.plan["scope"], "goal_status": goal, "goal_satisfied": goal == "complete", "modified": m, "mutation_started": t, "blockers": []any{}, "counts": f.plan["counts"], "batches": []doc{{"child_operation_id": f.child["operation_id"], "status": goal, "modified": m, "mutation_started": t}}}
	code := 0
	if goal == "unknown" {
		code = 1
	} else if goal == "blocked" || goal == "completed_with_residuals" {
		code = 3
	}
	return r, code, true
}
func (f cindyFrozen) physical(after bool) (controllerSnapshot, error) {
	var empty controllerSnapshot
	dbid, pid, e := controllerIDs(f.database, f.profile)
	if e != nil || dbid != f.proof["database_id"] || pid != f.proof["profile_id"] {
		return empty, bad("cindy_controller_database_or_profile_changed")
	}
	s, e := readController(f.database, f.profile, f.id, after)
	if e != nil {
		return s, e
	}
	if s.present && !sameCindy(s.evidence, f.evidence) {
		return s, bad("cindy_controller_task_changed")
	}
	if f.witness != nil {
		expected := f.witness["original_rows_sha256"]
		if !s.present {
			expected = f.witness["expected_rows_sha256"]
		} else if s.witness["original_file_sha256"] != f.witness["original_file_sha256"] {
			return s, bad("cindy_controller_frozen_database_bytes_changed")
		}
		if s.witness["schema_sha256"] != f.witness["schema_sha256"] || s.witness["original_rows_sha256"] != expected {
			return s, bad("cindy_controller_frozen_rows_changed")
		}
	}
	return s, nil
}
func (f cindyFrozen) dispatch(cmd, verb string, o options) (any, int, bool) {
	if last(o, "operation_id") != f.op {
		return f.view(cmd, verb, "blocked", false, false, bad("cindy_controller_operation_id_mismatch"))
	}
	j, e := legacy.LookupBatch(filepath.Dir(f.database), str(f.child["operation_id"]))
	missing := errors.Is(e, os.ErrNotExist)
	m, t := cindyJournalFacts(j)
	if e != nil && !missing {
		m, t, _ = legacy.InterruptedFacts(filepath.Dir(f.database), str(f.child["operation_id"]), str(f.child["plan_sha256"]))
		return f.view(cmd, verb, "unknown", m, t, bad("cindy_controller_journal_contended"))
	}
	if !missing {
		anchor := j.Plan
		if anchor == nil {
			anchor = j.Receipt
		}
		if anchor["plan_sha256"] != f.child["plan_sha256"] {
			return f.view(cmd, verb, "unknown", m, t, bad("cindy_controller_journal_mismatch"))
		}
	}
	allowed := "operation_id plan"
	if verb == "apply" {
		allowed += " delete_action authorized_plan_sha256 clients_closed cindy_controller_only"
	}
	if !cindyAllowed(o, allowed) {
		return f.view(cmd, verb, "blocked", m, t, bad("cindy_controller_unqualified_option"))
	}
	if verb == "apply" && (last(o, "authorized_plan_sha256") != f.plan["plan_sha256"] || last(o, "clients_closed") != "true") {
		return f.view(cmd, verb, "blocked", m, t, bad("cindy_controller_approval_and_closed_required"))
	}
	if j.Locked {
		return f.view(cmd, verb, "unknown", m, t, bad("cindy_controller_original_dispatch_unresolved"))
	}
	if m || t {
		goal := "unknown"
		root, cid, ch := filepath.Dir(f.database), str(f.child["operation_id"]), str(f.child["plan_sha256"])
		e = legacy.WithObservedBatch(root, cid, ch, func(now legacy.BatchJournal) error {
			m, t = cindyJournalFacts(now)
			last := now.Result
			if last == nil {
				last = now.Receipt
			}
			if !m || !t || last["goal_status"] != "complete" {
				return bad("cindy_controller_original_dispatch_unresolved")
			}
			if verb == "status" && f.witness == nil && now.Result["cindy_controller_witness"] == nil {
				goal = "complete"
				return nil
			}
			s, err := f.physical(true)
			if err != nil {
				return err
			}
			if s.present {
				return bad("cindy_controller_target_reappeared_or_unresolved")
			}
			expected := f.witness
			if expected == nil {
				expected = cindyObj(now.Result["cindy_controller_witness"])
			}
			if expected["schema"] != witnessType || s.witness["schema_sha256"] != expected["schema_sha256"] || s.witness["original_rows_sha256"] != expected["expected_rows_sha256"] {
				return bad("cindy_controller_historical_neighbour_evidence_unavailable")
			}
			backup := filepath.Join(f.profile, ".larj-cindy-session-"+str(f.plan["plan_sha256"])[:18])
			if _, err = os.Lstat(backup); !os.IsNotExist(err) {
				return bad("cindy_controller_private_recovery_retained")
			}
			goal = "complete"
			return nil
		})
		return f.view(cmd, verb, goal, m, t, e)
	}
	s, e := f.physical(true)
	if e != nil {
		return f.view(cmd, verb, "blocked", m, t, e)
	}
	if !s.present {
		return f.view(cmd, verb, "unknown", m, t, bad("cindy_controller_absence_without_commit"))
	}
	if verb == "status" && j.Result["goal_status"] == "blocked" {
		v, code, handled := f.view(cmd, verb, "blocked", m, t, nil)
		v.(doc)["blockers"] = j.Result["blockers"]
		return v, code, handled
	}
	if verb == "apply" {
		if f.witness == nil && !oldControllerWriteScope(f.evidence) {
			return f.view(cmd, verb, "blocked", m, t, bad("cindy_controller_old_dependent_rows_unfrozen"))
		}
		result, err := legacy.ExecuteBatch(filepath.Dir(f.database), f.child, func(mark legacy.Checkpoint) (legacy.BatchResult, error) { return controllerWrite(f, s.witness, mark) })
		if err != nil {
			m, t, _ = legacy.InterruptedFacts(filepath.Dir(f.database), str(f.child["operation_id"]), str(f.child["plan_sha256"]))
			return f.view(cmd, verb, "blocked", m, t, err)
		}
		m, t = result["modified"] == true, result["mutation_started"] == true
		if result["goal_status"] != "complete" {
			r, rc, handled := f.view(cmd, verb, str(result["goal_status"]), m, t, nil)
			r.(doc)["blockers"] = result["blockers"]
			return r, rc, handled
		}
		fresh, err := f.physical(true)
		if err != nil || fresh.present || fresh.witness["original_rows_sha256"] != s.witness["expected_rows_sha256"] {
			return f.view(cmd, verb, "unknown", m, t, bad("cindy_controller_committed_state_changed"))
		}
		return f.view(cmd, verb, "complete", m, t, nil)
	}
	if verb == "verify" {
		r, _, _ := f.view(cmd, verb, "completed_with_residuals", false, false, nil)
		d := r.(doc)
		delete(d, "plan_path")
		d["scope"], d["batches"] = doc{}, []any{}
		d["related_stores"] = f.plan["related_stores"]
		d["residual_action_ids"] = []any{f.action["action_id"]}
		d["counts"] = doc{"batch_count": 0, "action_count": 0, "residual_count": 1}
		d["blockers"] = []doc{{"blocker_code": "residual_records", "scope": "operation", "severity": "error", "retryable": true, "message": "approved records remain"}}
		return d, 3, true
	}
	if verb == "status" {
		v, _, _ := f.view(cmd, verb, "ready", false, false, nil)
		d := v.(doc)
		delete(d, "plan_path")
		delete(d, "counts")
		b := cindyCopy(f.batch)
		if b["project"] == nil {
			delete(b, "project")
		}
		b["status"] = "pending"
		d["batches"] = []doc{b}
		return d, 0, true
	}
	return f.view(cmd, verb, "ready", false, false, nil)
}

func ControllerOperation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	cmd, verb := words[0], last(o, "delete_action")
	if cmd == "operation" && len(words) == 2 {
		verb = words[1]
	}
	if cmd == "delete" && verb == "plan" && last(o, "client") == "cindy" && last(o, "cindy_controller_only") == "true" {
		return controllerNewPlan(o)
	}
	if !(cmd == "delete" && verb == "apply" || cmd == "operation" && (verb == "status" || verb == "verify")) {
		return nil, 0, false
	}
	op, path := last(o, "operation_id"), last(o, "plan")
	if path == "" {
		var e error
		path, e = legacy.PlanLocation(op, "")
		if e != nil {
			return nil, 0, false
		}
	}
	p, e := legacy.ReadPlan(path)
	if e != nil {
		return nil, 0, false
	}
	scope := cindyObj(p["scope"])
	if scope["client"] != "cindy" || scope[controllerOnly] != true {
		return nil, 0, false
	}
	f, e := cindyFrozenPlan(p)
	if e != nil {
		return cindyFailure(cmd, verb, op, str(p["plan_sha256"]), e, false, false)
	}
	return f.dispatch(cmd, verb, o)
}
