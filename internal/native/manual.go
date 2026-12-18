package native

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

type manualPlan struct {
	requests           []string
	purpose            string
	receipt            doc
	approvals, actions []doc
	ids                []string
	fingerprint        string
	issues             []string
	image              runtimeImage
	proof              *writeProof
}
type selectionError struct{ kind, message string }

func (e selectionError) Error() string { return e.message }
func v1(v any) string                  { return "v1:" + hash(v) }
func shallow(d doc) doc {
	out := doc{}
	for k, v := range d {
		out[k] = v
	}
	return out
}
func protection(c *catalog, o options) error {
	return protectionFor(c, o, frontendApproval{}, nil)
}

// Only the joint coordinator can supply an exception. It is bound to the
// reviewed frontend inventory and never derived from an untrusted CLI flag.
type frontendApproval struct {
	client, profile, digest string
	listing                 directoryListing
}

func (front frontendApproval) cindyJoint() bool {
	return front.client == "cindy" && front.digest != "" && front.profile != ""
}

// The Orca adapter binds the exact account marker and holds it through
// native verification and commit. Ordinary native calls have no such proof.
func (front frontendApproval) ownsOrcaMarker(root string) bool {
	return front.client == "orca" && front.digest != "" && filepath.Base(root) == "home" &&
		filepath.Dir(filepath.Dir(root)) == filepath.Join(front.profile, "codex-accounts")
}

func protectionFor(c *catalog, o options, front frontendApproval, frozen []string) error {
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	if front.client == "native" && front.digest != "" && (front.profile == c.root || front.profile == filepath.Join(c.root, "sqlite")) {
		// The Desktop writer qualifies and binds the complete path set in
		// makeWriteProof, then holds it through the frontend transaction.
		if _, e := observed(filepath.Join(c.root, ".orca-managed-home"), ""); !errors.Is(e, os.ErrNotExist) {
			return errors.New("an Orca-managed home requires its own binding")
		}
		return nil
	}
	// For a joint Cindy operation the complete independent source proof
	// is built in makeWriteProof and rechecked in validateSource.
	if !front.cindyJoint() {
		paths, e := records.FreezeOtherFrontendRoots(frontOptions(o), home, front.client, front.profile)
		if e != nil {
			return e
		}
		if frozen != nil && !slices.Equal(paths, frozen) {
			return changed
		}
	}
	for _, p := range append(desktopSources(), ".orca-managed-home") {
		if p == ".orca-managed-home" && front.ownsOrcaMarker(c.root) {
			continue
		}
		if _, e := observed(filepath.Join(c.root, p), ""); !errors.Is(e, os.ErrNotExist) {
			return errors.New("native frontend ownership must be qualified before execution")
		}
	}
	dbDir := filepath.Join(c.root, "sqlite")
	if _, e := observed(dbDir, "dir"); e == nil {
		children, e := names(dbDir, 4096)
		if e != nil {
			return e
		}
		for _, p := range children {
			if strings.EqualFold(filepath.Ext(p), ".db") {
				return errors.New("Codex Desktop database needs its reference adapter")
			}
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return nil
}
func resolveSelections(c *catalog, o options) ([]string, error) {
	selectors := o["action_id"]
	if len(selectors) > 0 && len(o["thread_id"]) > 0 {
		return nil, selectionError{"conflicting_selectors", "Choose either --action-id or --thread-id."}
	}
	if len(selectors) == 0 {
		selectors = o["thread_id"]
	}
	if len(selectors) == 0 {
		return nil, selectionError{"selection_required", "Select individual targets with --thread-id, --action-id or interactive numbers."}
	}
	all := c.ids()
	selected := map[string]bool{}
	for _, s := range selectors {
		s = strings.TrimSpace(s)
		if s == "" || s == "all" {
			return nil, selectionError{"invalid", "Manual deletion requires an individual selector."}
		}
		var exact, match []string
		for _, id := range all {
			aid := str(c.row(id)["action_id"])
			if id == s || aid == s {
				exact = append(exact, id)
			} else if strings.HasPrefix(id, s) {
				match = append(match, id)
			}
		}
		if len(exact) > 0 {
			match = exact
		}
		if len(match) == 0 {
			return nil, selectionError{"not_found", "Conversation not found: " + s}
		}
		if len(match) > 1 {
			return nil, selectionError{"ambiguous", "Thread selector matches multiple native records."}
		}
		if selected[match[0]] {
			return nil, selectionError{"duplicate", "The same target was selected more than once."}
		}
		selected[match[0]] = true
	}
	for k := range selected {
		for _, d := range c.descendants(k) {
			if selected[d] {
				return nil, selectionError{"overlap", "Selected roots overlap through their native descendants."}
			}
		}
	}
	return keys(selected), nil
}
func rolloutState(r doc) (string, error) {
	path := str(r["path"])
	id, _, e := identity(path)
	if e != nil {
		return "", e
	}
	metadata := shallow(r)
	metadata["metadata_thread_id"] = r["thread_id"]
	delete(metadata, "thread_id")
	metadata["st_dev"] = id.Device
	metadata["st_ino"] = json.Number(id.Inode)
	metadata["st_mtime_ns"] = id.Modified
	metadata["st_size"] = id.Size
	return v1(metadata), nil
}
func approvalSummary(summary doc) doc {
	d := shallow(summary)
	for _, k := range []string{"display_name", "display_name_source", "metadata_fingerprint", "project_label"} {
		delete(d, k)
	}
	d["schema_version"] = 1
	return d
}
func manualAction(c *catalog, id, binary string, summary func(string) doc) (doc, doc, error) {
	base := c.row(id)
	desc := c.descendants(id)
	affected := append([]string{id}, desc...)
	sort.Strings(affected)
	indexed, paths, rollfp, summaryfp := []string{}, []string{}, []string{}, []string{}
	records := []doc{}
	integrity := []string{}
	for _, sid := range affected {
		r := c.rows[sid]
		rs := c.rollouts[sid]
		if r == nil && len(rs) == 0 {
			return nil, nil, errors.New("No SQLite thread row or verifiable rollout remains")
		}
		if r != nil {
			indexed = append(indexed, sid)
		}
		if len(rs) > 1 {
			if sid != id {
				return nil, nil, errors.New("descendant has duplicate rollouts")
			}
			integrity = append(integrity, "duplicate_rollout")
		}
		rolls := []doc{}
		for _, roll := range rs {
			f, e := rolloutState(roll)
			if e != nil {
				return nil, nil, e
			}
			p := str(roll["path"])
			paths = append(paths, p)
			rollfp = append(rollfp, f)
			rolls = append(rolls, doc{"path": p, "state_fingerprint": f})
		}
		if r != nil && len(rs) > 0 && str(r["rollout_path"]) != "" {
			p := indexedLocator(str(r["rollout_path"]))
			if !filepath.IsAbs(p) {
				if !filepath.IsLocal(p) {
					return nil, nil, unproven
				}
				p = filepath.Join(c.root, p)
			}
			rel, e := filepath.Rel(c.root, p)
			if e != nil || !filepath.IsLocal(rel) {
				return nil, nil, unproven
			}
			match := false
			for _, rs := range rs {
				if samePath(p, str(rs["path"])) {
					match = true
				}
			}
			if !match {
				if _, e := observed(p, "file"); !errors.Is(e, os.ErrNotExist) || sid != id {
					return nil, nil, errors.New("indexed rollout ownership unverified")
				}
				integrity = append(integrity, "index_rollout_path_mismatch")
			}
		}
		s := summary(sid)
		summaryfp = append(summaryfp, sid+"="+str(s["metadata_fingerprint"]))
		var raw any
		if r != nil {
			raw = r
		}
		records = append(records, doc{"thread_id": sid, "indexed": r != nil, "legacy_indexed": c.legacy[sid] != nil, "rollouts": rolls, "summary": approvalSummary(s), "thread_index": raw})
	}
	sort.Strings(paths)
	sort.Strings(rollfp)
	sort.Strings(summaryfp)
	sort.Strings(integrity)
	scale := doc{"descendant_thread_ids": desc, "indexed_thread_ids": indexed, "rollout_paths": paths, "rollout_state_fingerprints": rollfp, "conversation_metadata_fingerprints": summaryfp}
	aid := str(base["action_id"])
	hints := []string{}
	var bin any
	if binary != "" {
		bin = binary
		hints = append(hints, binary)
	}
	snapshot := v1(doc{"schema_version": 1, "action_id": aid, "codex_home": c.root, "thread_id": id, "affected_thread_ids": affected, "affected_records": records, "expected_scope": scale, "frontend_sessions": []doc{}, "frontend_reference_evidence": []doc{}, "codex_bin_hints": hints, "integrity_approvals": integrity})
	front := v1(doc{"schema_version": 1, "codex_home": c.root, "thread_ids": affected, "frontend_sessions": []doc{}})
	action := doc{"schema_version": 1, "action_id": aid, "codex_home": c.root, "thread_id": id, "affected_thread_ids": affected, "frontend_snapshot_fingerprint": front, "frontend_closure_eligible": false, "frontend_reference_evidence": []doc{}, "expected_scope": scale, "codex_bin_hint": bin, "risk": "high", "integrity_approvals": integrity, "snapshot_fingerprint": snapshot}
	view := shallow(action)
	view["available"] = true
	view["unavailable_reasons"] = []string{}
	view["frontend_sessions"] = []doc{}
	return action, view, nil
}
func approveManual(c *catalog, o options) (manualPlan, error) {
	return approveBoundManual(c, o, frontendApproval{})
}

func approveBoundManual(c *catalog, o options, front frontendApproval) (manualPlan, error) {
	p := manualPlan{actions: []doc{}, approvals: []doc{}, issues: []string{}}
	if e := protectionFor(c, o, front, nil); e != nil {
		return p, e
	}
	if len(c.failures) > 0 {
		return p, errors.New("native inventory is incomplete")
	}
	var e error
	p.ids, e = resolveSelections(c, o)
	if e != nil {
		return p, e
	}
	for _, id := range p.ids {
		a, v, e := manualAction(c, id, val(o, "codex_bin"), c.summary)
		if e != nil {
			return p, e
		}
		p.approvals = append(p.approvals, a)
		p.actions = append(p.actions, v)
	}
	sort.Slice(p.approvals, func(i, j int) bool { return str(p.approvals[i]["action_id"]) < str(p.approvals[j]["action_id"]) })
	sort.Slice(p.actions, func(i, j int) bool { return str(p.actions[i]["action_id"]) < str(p.actions[j]["action_id"]) })
	signed := doc{"schema_version": 1, "actions": p.approvals}
	if binary := val(o, "codex_bin"); binary != "" {
		// Bind the exact externally dispatched program and store inode. Ratel
		// must be able to distinguish replacements at the same lexical path.
		image, e := observeRuntime(binary)
		if e != nil {
			return p, e
		}
		proof, e := makeWriteProof(c, o, p, front)
		if e != nil {
			return p, e
		}
		signed["runtime_identity"] = image.wire()
		signed["native_scope"] = proof.wire()
		p.image = image
		p.proof = &proof
	}
	p.fingerprint = v1(signed)
	p.receipt = doc{"selected": true, "plan_fingerprint": p.fingerprint, "actions": p.actions, "errors": []string{}}
	return p, nil
}
func ownerID(root string) (doc, error) {
	id, e := hostfs.DirectoryIdentity(root)
	if e != nil {
		return nil, e
	}
	return doc{"device": id.Device, "file_id": id.File}, nil
}
func manual(c *catalog, o options) (any, int) {
	p, e := approveManual(c, o)
	errDoc := func(kind, msg string) (any, int) {
		r := doc{"command": "delete", "error": doc{"type": "ActionSelectionError", "kind": kind, "message": msg}, "catalog_failures": c.failures, "modified": false, "mutation_started": false}
		if p.receipt != nil {
			r["plan"] = p.receipt
		}
		return r, 1
	}
	if e != nil {
		if s, ok := e.(selectionError); ok {
			actions := []doc{}
			issues := []string{}
			ids := c.ids()
			public := c.publicRows(ids)
			for _, id := range ids {
				_, action, err := manualAction(c, id, val(o, "codex_bin"), public.summary)
				if err != nil {
					issues = append(issues, err.Error())
					action = doc{"action_id": c.row(id)["action_id"], "thread_id": id, "available": false, "unavailable_reasons": []string{err.Error()}}
				}
				actions = append(actions, action)
			}
			return doc{"command": "delete", "error": doc{"type": "ActionSelectionError", "kind": s.kind, "message": s.message},
				"plan":             doc{"selected": false, "plan_fingerprint": nil, "actions": actions, "errors": issues},
				"plan_fingerprint": "", "catalog_failures": c.failures, "third_party_references_deleted": false}, 1
		}
		return errDoc("native_scope_unverified", e.Error())
	}
	view := doc{"command": "delete", "confirmation_required": true, "plan": p.receipt, "plan_fingerprint": p.fingerprint, "selected_actions": p.actions, "catalog_failures": c.failures, "third_party_references_deleted": false}
	if val(o, "codex_bin") != "" {
		view["operation_id"] = manualOperationID(p.fingerprint)
		if e := nativeWriteEligible(c, p); e != nil {
			view["execution_blockers"] = []string{e.Error()}
		}
	}
	if val(o, "yes") != "true" {
		return view, 2
	}
	if val(o, "clients_closed") != "true" {
		return errDoc("clients_not_closed", "Permanent deletion with --yes also requires --clients-closed.")
	}
	if val(o, "plan_fingerprint") == "" {
		return errDoc("fingerprint_required", "Noninteractive execution requires --plan-fingerprint from a previous preview.")
	}
	if val(o, "plan_fingerprint") != p.fingerprint {
		return errDoc("fingerprint_mismatch", "The fingerprint no longer matches the selected targets, cascade or references. Review a fresh preview.")
	}
	return dispatchManual(c, o, p, view)
}
