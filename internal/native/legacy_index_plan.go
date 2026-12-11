package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func aggregateActionID(storage string) string {
	return aggregateKind + "-" + hash(doc{"storage_id": storage, "thread_id": aggregateThread, "action_kind": aggregateKind})[:24]
}
func aggregateScope(c *catalog, o options) error {
	if e := protection(c, o); e != nil {
		return e
	}
	checked := *c
	checked.legacy = map[string]map[string]bool{}
	checked.failures = nil
	for _, f := range c.failures {
		if f["source"] != "legacy-index" {
			checked.failures = append(checked.failures, f)
		}
	}
	if len(checked.failures) != 0 {
		return errors.New("native inventory has independent read failures")
	}
	r, rc := scan(&checked, options{})
	if rc != 0 || r["count"] != 0 {
		return errors.New("a separate frontend or native finding prevents isolated aggregate repair")
	}
	return nil
}
func aggregateCounts(s *aggregateSnapshot) doc {
	c := zeroCounts()
	c["finding_count"] = 1
	c["issue_group_count"] = 1
	c["root_action_count"] = 1
	c["affected_thread_count"] = len(s.residual)
	c["artifact_count"] = len(s.removed)
	c["legacy_residual_line_count"] = len(s.removed)
	c["legacy_residual_unique_thread_count"] = len(s.residual)
	return c
}
func aggregateAction(s *aggregateSnapshot, sid string) doc {
	impact := doc{"affected_thread_ids": []string{}, "legacy_expected_sha256": s.expectedSHA, "legacy_original_sha256": s.originalSHA, "legacy_residual_thread_ids": s.residual, "legacy_residual_line_count": len(s.removed), "resource_path": s.path, "frontend_references_preserved": true}
	capability := doc{"implemented": true, "kind": aggregateKind, "mutation_family": aggregateKind, "requires_clients_closed": true, "verifies_by": "approved_legacy_lines_absent"}
	return doc{"action_id": aggregateActionID(sid), "affected_thread_ids": []string{aggregateThread}, "kind": aggregateKind, "capability": capability, "impact": impact, "observation_ids": []string{"observation-" + s.originalSHA[:20]}, "snapshot_fingerprint": s.fingerprint, "storage_id": sid, "thread_id": aggregateThread}
}
func (s *aggregateSnapshot) directoryMetadata() []doc {
	var approved []doc
	add := func(path string, id doc) {
		approved = append(approved, doc{"path": path, "identity": []any{id["device"], id["inode"]},
			"reason": "NTFS rollout membership and directory timestamps, including rollback"})
	}
	add(s.root, s.owner)
	for _, name := range []string{"sessions", "archived_sessions"} {
		path := filepath.Join(s.root, name)
		if id := s.trees[path]; id != nil {
			add(path, id)
		}
	}
	return approved
}

func aggregatePlan(c *catalog, o options) (any, int, bool) {
	if !c.hasDB {
		return nil, 0, false
	}
	if hostfs.NewProbe().Entry(filepath.Join(c.root, aggregateName)).Status == "missing" {
		return nil, 0, false
	}
	decline := func(code string, e error) (any, int, bool) {
		v, rc := blocked("agent", code, e.Error())
		return v, rc, true
	}
	s, e := freezeAggregate(c.root)
	if e != nil {
		return decline("native_legacy_index_unqualified", e)
	}
	if len(s.residual) == 0 || !s.hasObservedResidual {
		return nil, 0, false
	}
	if e = nativeOptions(o, "operation out"); e != nil {
		return decline("unsupported_native_scope", e)
	}
	if v := val(o, "operation"); v != "" && v != "purge" {
		return decline("unsupported_native_scope", errors.New("only a native purge plan can approve this aggregate repair"))
	}
	if len(o["platform"]) != 1 || o["platform"][0] != "native" || len(o["codex_home"]) != 1 || val(o, "codex_home") == "" || len(o["appdata"]) != 0 {
		return decline("unsupported_native_scope", errors.New("aggregate repair requires the explicit original native home and platform"))
	}
	if e = aggregateScope(c, o); e != nil {
		return decline("native_legacy_index_unqualified", e)
	}
	sid := "storage-" + sha([]byte(s.root))[:16]
	a := aggregateAction(s, sid)
	counts := aggregateCounts(s)
	now := time.Now().UTC()
	var nonce [6]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return decline("plan_identity_unavailable", e)
	}
	id := "purge-" + now.Format("20060102T150405Z") + "-" + hex.EncodeToString(nonce[:])
	path, e := legacy.PlanLocation(id, val(o, "out"))
	if e != nil {
		return decline("plan_write_failed", e)
	}
	storage := doc{"storage_id": sid, "path": s.root, "label": filepath.Base(s.root) + " data directory", "codex_bin_hint": nil, "scan_status": "ok", "errors": []string{}}
	plt := []string{"native"}
	plan := doc{
		"schema_version": "larj.agent-plan.v1", "document_type": "agent_cleanup_plan",
		"mode": "agent", "operation": "purge", "operation_id": id, "created_at": now.Format(time.RFC3339Nano),
		"target": doc{"platforms": plt, "codex_home": s.root, "storage_id": sid, "storage": storage},
		"scan": doc{
			"scan_complete": true, "errors": []string{},
			"cleanup_plan_fingerprint": hash(doc{"scope": "native.aggregate.v1", "storage": storage, "snapshot": s.fingerprint}),
		},
		"scan_options": doc{"codex_home": s.root, "platforms": plt}, "counts": counts,
		"authorization":        doc{"authorization_required": true, "mutation_kind": aggregateKind, "root_actions": []doc{a}, "blockers": []doc{}},
		"native_legacy_repair": aggregateProof(s),
	}
	if runtime.GOOS == "windows" && len(s.trees) != 0 {
		plan["approved_directory_metadata"] = s.directoryMetadata()
	}
	h, e := legacy.PlanHash(plan)
	if e != nil {
		return decline("invalid_native_plan", e)
	}
	plan["plan_sha256"] = h
	if e = legacy.SavePlan(path, plan); e != nil {
		return decline("plan_write_failed", e)
	}
	summary := doc{"schema_version": "larj.agent-plan-summary.v1", "document_type": "agent_plan_summary", "command": "agent", "subcommand": "plan", "mode": "agent", "phase": "completed", "operation": "purge", "operation_id": id, "plan_path": path, "plan_sha256": h, "counts": counts, "blockers": []doc{}, "selected_action_ids": []string{str(a["action_id"])}, "authorization_required": true, "mutation_kind": aggregateKind}
	if metadata, ok := plan["approved_directory_metadata"]; ok {
		summary["approved_directory_metadata"] = metadata
	}
	return summary, 0, true
}
func aggObject(v any) doc        { m, _ := v.(map[string]any); return m }
func aggregateObject(id doc) doc { return doc{"device": id["device"], "inode": id["inode"]} }
func aggActions(p doc) (doc, bool) {
	auth := aggObject(p["authorization"])
	if auth["mutation_kind"] != aggregateKind {
		return nil, false
	}
	a, ok := auth["root_actions"].([]any)
	if !ok || len(a) != 1 {
		return nil, true
	}
	return aggObject(a[0]), true
}
func aggregateBound(p, action doc, root string) error {
	target, scan, opt, auth := aggObject(p["target"]), aggObject(p["scan"]), aggObject(p["scan_options"]), aggObject(p["authorization"])
	sid := "storage-" + sha([]byte(root))[:16]
	if p["schema_version"] != "larj.agent-plan.v1" || p["document_type"] != "agent_cleanup_plan" || p["mode"] != "agent" || p["operation"] != "purge" || auth["authorization_required"] != true || canonical(auth["blockers"]) != "[]" || scan["scan_complete"] != true || canonical(scan["errors"]) != "[]" || target["codex_home"] != root || target["storage_id"] != sid || canonical(target["platforms"]) != "[\"native\"]" || len(opt) != 2 || opt["codex_home"] != root || canonical(opt["platforms"]) != "[\"native\"]" {
		return unproven
	}
	if action["action_id"] != aggregateActionID(sid) || action["storage_id"] != sid || action["kind"] != aggregateKind || action["thread_id"] != aggregateThread || canonical(action["affected_thread_ids"]) != canonical([]string{aggregateThread}) {
		return unproven
	}
	storage := aggObject(target["storage"])
	if hostfs.Local(root) == "" || storage["path"] != root || storage["storage_id"] != sid || storage["scan_status"] != "ok" || storage["codex_bin_hint"] != nil || canonical(storage["errors"]) != "[]" {
		return unproven
	}
	capability := doc{"implemented": true, "kind": aggregateKind, "mutation_family": aggregateKind, "requires_clients_closed": true, "verifies_by": "approved_legacy_lines_absent"}
	if canonical(action["capability"]) != canonical(capability) {
		return unproven
	}
	impact := aggObject(action["impact"])
	if impact["resource_path"] != filepath.Join(root, aggregateName) || impact["frontend_references_preserved"] != true {
		return unproven
	}
	for k, v := range impact {
		switch k {
		case "resource_path", "frontend_references_preserved", "legacy_expected_sha256", "legacy_original_sha256", "legacy_residual_thread_ids", "legacy_residual_line_count":
		default:
			switch canonical(v) {
			case "null", "false", "0", "[]", "{}", "\"\"":
			default:
				return errors.New("the approved index action also describes unrelated resources")
			}
		}
	}
	return nil
}
func aggregateBefore(s *aggregateSnapshot, p, a doc) error {
	if err := aggregateBound(p, a, s.root); err != nil {
		return err
	}
	impact := aggObject(a["impact"])
	if a["snapshot_fingerprint"] != s.fingerprint || impact["legacy_original_sha256"] != s.originalSHA || impact["legacy_expected_sha256"] != s.expectedSHA || canonical(impact["legacy_residual_thread_ids"]) != canonical(s.residual) || canonical(impact["legacy_residual_line_count"]) != canonical(len(s.removed)) || canonical(p["counts"]) != canonical(aggregateCounts(s)) || !s.hasObservedResidual {
		return errors.New("approved physical index, line set, or live evidence has changed")
	}
	metadata, approved := p["approved_directory_metadata"]
	if len(s.trees) != 0 || approved {
		if len(s.trees) == 0 || p["native_legacy_repair"] == nil || canonical(metadata) != canonical(s.directoryMetadata()) {
			return errors.New("existing rollout directories require an exact membership and timestamp approval")
		}
	}
	if scope, present := p["native_legacy_repair"]; present && canonical(scope) != canonical(aggregateProof(s)) {
		return changed
	}
	return nil
}
func aggregateQueryPlan(words []string, o options) (doc, doc, string, bool) {
	if len(words) != 2 || (!slices.Contains([]string{"agent", "operation"}, words[0])) || !slices.Contains([]string{"status", "verify", "apply"}, words[1]) {
		return nil, nil, "", false
	}
	path := val(o, "plan")
	id := val(o, "operation_id")
	if path == "" && id != "" {
		root := val(o, "operation_home")
		if root == "" {
			root = val(o, "codex_home")
		}
		if root != "" {
			path, _ = legacy.BatchPlanLocation(root, id)
		}
		if path == "" {
			path, _ = legacy.PlanLocation(id, "")
		}
	}
	if path == "" {
		return nil, nil, "", false
	}
	p, e := legacy.ReadPlan(path)
	if e != nil {
		return nil, nil, "", false
	}
	a, ok := aggActions(p)
	t := aggObject(p["target"])
	return p, a, str(t["codex_home"]), ok
}
