package records

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/readview"
)

func counts() map[string]int {
	return map[string]int{"healthy": 0, "orphan_native": 0, "orphan_frontend": 0, "orphan_project": 0, "broken_relation": 0,
		"stale_index": 0, "partial_remote": 0, "corrupt_unreadable": 0, "unknown_operation": 0, "unverified": 0}
}
func selectionError(engine, msg string) (any, int) {
	code, scope := "client_inventory_failed", "inventory"
	if strings.Contains(msg, "ambiguous") {
		code = "ambiguous_project"
		scope = "selection"
	}
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": engine,
		"goal_status": "blocked", "goal_satisfied": false, "groups": []any{}, "targets": []any{}, "records": []any{}, "classifications": counts(),
		"blockers": []doc{{"blocker_code": code, "scope": scope, "severity": "error", "retryable": false, "message": msg}}}, 1
}

func capability(engine string, withReason bool) doc {
	// The inventory records source eligibility separately from availability of
	// an executor. Advertise a writer only after its physical preconditions
	// and completion protocol have been implemented in this binary.
	cap := doc{"client": "native", "engine": engine, "inventory": true, "native_delete": false, "frontend_session_delete": false, "frontend_reference_delete": false,
		"frontend_project_delete": false, "remote_delete": false, "verify": false, "mode": "inventory_only",
		"reason": "native session writer and mutation verification are unavailable", "blocker_codes": []string{"native_writer_unavailable"}, "blockers": []doc{}}
	if nativeDisposal {
		cap["native_delete"], cap["verify"], cap["mode"] = true, true, "partial"
		cap["blocker_codes"] = []string{}
		if withReason {
			cap["reason"] = nil
		} else {
			delete(cap, "reason")
		}
	}
	return cap
}

type clientRow struct{ source, target, store, project doc }

type missingRecord string

func (id missingRecord) Error() string {
	return fmt.Sprintf("No record matches selector '%s'; unmapped records require an exact record/reference ID", string(id))
}

func projectFor(engine string, r doc) doc {
	path := stringAt(r, "cwd")
	if engine == "claude" {
		paths, _ := r["project_paths"].([]string)
		if len(paths) > 0 {
			path = paths[0]
		}
	}
	if strings.TrimSpace(path) == "" {
		return nil
	}
	value := canonical(path)
	return doc{"client": engine, "kind": "path", "value": value, "display_name": filepath.Base(path), "stable_id": engine + ":path:" + value}
}
func projectMatch(query string, p doc) bool {
	q := strings.TrimSpace(query)
	v, id := stringAt(p, "value"), stringAt(p, "stable_id")
	if q == id || q == v {
		return true
	}
	if strings.ContainsAny(q, "/\\") {
		return filepath.IsAbs(q) && canonical(q) == v
	}
	return strings.HasPrefix(strings.ToLower(stringAt(p, "display_name")), strings.ToLower(q)) || strings.HasPrefix(strings.ToLower(id), strings.ToLower(q))
}
func nativeTarget(engine string, r doc) clientRow {
	root, path, id := stringAt(r, "_root"), stringAt(r, "_file"), stringAt(r, "session_id")
	kind := "session_root"
	if engine == "claude" {
		kind = "config_dir"
	}
	canon := canonical(root)
	store := doc{"backend": engine, "kind": kind, "path": root, "canonical_path": canon, "value": engine + ":" + kind + ":" + canon}
	key := doc{"store": store, "kind": "session", "record_id": id, "path": path, "canonical_path": canonical(path), "value": stringAt(store, "value") + ":session:" + id}
	p := projectFor(engine, r)
	classification := "healthy"
	if r["classification"] == "inventory_incomplete" || r["reference_classification"] == "inventory_incomplete" {
		classification = "corrupt_unreadable"
	}
	blockers := []doc{}
	if source, ok := r["blockers"].([]string); ok {
		for _, b := range source {
			blockers = append(blockers, doc{"blocker_code": "record_blocked", "message": b})
		}
	}
	cap := capability(engine, false)
	actions := []string{}
	if r["deletable"] == true && cap["native_delete"] == true {
		if _, e := actionFor(engine, r); e != nil {
			blockers = append(blockers, doc{"blocker_code": "record_blocked", "message": e.Error()})
		} else {
			actions = []string{stringAt(r, "action_id"), "delete_" + engine + "_session"}
		}
	}
	target := doc{"client": engine, "engine": engine, "record_key": key, "native_thread_id": id, "record_id": id, "record_kind": "conversation",
		"is_subagent": false, "parent_thread_ids": []string{}, "descendant_thread_ids": []string{}, "lineage_status": "root", "cleanup_eligible": len(actions) > 0,
		"frontend_reference_ids": []string{}, "frontend_binding_keys": []string{}, "classification": classification, "capability": cap, "action_ids": actions, "blocker_codes": []string{},
		"blockers": blockers, "project_row_evidence": []any{}, "references": []any{}, "relations": []any{}}
	if p != nil {
		target["project_key"] = p
	}
	if parent := stringAt(r, "parent_session"); parent != "" && engine == "pi" {
		target["relations"] = []doc{{"kind": "pi_branch_source", "record": key, "related_path": parent,
			"source": "session_header.parentSession", "completeness": "known", "deletion_semantics": "independent"}}
	}
	return clientRow{r, target, store, p}
}

func clientSelection(items []clientRow, o options) ([]clientRow, error) {
	ids := o["record_id"]
	if len(ids) == 0 {
		ids = o["thread_id"]
	}
	projs := o["project"]
	all := arg(o, "all_projects") == "true"
	for _, list := range [][]string{ids, projs} {
		for _, x := range list {
			if strings.TrimSpace(x) == "" {
				return nil, fmt.Errorf("project and record selectors must not be blank")
			}
		}
	}
	if all && (len(projs) > 0 || len(ids) > 0) {
		return nil, fmt.Errorf("--all-projects cannot be combined with --project or --record-id")
	}
	if len(projs) > 0 && len(ids) > 0 {
		return nil, fmt.Errorf("--project cannot be combined with --record-id")
	}
	if len(ids) > 0 {
		want := map[int]bool{}
		for _, sel := range ids {
			sel = strings.TrimSpace(sel)
			exact, prefix := []int{}, []int{}
			for i, item := range items {
				key := item.target["record_key"].(doc)
				values := []string{stringAt(key, "record_id"), stringAt(key, "value"), stringAt(item.source, "action_id")}
				match, short := false, false
				for _, v := range values {
					if v == sel {
						match = true
					}
					if strings.HasPrefix(v, sel) {
						short = true
					}
				}
				if match {
					exact = append(exact, i)
				} else if short {
					prefix = append(prefix, i)
				}
			}
			found := exact
			if len(found) == 0 {
				found = prefix
			}
			if len(found) == 0 {
				return nil, missingRecord(sel)
			}
			if len(found) > 1 {
				return nil, fmt.Errorf("Record selector '%s' is ambiguous across %d storage-qualified targets", sel, len(found))
			}
			want[found[0]] = true
		}
		out := []clientRow{}
		for i, s := range items {
			if want[i] {
				out = append(out, s)
			}
		}
		return out, nil
	}
	want := map[string]bool{}
	for _, p := range projs {
		matches := map[string]bool{}
		exact := map[string]bool{}
		for _, item := range items {
			if item.project == nil {
				continue
			}
			id := stringAt(item.project, "stable_id")
			if projectMatch(p, item.project) {
				matches[id] = true
			}
			if p == id || p == stringAt(item.project, "value") {
				exact[id] = true
			}
		}
		if len(exact) > 0 {
			matches = exact
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("No project matches selector '%s'", p)
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("Project selector '%s' is ambiguous across %d projects", p, len(matches))
		}
		for id := range matches {
			want[id] = true
		}
	}
	if len(projs) == 0 && !all {
		return items, nil
	}
	selected := []clientRow{}
	for _, item := range items {
		if item.project != nil && (all || want[stringAt(item.project, "stable_id")]) {
			selected = append(selected, item)
		}
	}
	if len(selected) == 0 {
		if all {
			return nil, fmt.Errorf("No records with project evidence are available for --all-projects")
		}
		return nil, fmt.Errorf("Selected projects have no records in the chosen engine scope")
	}
	return selected, nil
}
func clientRecords(engine string, rows, fail []doc, o options) (any, int) {
	if arg(o, "inspect_clients") == "true" {
		return selectionError(engine, "Client ownership and runtime inspection are unavailable for this provider")
	}
	items := []clientRow{}
	enabled := len(o["engine"]) == 0
	for _, name := range o["engine"] {
		if strings.EqualFold(name, engine) {
			enabled = true
		}
	}
	if enabled {
		for _, r := range rows {
			items = append(items, nativeTarget(engine, r))
		}
	}
	chosen, e := clientSelection(items, o)
	if e != nil {
		return selectionError(engine, e.Error())
	}
	projects, groups, targets, src := []doc{}, []doc{}, []doc{}, []doc{}
	knownProjects := map[string]bool{}
	byGroup := map[string]doc{}
	totals := counts()
	for _, v := range chosen {
		projectID := "<projectless>"
		var nullableProject any
		if v.project != nil {
			projectID = stringAt(v.project, "stable_id")
			nullableProject = v.project
			if !knownProjects[projectID] {
				knownProjects[projectID] = true
				projects = append(projects, v.project)
			}
		}
		k := projectID + "\x00" + stringAt(v.store, "value")
		gp := byGroup[k]
		if gp == nil {
			gp = doc{"project": nullableProject, "engine": engine, "store": v.store, "capability": capability(engine, true),
				"classifications": counts(), "targets": []doc{}, "native_record_count": 0}
			byGroup[k] = gp
			groups = append(groups, gp)
		}
		cl := stringAt(v.target, "classification")
		gp["classifications"].(map[string]int)[cl]++
		totals[cl]++
		gp["targets"] = append(gp["targets"].([]doc), v.target)
		gp["native_record_count"] = gp["native_record_count"].(int) + 1
		targets = append(targets, v.target)
		src = append(src, v.source)
	}
	sort.Slice(projects, func(i, j int) bool { return stringAt(projects[i], "stable_id") < stringAt(projects[j], "stable_id") })
	aliases, shared := fileAliases(src)
	blockers := []doc{}
	for _, f := range fail {
		blockers = append(blockers, doc{"blocker_code": "inventory_error", "scope": "inventory", "severity": "error", "retryable": true, "message": stringAt(f, "message")})
	}
	if aliases["probe_complete"] != true {
		blockers = append(blockers, doc{"blocker_code": "inventory_error", "scope": "inventory", "severity": "error", "retryable": true, "message": "File identity changed during alias observation"})
	}
	goal := "complete"
	code := 0
	if len(blockers) > 0 {
		goal = "blocked"
		code = 1
	}
	readview.CaptureProjects(o, items, len(fail), func(item clientRow) string { return stringAt(item.project, "stable_id") })
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": engine, "engines": []string{engine},
		"projects": projects, "groups": groups, "targets": targets, "records": targets, "classifications": totals, "capabilities": doc{engine: capability(engine, true)},
		"frontend_sessions": []any{}, "unmapped_frontend_sessions": []any{}, "frontend_snapshots": []any{}, "errors": fail, "store_errors": fail, "count": len(targets), "total_count": len(targets),
		"goal_status": goal, "goal_satisfied": code == 0, "blockers": blockers, "snapshot_id": "inventory:v1:" + hashEncoding(targets, true), "file_aliases": aliases, "shared_store_file_aliases": shared}, code
}
