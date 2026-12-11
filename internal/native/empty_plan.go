package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func zeroCounts() doc {
	return doc{"finding_count": 0, "issue_group_count": 0, "root_action_count": 0, "affected_thread_count": 0, "artifact_count": 0, "blocked_group_count": 0, "legacy_residual_line_count": 0, "legacy_residual_unique_thread_count": 0}
}

func emptyFingerprint() string {
	empty := []doc{}
	return hash(doc{"storages": empty, "conversations": empty, "actions": empty, "errors": empty})
}

func emptyScope(c *catalog) (doc, error) {
	root, err := ownerID(c.root)
	if err != nil {
		return nil, err
	}
	if !c.hasDB && (len(c.rollouts) > 0 || len(c.legacy) > 0) {
		return nil, errors.New("native artifacts are present but their original index cannot be verified")
	}
	var database doc
	if c.hasDB {
		database, err = plainID(filepath.Join(c.root, "state_5.sqlite"))
		if err != nil {
			return nil, err
		}
	}
	return doc{"directory": root, "database": database}, nil
}

// Only a full native read with a qualified owner may certify a no-action
// scope. A plan never reserves a future anomaly or includes a runtime writer.
func emptyNativePlan(c *catalog, o options) (any, int) {
	if err := nativeOptions(o, "operation out codex_bin limit"); err != nil {
		return blocked("agent", "unsupported_native_scope", err.Error())
	}
	root, e := legacy.PhysicalPath(c.root)
	if e != nil {
		return blocked("agent", "target_store_not_found", e.Error())
	}
	identity, e := emptyScope(c)
	if e != nil {
		return blocked("agent", "target_store_not_found", e.Error())
	}
	scanReport, rc := scan(c, o)
	blockers := []doc{}
	if guard := protection(c, o); guard != nil {
		blockers = append(blockers, doc{"blocker_code": "scan_incomplete", "scope": "target_store", "severity": "error", "retryable": true, "remediation": "Resolve the frontend binding and repeat the scan.", "message": guard.Error()})
	}
	if rc != 0 || scanReport["count"] != 0 {
		blockers = append(blockers, doc{"blocker_code": "native_action_requires_qualified_plan", "scope": "target_store", "severity": "error", "retryable": true, "remediation": "Review the reported findings and prepare the corresponding supported action."})
	}
	var nonce [6]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return blocked("agent", "plan_identity_unavailable", e.Error())
	}
	now := time.Now().UTC()
	id := "purge-" + now.Format("20060102T150405Z") + "-" + hex.EncodeToString(nonce[:])
	path, e := legacy.PlanLocation(id, val(o, "out"))
	if e != nil {
		return blocked("agent", "plan_write_failed", e.Error())
	}
	sid := "storage-" + sha([]byte(root))[:16]
	storage := doc{"storage_id": sid, "path": root, "label": filepath.Base(root) + " data directory", "codex_bin_hint": nil, "scan_status": "ok", "errors": []string{}}
	counts := zeroCounts()
	counts["finding_count"] = scanReport["count"]
	counts["blocked_group_count"] = len(blockers)
	platforms := []string{"native"}
	scanOpts := doc{"platforms": platforms}
	if val(o, "codex_home") != "" {
		scanOpts["codex_home"] = root
	}
	if binary := val(o, "codex_bin"); binary != "" {
		scanOpts["codex_bin"] = binary
		storage["codex_bin_hint"] = binary
	}
	plan := doc{"schema_version": "larj.agent-plan.v1", "document_type": "agent_cleanup_plan", "mode": "agent", "operation": "purge", "operation_id": id, "created_at": now.Format(time.RFC3339Nano), "native_empty_scope": identity, "target": doc{"platforms": platforms, "codex_home": root, "storage_id": sid, "storage": storage}, "scan": doc{"scan_complete": rc == 0 && len(blockers) == 0, "cleanup_plan_fingerprint": emptyFingerprint(), "errors": scanReport["errors"]}, "authorization": doc{"authorization_required": false, "root_actions": []doc{}, "mutation_kind": nil, "blockers": blockers}, "counts": counts, "scan_options": scanOpts}
	if len(blockers) > 0 {
		plan["scan"].(doc)["cleanup_plan_fingerprint"] = hash(scanReport)
	}
	plan["plan_sha256"], e = legacy.PlanHash(plan)
	if e != nil {
		return blocked("agent", "invalid_native_plan", e.Error())
	}
	response := doc{"schema_version": "larj.agent-plan-summary.v1", "document_type": "agent_plan_summary", "command": "agent", "subcommand": "plan", "mode": "agent", "phase": "completed", "operation": "purge", "operation_id": id, "plan_path": path, "plan_sha256": plan["plan_sha256"], "counts": counts, "blockers": blockers, "selected_action_ids": []string{}, "authorization_required": false, "mutation_kind": nil}
	if e = legacy.SavePlan(path, plan); e != nil {
		response["phase"], response["plan_sha256"] = "failed", ""
		response["blockers"] = []doc{{"blocker_code": "plan_write_failed", "scope": "plan_file", "severity": "error", "retryable": false, "remediation": "Choose a new --out path; plans are never overwritten.", "message": e.Error()}}
		return response, 1
	}
	return response, 0
}

func emptyOperation(words []string, o options) (any, int, bool) {
	if len(words) != 2 || words[0] != "agent" || (words[1] != "apply" && words[1] != "verify") {
		return nil, 0, false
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
		return nil, 0, false
	}
	p, e := legacy.ReadPlan(path)
	if e != nil || p["native_empty_scope"] == nil {
		return nil, 0, false
	}
	reject := func(code string, err error) (any, int, bool) {
		v, rc := blocked("agent", code, err.Error())
		return v, rc, true
	}
	target, _ := p["target"].(doc)
	root := str(target["codex_home"])
	hash := str(p["plan_sha256"])
	if id != "" && id != p["operation_id"] {
		return reject("plan_binding_changed", unproven)
	}
	if words[1] == "apply" && val(o, "authorized_plan_sha256") != hash {
		blocker := doc{"blocker_code": "authorization_hash_mismatch", "scope": "plan", "severity": "error", "retryable": true, "remediation": "Review the plan and pass its exact plan_sha256."}
		return legacy.UnacceptedAgentResult("apply", "preflight", "blocked", hash, blocker), 3, true
	}
	for _, key := range []string{"operation_home", "codex_home"} {
		if binding := val(o, key); binding != "" && legacy.PathSpelling(root) != legacy.PathSpelling(binding) {
			return reject("plan_binding_changed", unproven)
		}
	}
	result, e := legacy.ObserveEmptyBatch(root, p, words[1], func() (legacy.BatchResult, error) {
		r := legacy.BatchResult{Goal: "unknown", Details: doc{"counts": zeroCounts(), "verification_attempts": 1}}
		if words[1] == "apply" {
			if val(o, "clients_closed") != "true" {
				r.Goal = "blocked"
				r.Blockers = []doc{{"blocker_code": "clients_closed_ack_required", "scope": "target_store", "severity": "error", "retryable": true, "remediation": "Acknowledge client closure with --clients-closed."}}
				return r, nil
			}
			if e := desktopClosure(); e != nil {
				r.Blockers = []doc{{"blocker_code": "client_check_failed", "scope": "target_store", "severity": "error", "retryable": true, "remediation": "Restore reliable process inspection before applying.", "message": e.Error()}}
				return r, nil
			}
		}
		c := snapshot(root)
		physical, e := emptyScope(c)
		if e != nil || canonical(physical) != canonical(p["native_empty_scope"]) {
			return r, errors.New("the original native directory and index identity could not be confirmed")
		}
		c.lineage()
		if e = protection(c, options{}); e != nil {
			return r, e
		}
		d, rc := scan(c, options{})
		if rc != 0 {
			return r, errors.New("current native scan is incomplete")
		}
		r.ScanComplete = true
		if d["count"] != 0 {
			r.Goal = "blocked"
			r.Blockers = []doc{{"blocker_code": "target_scope_residuals_remain", "scope": "operation", "severity": "error", "retryable": true, "remediation": "Create and authorize a fresh plan for the newly observed target-scope problems."}}
		} else {
			r.Goal = "complete"
		}
		return r, nil
	})
	if e != nil {
		return reject("operation_query_unavailable", e)
	}
	if result["goal_status"] == "complete" {
		return result, 0, true
	}
	if result["goal_status"] == "blocked" {
		return result, 3, true
	}
	return result, 1, true
}
