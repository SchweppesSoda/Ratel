package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

func scope(o options) bool {
	n := o["platform"]
	client := val(o, "client")
	if client == "native" || client == "codex-native" {
		return len(n) == 0 || len(n) == 1 && (n[0] == "native" || n[0] == "codex-native")
	}
	return client == "" && len(n) == 1 && (n[0] == "native" || n[0] == "codex-native")
}
func selectedRows(c *catalog, o options) ([]doc, error) {
	rows := []doc{}
	ids := c.ids()
	selections := []string{}
	seen := map[string]bool{}
	haveSelector := false
	for _, raw := range o["thread_id"] {
		want := strings.TrimSpace(raw)
		if want == "" {
			continue
		}
		haveSelector = true
		var matches []string
		for _, id := range ids {
			if id == want {
				matches = []string{id}
				break
			}
			if strings.HasPrefix(id, want) {
				matches = append(matches, id)
			}
		}
		if len(matches) == 0 {
			return nil, errors.New("Conversation not found: " + want)
		}
		for _, id := range matches {
			if !seen[id] {
				selections = append(selections, id)
				seen[id] = true
			}
		}
	}
	if haveSelector {
		ids = selections
	}
	for _, id := range ids {
		r := c.row(id)
		keep := len(o["record_id"]) == 0
		for _, v := range o["record_id"] {
			if strings.HasPrefix(strings.ToLower(id), strings.ToLower(v)) {
				keep = true
			}
		}
		if !keep {
			continue
		}
		match := len(o["project"]) == 0
		for _, p := range o["project"] {
			if strings.Contains(strings.ToLower(str(r["summary"].(doc)["cwd"])), strings.ToLower(p)) {
				match = true
			}
		}
		if match {
			rows = append(rows, r)
		}
	}
	return rows, nil
}
func scan(c *catalog, o options) (doc, int) {
	findings := []doc{}
	talk := []doc{}
	fail := []doc{}
	putErr := func(message string) {
		fail = append(fail, doc{"platform": "native", "codex_home": c.root, "error_type": "NativeIntegrityError", "message": message})
	}
	for _, e := range c.failures {
		putErr(str(e["message"]))
	}
	if c.hasDB {
		rolloutOwners := map[string]string{}
		for id, records := range c.rollouts {
			for _, record := range records {
				rolloutOwners[legacy.PathSpelling(str(record["path"]))] = id
			}
		}
		for _, id := range c.ids() {
			if len(o["thread_id"]) > 0 {
				match := false
				for _, x := range o["thread_id"] {
					if strings.HasPrefix(id, x) {
						match = true
					}
				}
				if !match {
					continue
				}
			}
			row, rs := c.rows[id], c.rollouts[id]
			var expected string
			if row != nil && str(row["rollout_path"]) != "" {
				expected = str(row["rollout_path"])
				if !filepath.IsAbs(expected) {
					if !filepath.IsLocal(expected) {
						putErr("Indexed rollout path is unqualified")
						continue
					}
					expected = filepath.Join(c.root, expected)
				}
				rel, e := filepath.Rel(c.root, expected)
				if hostfs.Local(expected) == "" || e != nil || !filepath.IsLocal(rel) {
					putErr("Indexed rollout path is outside the selected native store")
					continue
				}
			}
			var kind, reason string
			detail := doc{"thread_delete_supported": false, "cleanable": false, "needs_quarantine": false}
			paths := []string{}
			for _, r := range rs {
				paths = append(paths, str(r["path"]))
			}
			mismatch := rolloutOwners[legacy.PathSpelling(expected)]
			if expected != "" && mismatch != "" && mismatch != id {
				kind = "index_rollout_metadata_mismatch"
				reason = "Codex thread index rollout metadata belongs to a different thread"
				detail["metadata_thread_id"], detail["indexed_rollout_path"], detail["alternate_rollout_paths"] = mismatch, expected, paths
				detail["cleanup_blocker_codes"], detail["manual_review_required"] = []string{"identity_conflict"}, true
				detail["cleanup_blocked_reason"] = "The indexed file belongs to another thread; automatic deletion could remove unrelated data."
			} else if len(rs) > 1 {
				kind = "duplicate_rollout"
				reason = "Multiple Codex rollout files contain the same thread ID"
				detail["rollout_paths"] = paths
				detail["rollout_count"], detail["indexed_rollout_path"] = len(paths), nullable(expected)
				detail["indexed_path_exists"] = mismatch != ""
				detail["manual_review_required"], detail["cleanup_blocker_codes"] = true, []string{"integrity_review_required"}
				detail["cleanup_blocked_reason"] = "Official deletion has not been verified to remove every duplicate rollout; preserve all copies for manual review."
			} else if row != nil && len(rs) == 0 {
				if expected != "" {
					if _, e := observed(expected, "file"); e == nil {
						putErr("Indexed rollout identity is missing or belongs to another thread")
						continue
					} else if !errors.Is(e, os.ErrNotExist) {
						putErr("Indexed rollout identity is unverified")
						continue
					}
				}
				kind = "index_missing_rollout"
				reason = "Codex thread index remains but its rollout is missing"
				detail["indexed_rollout_path"] = nullable(expected)
			} else if row != nil && len(rs) > 0 && !samePath(expected, paths[0]) {
				kind = "index_rollout_path_mismatch"
				reason = "Codex thread index points to a missing rollout path, but the same thread was found elsewhere"
				detail["indexed_rollout_path"] = nullable(expected)
				detail["actual_rollout_paths"] = paths
				detail["manual_review_required"], detail["cleanup_blocker_codes"] = true, []string{"integrity_review_required"}
				detail["cleanup_blocked_reason"] = "The alternate rollout may be recoverable; deletion is not a safe path repair."
			} else if row == nil && len(rs) > 0 {
				kind = "rollout_missing_index"
				reason = "Codex rollout exists without a native thread index row"
				detail["rollout_paths"] = paths
			}
			if kind == "" {
				continue
			}
			var rollout any
			var archive any
			if len(rs) > 0 {
				rollout = rs[0]
				archive = rs[0]["archived"]
			}
			if a, ok := row["archived"].(int64); ok {
				archive = a != 0
			}
			detail["finding_type"] = kind
			if kind == "rollout_missing_index" || kind == "index_missing_rollout" {
				detail["spawn_descendant_edge_count"] = len(c.children[id])
				detail["thread_delete_supported"], detail["cleanable"] = true, len(c.children[id]) == 0
				detail["cleanup_blocker_codes"], detail["cleanup_blocked_reason"] = []string{}, nil
				if len(c.children[id]) > 0 {
					detail["cleanup_blocker_codes"] = []string{"cascade_requires_explicit_scope"}
					detail["cleanup_blocked_reason"] = "thread/delete would cascade into spawned descendants."
				}
			}
			findings = append(findings, doc{"platform": "native", "platform_session_id": id, "thread_id": id, "reason": reason, "platform_updated_at_ms": nil, "codex_indexed": row != nil, "codex_archived": archive, "has_codex_artifacts": true, "rollout": rollout, "details": detail, "platform_db": filepath.Join(c.root, "state_5.sqlite"), "codex_home": c.root, "codex_bin_hint": nil})
			talk = append(talk, doc{"target": doc{"storage_id": "storage-" + sha([]byte(c.root))[:16], "thread_id": id}, "codex_home": c.root, "summary": c.summary(id)})
		}
	}
	if c.hasDB {
		for _, id := range keys(c.parents) {
			parents := c.parents[id]
			if len(parents) != 1 || parents[id] || c.rows[id] == nil && len(c.rollouts[id]) == 0 {
				putErr("Native relationship requires reconciliation for child " + id)
				continue
			}
			for parent := range parents {
				if c.rows[parent] == nil && len(c.rollouts[parent]) == 0 {
					putErr("Native relationship for child " + id + " has no verified parent artifact at " + parent)
				}
			}
		}
		if f := c.legacyFinding(o); f != nil {
			findings = append(findings, f)
		}
	}
	c.desktopFindings(o, &findings, &talk)
	if failure, blocked := c.desktopFilter(o, findings, fail); blocked {
		return failure, 1
	}
	sort.SliceStable(findings, func(i, j int) bool {
		a := findings[i]["details"].(doc)
		b := findings[j]["details"].(doc)
		return str(a["finding_type"])+str(findings[i]["thread_id"]) < str(b["finding_type"])+str(findings[j]["thread_id"])
	})
	code := 0
	if len(fail) > 0 {
		code = 1
	}
	return doc{"command": "scan", "count": len(findings), "findings": findings, "errors": fail, "conversations": talk}, code
}
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	x, e := observed(a, "file")
	if e != nil {
		return false
	}
	y, e := observed(b, "file")
	return e == nil && os.SameFile(x, y)
}
func doctor(c *catalog, o options) (doc, int) {
	_, rc := scan(c, o)
	_, e := localDir(c.root)
	resolved := e == nil
	scanProblem := ""
	if rc != 0 {
		scanProblem = "Native store inventory is incomplete."
	}
	if e := protection(c, o); e != nil {
		scanProblem = e.Error()
	}
	return doctorResult(c.root, o["platform"], scanProblem, resolved, "process_attribution", desktopClosure())
}

func doctorResult(root string, platforms []string, scanProblem string, resolved bool, mode string, processErr error) (doc, int) {
	blocks := []doc{}
	if scanProblem != "" {
		blocks = append(blocks, doc{"blocker_code": "scan_incomplete", "scope": "target_store", "severity": "error", "retryable": true, "remediation": "Resolve scan errors before creating an apply plan.", "message": scanProblem})
	}
	if !resolved {
		blocks = append(blocks, doc{"blocker_code": "target_store_not_found", "scope": "target_store", "severity": "error", "retryable": false, "remediation": "Pass the exact --codex-home for the target store."})
	}
	var problem any
	if processErr != nil {
		problem = processErr.Error()
		blocks = append(blocks, doc{"blocker_code": "client_check_failed", "message": problem, "remediation": "Verify closure of the clients associated with this store and retry.", "retryable": true, "scope": "target_store", "severity": "error"})
	}
	checks := []doc{{"check_code": "scan_complete", "ok": scanProblem == ""}, {"check_code": "target_store_resolved", "ok": resolved}, {"check_code": "target_clients_closed", "ok": problem == nil, "check_mode": mode, "running_clients": []string{}, "error": problem}}
	var nonce [6]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return doc{"command": "agent", "status": "unknown", "error": "operation identity unavailable"}, 1
	}
	id := "doctor-" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(nonce[:])
	status, exit := "ready", 0
	if len(blocks) != 0 {
		status, exit = "unknown", 1
	}
	return doc{"schema_version": "larj.agent-doctor.v1", "document_type": "agent_doctor_result", "command": "agent", "subcommand": "doctor", "mode": "agent", "phase": "completed", "operation_id": id, "status": status, "target": doc{"codex_home": root, "platforms": platforms}, "checks": checks, "blockers": blocks}, exit
}

// Run is the native implementation for explicitly scoped read commands and
// Herdr's pre-plan history proof. Frontend-wide scans need their own adapters.
func Run(words []string, o options) (any, int) {
	if len(words) == 0 {
		return doc{"goal_status": "blocked", "error": "missing_command"}, 1
	}
	if len(words) == 2 && words[0] == "agent" && (words[1] == "doctor" || words[1] == "plan") {
		platforms := o["platform"]
		if len(platforms) == 0 {
			o = maps.Clone(o)
			o["platform"] = []string{"native"}
		}
		if words[1] == "doctor" && len(platforms) == 1 && (platforms[0] == "pi" || platforms[0] == "claude") {
			owner, err := records.SessionHealth(platforms[0], o)
			problem := ""
			if err != nil {
				problem = err.Error()
			}
			return doctorResult(owner, platforms, problem, owner != "", "explicit_apply_acknowledgement", nil)
		}
	}
	isPlan := val(o, "delete_action") == "plan" || (len(words) == 2 && words[1] == "plan")
	if words[0] == "delete" && isPlan && val(o, "client") == "herdr" && val(o, "herdr_bindings") != "" {
		return herdrAdmission(val(o, "herdr_bindings"))
	}
	if !scope(o) {
		return doc{"command": words[0], "goal_status": "blocked", "error": "explicit_native_scope_required"}, 1
	}
	root := val(o, "codex_home")
	if root == "" {
		root = os.Getenv("CODEX_HOME")
	}
	if root == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return doc{"command": words[0], "goal_status": "blocked", "error": "native_home_unavailable"}, 1
		}
		root = filepath.Join(home, ".codex")
	}
	if hostfs.Local(root) == "" {
		return doc{"command": words[0], "goal_status": "blocked", "error": "native_home_unverified"}, 1
	}
	c := snapshotRows(filepath.Clean(root), words[0] == "delete" || words[0] == "clean" || words[0] == "purge")
	c.lineage()
	if words[0] == "records" || words[0] == "scan" {
		c.loadDesktop()
	} else {
		// Existing desktop frontend references change both classifications and
		// database ownership. Report a missing projection when these are present.
		for _, n := range desktopSources() {
			p := filepath.Join(root, n)
			if _, e := observed(p, "file"); !errors.Is(e, os.ErrNotExist) {
				c.fail("codex-desktop", p, "FrontendEvidenceUnavailable", "Desktop host references require their own adapter")
			}
		}
	}
	switch words[0] {
	case "delete":
		if len(words) != 1 || val(o, "delete_action") != "" || val(o, "client") != "" {
			break
		}
		if e := nativeOptions(o, "thread_id action_id codex_bin plan_fingerprint clients_closed yes timeout"); e != nil {
			return blocked("delete", "unsupported_native_scope", e.Error())
		}
		return manual(c, o)
	case "clean", "purge":
		return cleanup(words[0], c, o)
	case "scan":
		return scan(c, o)
	case "agent":
		if len(words) == 2 && words[1] == "doctor" {
			return doctor(c, o)
		}
		if len(words) == 2 && words[1] == "plan" {
			if v, rc, ok := aggregatePlan(c, o); ok {
				return v, rc
			}
			if v, rc, ok := newAgentIndex(c, o); ok {
				return v, rc
			}
			return emptyNativePlan(c, o)
		}
	case "records":
		if val(o, "client") != "" {
			return client(c, o)
		}
		rows, e := selectedRows(c, o)
		if e != nil {
			return doc{"command": "records", "error": doc{"type": "ActionSelectionError", "message": e.Error()}}, 1
		}
		rc := 0
		if len(c.failures) > 0 {
			rc = 1
		}
		return doc{"schema_version": 1, "command": "records", "records": rows, "count": len(rows), "total_count": len(rows), "errors": c.failures, "unmapped_frontend_sessions": []doc{}}, rc
	}
	return doc{"command": words[0], "goal_status": "blocked", "error": "native_operation_unavailable"}, 1
}
