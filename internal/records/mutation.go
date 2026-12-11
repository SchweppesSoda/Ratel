package records

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type nativeNode struct {
	path, action, digest string
	stat                 doc
	directory            bool
}
type nativeScope struct {
	engine, root, owner, appdata string
	identity, ownerIdentity      doc
	guards                       []string
}

func directoryIdentity(p string) (doc, error) {
	info, exists, e := observe(p, "dir")
	if e != nil || !exists {
		return nil, errors.New("native store directory does not exist or is unavailable")
	}
	id, ok := hostfs.Identity(p, info)
	if !ok {
		return nil, errors.New("native store directory has no physical identity")
	}
	return doc{"device": id.Device, "file_id": json.Number(id.File)}, nil
}
func checksumText(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func storageKey(p string) string   { return "storage-" + checksumText(p)[:16] }
func scopeFor(plan nativePlan, o options) (nativeScope, error) {
	var s nativeScope
	if len(plan.actions) == 0 {
		return s, errors.New("an approved selection is required")
	}
	r := plan.actions[0].record
	s.engine = plan.engine
	s.root = canonical(stringAt(r, "_root"))
	s.owner = s.root
	home, e := os.UserHomeDir()
	if e != nil {
		return s, e
	}
	if s.engine == "pi" {
		agent, root, e := piRoots(o, home)
		if e != nil || canonical(root) != s.root {
			return s, errors.New("Pi storage changed after initial inventory")
		}
		s.owner = canonical(agent)
	}
	s.appdata = first(arg(o, "appdata"), os.Getenv("APPDATA"), filepath.Join(home, "AppData", "Roaming"))
	if hostfs.Local(s.appdata) == "" {
		return s, errors.New("protection-source location is not local")
	}
	s.guards, e = protectionPaths(o, home)
	if e != nil {
		return s, e
	}
	if e = checkProtectionPaths(s.guards); e != nil {
		return s, e
	}
	s.identity, e = directoryIdentity(s.root)
	if e != nil {
		return s, e
	}
	s.ownerIdentity, e = directoryIdentity(s.owner)
	return s, e
}
func (s nativeScope) check() error {
	for _, item := range []struct {
		p     string
		proof doc
	}{{s.root, s.identity}, {s.owner, s.ownerIdentity}} {
		id, e := directoryIdentity(item.p)
		if e != nil || hashJSON(id) != hashJSON(item.proof) {
			return errors.New("session owner or data directory identity changed")
		}
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	if e = checkProtectionPaths(s.guards); e != nil {
		return e
	}
	if e = providerGuard(options{"appdata": {s.appdata}}, home); e != nil {
		return e
	}
	return providerGuard(options{}, home)
}
func (s nativeScope) options() options {
	o := options{"appdata": {s.appdata}}
	if s.engine == "pi" {
		o["pi_agent_dir"] = []string{s.owner}
		o["pi_session_dir"] = []string{s.root}
	} else {
		o["claude_config_dir"] = []string{s.root}
	}
	return o
}
func (s nativeScope) evidence() doc {
	return doc{"schema_version": "ratel.session-owner.v1", "engine": s.engine, "owner_root": s.owner, "store_root": s.root,
		"owner_identity": s.ownerIdentity, "store_identity": s.identity, "appdata": s.appdata, "protection_roots": s.guards}
}
func decodeScope(p doc) (nativeScope, error) {
	v, _ := p["session_owner"].(doc)
	s := nativeScope{engine: stringAt(v, "engine"), root: stringAt(v, "store_root"), owner: stringAt(v, "owner_root"), appdata: stringAt(v, "appdata")}
	s.guards = stringValues(v["protection_roots"])
	s.identity, _ = v["store_identity"].(doc)
	s.ownerIdentity, _ = v["owner_identity"].(doc)
	if v["schema_version"] != "ratel.session-owner.v1" || s.engine != "pi" && s.engine != "claude" || hostfs.Local(s.root) == "" || hostfs.Local(s.owner) == "" ||
		hostfs.Local(s.appdata) == "" || s.engine == "claude" && s.root != s.owner {
		return s, errors.New("frozen physical session owner evidence is unavailable")
	}
	target, _ := p["target"].(doc)
	if target["codex_home"] != s.owner || target["storage_id"] != storageKey(s.owner) {
		return s, errors.New("frozen action root and session owner differ")
	}
	if len(s.identity) == 0 || len(s.ownerIdentity) == 0 || len(s.guards) == 0 {
		return s, errors.New("missing frozen directory identities or protection roots")
	}
	return s, nil
}
func plainNodes(s nativeScope, a nativeAction) ([]nativeNode, error) {
	id, aid := stringAt(a.approval, "session_id"), stringAt(a.approval, "action_id")
	makeNode := func(relative string, directory bool, stat doc, digest string) (nativeNode, error) {
		n := nativeNode{}
		parts := strings.Split(relative, "/")
		if !fs.ValidPath(relative) || relative == "." || strings.Contains(relative, "\\") {
			return n, errors.New("invalid relative session path")
		}
		path := filepath.Join(s.root, filepath.FromSlash(relative))
		if hostfs.Local(path) == "" {
			return n, errors.New("nonlocal session path")
		}
		valid := false
		if s.engine == "pi" {
			valid = !directory && len(parts) <= 2 && strings.EqualFold(filepath.Ext(path), ".jsonl")
		} else if uuidPattern.MatchString(id) {
			if len(parts) >= 3 && parts[0] == "projects" {
				valid = len(parts) == 3 && !directory && strings.EqualFold(parts[2], id+".jsonl") || parts[2] == id && (len(parts) > 3 || directory)
			} else if len(parts) >= 2 {
				for _, domain := range auxDomains {
					if domain == parts[0] {
						matched, onlyFile := auxName(domain, parts[1], id)
						valid = matched && (!onlyFile || len(parts) == 2 && !directory)
						break
					}
				}
			}
		}
		if !valid || len(stat) == 0 || !directory && len(digest) != 64 {
			return n, errors.New("file is outside the native session approval grammar")
		}
		return nativeNode{path, aid, digest, stat, directory}, nil
	}
	if s.engine == "pi" {
		stat, _ := a.approval["stat"].(doc)
		n, e := makeNode(stringAt(a.approval, "relative_path"), false, stat, stringAt(a.approval, "sha256"))
		if e == nil && norm(n.path) != stringAt(a.approval, "path") {
			e = errors.New("Pi lexical path differs from the frozen relative path")
		}
		return []nativeNode{n}, e
	}
	items := objectValues(a.approval["manifest"])
	if len(items) == 0 {
		return nil, errors.New("missing approved Claude manifest")
	}
	out := []nativeNode{}
	for _, item := range items {
		kind := stringAt(item, "node_type")
		if kind != "file" && kind != "directory" {
			return nil, errors.New("invalid manifest node")
		}
		stat, _ := item["stat"].(doc)
		n, e := makeNode(stringAt(item, "relative_path"), kind == "directory", stat, stringAt(item, "sha256"))
		if e != nil {
			return nil, e
		}
		if norm(n.path) != stringAt(item, "path") {
			return nil, errors.New("Claude manifest disagrees with the relative path")
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, errors.New("empty physical session scope")
	}
	return out, nil
}
func frozenBindings(s nativeScope, plan nativePlan) ([]doc, error) {
	bindings := []doc{}
	sid := storageKey(s.owner)
	for _, a := range plan.actions {
		id, aid := stringAt(a.approval, "session_id"), stringAt(a.approval, "action_id")
		nodes, e := plainNodes(s, a)
		if e != nil {
			return nil, e
		}
		paths := []string{}
		for _, n := range nodes {
			paths = append(paths, norm(n.path))
		}
		bindings = append(bindings, doc{"action_id": aid, "kind": "delete_" + s.engine + "_session", "storage_id": sid, "thread_id": id, "affected_thread_ids": []string{id},
			"target": doc{"storage_id": sid, "thread_id": id}, "snapshot_fingerprint": a.display["snapshot_fingerprint"],
			"impact": doc{"affected_thread_ids": []string{id}, "external_engine": s.engine, "external_storage_root": s.owner, "external_artifact_paths": paths,
				"external_action_payload": a.approval, "frontend_references_preserved": true}})
	}
	return bindings, nil
}
func directDocument(s nativeScope, p nativePlan, operationID string) (doc, error) {
	actions, e := frozenBindings(s, p)
	if e != nil {
		return nil, e
	}
	d := doc{"schema_version": "larj.agent-plan.v1", "document_type": "agent_cleanup_plan", "mode": "agent", "operation": "purge", "operation_id": operationID,
		"target":        doc{"codex_home": s.owner, "storage_id": storageKey(s.owner), "platforms": []string{s.engine}},
		"authorization": doc{"authorization_required": true, "blockers": []any{}, "mutation_kind": "delete_" + s.engine + "_session", "root_actions": actions},
		"session_owner": s.evidence(), "native_plan_fingerprint": p.fingerprint}
	d["plan_sha256"], e = legacy.PlanHash(d)
	return d, e
}
func orderNodes(nodes []nativeNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].directory != nodes[j].directory {
			return !nodes[i].directory
		}
		a, b := nodes[i].path, nodes[j].path
		if nodes[i].directory && len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
}
func verifyAbsence(s nativeScope, checked []nativeAction) ([]string, error) {
	if e := s.check(); e != nil {
		return nil, e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	var live, fail []doc
	if s.engine == "pi" {
		live, fail = piCatalog(s.options(), home)
	} else {
		live, fail = claudeCatalog(s.options(), home)
	}
	if len(fail) > 0 {
		return nil, errors.New("provider inventory is incomplete after dispatch")
	}
	verified := []string{}
	for _, a := range checked {
		id := stringAt(a.approval, "session_id")
		contains := false
		for _, r := range live {
			if r["session_id"] == id {
				contains = true
			}
		}
		nodes, e := plainNodes(s, a)
		if e != nil {
			return nil, e
		}
		for _, n := range nodes {
			if _, ok, e := observe(n.path, ""); e != nil {
				return nil, e
			} else if ok {
				contains = true
			}
		}
		if s.engine == "claude" {
			// An orphaned auxiliary file or newly created sidecar can outlive
			// its transcript and therefore escape a transcript-only catalog.
			for _, domain := range append([]string{"projects"}, auxDomains...) {
				dir := filepath.Join(s.root, domain)
				if _, ok, e := observe(dir, "dir"); e != nil {
					return nil, e
				} else if !ok {
					continue
				}
				names, e := children(dir)
				if e != nil {
					return nil, e
				}
				for _, n := range names {
					if domain == "projects" {
						if _, ok, e := observe(filepath.Join(n, id), ""); e != nil {
							return nil, e
						} else if ok {
							contains = true
						}
					} else if yes, _ := auxName(domain, filepath.Base(n), id); yes {
						contains = true
					}
				}
			}
		}
		if !contains {
			verified = append(verified, stringAt(a.approval, "action_id"))
		}
	}
	if e = s.check(); e != nil {
		return nil, e
	}
	return verified, nil
}
func executeNative(s nativeScope, approved nativePlan, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	r := legacy.BatchResult{}
	if !nativeDisposal {
		return r, errors.New("handle-based session deletion is unavailable on this platform")
	}
	if e := s.check(); e != nil {
		return r, e
	}
	o := s.options()
	for _, a := range approved.actions {
		o["action_id"] = append(o["action_id"], stringAt(a.approval, "action_id"))
	}
	fresh, e := previewFor(s.engine, o)
	if e != nil {
		return r, e
	}
	if approved.fingerprint != fresh.fingerprint {
		return r, errors.New("approved native selection drifted during preflight")
	}
	pinned := map[string][]*pinnedNode{}
	seen := map[string]bool{}
	defer func() {
		for _, nodes := range pinned {
			for _, n := range nodes {
				n.close()
			}
		}
	}()
	for _, a := range fresh.actions {
		aid := stringAt(a.approval, "action_id")
		nodes, e := plainNodes(s, a)
		if e != nil {
			return r, e
		}
		orderNodes(nodes)
		for _, spec := range nodes {
			if seen[norm(spec.path)] {
				return r, errors.New("approved native actions overlap")
			}
			seen[norm(spec.path)] = true
			n, e := pinNode(spec)
			if e != nil {
				return r, fmt.Errorf("could not pin approved session node: %w", e)
			}
			pinned[aid] = append(pinned[aid], n)
		}
	}
	for _, a := range fresh.actions {
		aid := stringAt(a.approval, "action_id")
		if e = s.check(); e != nil {
			return r, e
		}
		if e = mark(aid, "mutation_started", false); e != nil {
			return r, e
		}
		for _, n := range pinned[aid] {
			if e = n.remove(); e != nil {
				return r, e
			}
			r.Modified = true
			if e = mark(aid, "mutation_observed", true); e != nil {
				return r, e
			}
		}
	}
	verified, e := verifyAbsence(s, approved.actions)
	if e != nil {
		return r, e
	}
	r.ScanComplete = true
	r.Verified = verified
	r.Goal = "completed_with_residuals"
	for _, v := range verified {
		if e = mark(v, "verified", false); e != nil {
			return r, e
		}
	}
	if len(verified) == len(approved.actions) {
		r.Goal = "complete"
	}
	return r, nil
}
func applyDirect(p nativePlan, o options) (any, int) {
	s, e := scopeFor(p, o)
	if e != nil {
		return directErr(p, e)
	}
	id := "session-" + strings.TrimPrefix(p.fingerprint, "sha256:")[:32]
	plan, e := directDocument(s, p, id)
	if e != nil {
		return directErr(p, e)
	}
	result, e := legacy.ExecuteBatch(s.owner, plan, func(mark legacy.Checkpoint) (legacy.BatchResult, error) { return executeNative(s, p, mark) })
	if e != nil {
		return directErr(p, e)
	}
	goal := stringAt(result, "goal_status")
	p.view["operation_id"] = id
	p.view["plan_sha256"] = plan["plan_sha256"]
	path, _ := legacy.BatchPlanLocation(s.owner, id)
	p.view["journal_plan"] = path
	p.view["modified"] = result["modified"]
	p.view["mutation_started"] = result["mutation_started"]
	p.view["goal_status"] = goal
	p.view["goal_satisfied"] = goal == "complete"
	p.view["blockers"] = result["blockers"]
	if goal != "complete" {
		return p.view, 1
	}
	rows := []doc{}
	for _, a := range p.actions {
		row := doc{"action_id": a.approval["action_id"], "session_id": a.approval["session_id"], "status": "deleted", "error": nil}
		if p.engine == "pi" {
			row["path"] = a.record["_file"]
			row["preserved_child_references"] = a.display["preserved_child_references"]
		} else {
			row["config_dir"] = s.root
			nodes, _ := plainNodes(s, a)
			orderNodes(nodes)
			paths := []string{}
			for _, n := range nodes {
				paths = append(paths, n.path)
			}
			row["deleted_paths"] = paths
			row["not_deleted_paths"] = []string{}
			row["preserved_shared_records"] = claudeShared
		}
		rows = append(rows, row)
	}
	p.view["results"] = rows
	return p.view, 0
}
func directErr(p nativePlan, e error) (any, int) {
	p.view["error"] = doc{"type": "ActionSelectionError", "kind": "native_scope_unverified", "message": e.Error()}
	return p.view, 1
}
