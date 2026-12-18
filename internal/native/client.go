package native

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/readview"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

var projectInventory func(string) []doc

func classifications() map[string]int {
	return map[string]int{"healthy": 0, "orphan_native": 0, "orphan_frontend": 0, "orphan_project": 0, "broken_relation": 0, "stale_index": 0, "partial_remote": 0, "corrupt_unreadable": 0, "unknown_operation": 0, "unverified": 0}
}
func spaced(v any) string {
	raw := canonical(v)
	var b strings.Builder
	in, esc := false, false
	for _, r := range raw {
		b.WriteRune(r)
		if esc {
			esc = false
			continue
		}
		if in && r == '\\' {
			esc = true
			continue
		}
		if r == '"' {
			in = !in
		}
		if !in && (r == ',' || r == ':') {
			b.WriteByte(' ')
		}
	}
	return b.String()
}
func aliasViews(c *catalog, paths []string) (doc, doc) {
	native := records.ObserveAliases(c.root, paths)
	family := []string{"state_5.sqlite", "state_5.sqlite-wal", "state_5.sqlite-shm", "state_5.sqlite-journal", "session_index.jsonl"}
	roles := []string{"database", "wal", "shm", "journal", "legacy_index"}
	files := []string{}
	role := map[string]string{}
	for i, name := range family {
		p := filepath.Join(c.root, name)
		if _, e := observed(p, "file"); !errors.Is(e, os.ErrNotExist) {
			files = append(files, p)
			role[p] = roles[i]
		}
	}
	all := records.ObserveAliases(c.root, files)
	entries, _ := all["entries"].([]doc)
	for _, r := range entries {
		r["role"] = role[str(r["lexical_path"])]
	}
	s := doc{"store": doc{"backend": "codex", "kind": "codex_home", "path": c.root}, "scope": "shared_native_store", "known_file_family": family, "entries": entries, "probe_complete": all["probe_complete"]}
	shared := doc{"observed_at": all["observed_at"], "stores": []doc{s}, "errors": all["errors"], "probe_complete": all["probe_complete"], "coverage": "selected_codex_store_metadata_paths", "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven", "sqlite_home_and_api_storage_coverage": "not_probed"}
	return native, shared
}
func client(c *catalog, o options) (any, int) {
	block := func(message string) (any, int) {
		return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": "native", "goal_status": "blocked", "goal_satisfied": false, "groups": []doc{}, "targets": []doc{}, "records": []doc{}, "classifications": classifications(), "blockers": []doc{{"blocker_code": "client_inventory_failed", "scope": "inventory", "severity": "error", "retryable": false, "message": message}}}, 1
	}
	if val(o, "inspect_clients") == "true" && runtime.GOOS != "windows" {
		return block("Native runtime inspection is unavailable")
	}
	opts := options{}
	rows, e := selectedRows(c, opts)
	if e != nil {
		return block(e.Error())
	}
	engines := o["engine"]
	if len(engines) > 0 && !setFrom(engines)["codex"] {
		rows = nil
	}
	selectors := o["record_id"]
	if len(selectors) == 0 {
		selectors = o["thread_id"]
	}
	projs := o["project"]
	all := val(o, "all_projects") == "true"
	if len(projs) > 0 && len(selectors) > 0 || all && (len(projs) > 0 || len(selectors) > 0) {
		return block("Project and record selections overlap")
	}
	chosenIDs := map[string]bool{}
	rootValue := "codex:codex_home:" + c.root
	for _, x := range selectors {
		x = strings.TrimSpace(x)
		var matches, exact []string
		for _, r := range rows {
			id := str(r["thread_id"])
			for _, v := range []string{id, rootValue + ":session:" + id, str(r["action_id"])} {
				if x != "" && v == x {
					exact = append(exact, id)
					break
				}
				if x != "" && strings.HasPrefix(v, x) {
					matches = append(matches, id)
					break
				}
			}
		}
		if len(exact) > 0 {
			matches = exact
		}
		if len(matches) != 1 {
			return block("Native record selector is absent or ambiguous")
		}
		chosenIDs[matches[0]] = true
	}
	projects := map[string]doc{}
	for _, r := range rows {
		cwd := str(r["summary"].(doc)["cwd"])
		if cwd != "" {
			projects[cwd] = doc{"client": "native", "kind": "path", "value": cwd, "display_name": filepath.Base(cwd), "stable_id": "native:path:" + cwd}
		}
	}
	chosenProjects := map[string]bool{}
	for _, x := range projs {
		found := []string{}
		for _, k := range keys(projects) {
			p := projects[k]
			if x == k || x == p["stable_id"] {
				found = []string{k}
				break
			}
			if x != "" && strings.HasPrefix(strings.ToLower(str(p["display_name"])), strings.ToLower(x)) {
				found = append(found, k)
			}
		}
		if len(found) != 1 {
			return block("Native project selector is absent or ambiguous")
		}
		chosenProjects[found[0]] = true
	}
	store := doc{"backend": "codex", "kind": "codex_home", "path": c.root, "canonical_path": c.root, "value": rootValue}
	cap := doc{"client": "native", "engine": "codex", "inventory": true, "native_delete": false, "frontend_session_delete": false, "frontend_reference_delete": false, "frontend_project_delete": false, "remote_delete": false, "verify": false, "mode": "inventory_only", "reason": "Native app-server deletion is unavailable.", "blocker_codes": []string{"native_writer_unavailable"}, "blockers": []doc{}}
	totals := classifications()
	targets := []doc{}
	groups := map[string]doc{}
	selectedProj := map[string]doc{}
	paths := []string{}
	frontend := []doc{}
	for _, r := range rows {
		s := r["summary"].(doc)
		id, cwd := str(r["thread_id"]), str(s["cwd"])
		if len(selectors) > 0 && !chosenIDs[id] || len(projs) > 0 && !chosenProjects[cwd] || all && cwd == "" {
			continue
		}
		project := projects[cwd]
		class := str(r["classification"])
		totals[class]++
		key := doc{"record_id": id, "store": store, "kind": "session", "value": rootValue + ":session:" + id}
		t := doc{"client": "native", "engine": "codex", "record_key": key, "native_thread_id": id, "record_id": id, "record_kind": "conversation", "is_subagent": s["is_subagent"], "parent_thread_ids": s["parent_thread_ids"], "descendant_thread_ids": r["descendant_thread_ids"], "lineage_status": r["lineage_status"], "cleanup_eligible": false, "frontend_reference_ids": []string{}, "frontend_binding_keys": []string{}, "classification": class, "capability": cap, "action_ids": []string{}, "blocker_codes": r["blocker_codes"], "blockers": []doc{}, "project_row_evidence": []doc{}, "references": []doc{}, "relations": []doc{}}
		if project != nil {
			t["project_key"] = project
			selectedProj[cwd] = project
		}
		frontend = append(frontend, c.desktopTarget(t, r)...)
		targets = append(targets, t)
		g := groups[cwd]
		if g == nil {
			var p any
			if project != nil {
				p = project
			}
			g = doc{"project": p, "engine": "codex", "store": store, "capability": cap, "classifications": classifications(), "targets": []doc{}, "native_record_count": 0}
			groups[cwd] = g
		}
		g["targets"] = append(g["targets"].([]doc), t)
		g["classifications"].(map[string]int)[class]++
		g["native_record_count"] = g["native_record_count"].(int) + 1
		for _, rs := range c.rollouts[id] {
			paths = append(paths, str(rs["path"]))
		}
	}
	projectRows, groupRows := []doc{}, []doc{}
	for _, k := range keys(selectedProj) {
		projectRows = append(projectRows, selectedProj[k])
	}
	for _, k := range keys(groups) {
		if c.desktopFailure() {
			groups[k]["errors"] = c.failures
			groups[k]["warning"] = "store_inventory_error"
		}
		groupRows = append(groupRows, groups[k])
	}
	one, shared := aliasViews(c, paths)
	blockers := []doc{}
	for _, e := range c.failures {
		blockers = append(blockers, doc{"blocker_code": "inventory_error", "scope": "inventory", "severity": "error", "retryable": true, "message": e["message"]})
	}
	if one["probe_complete"] != true || shared["probe_complete"] != true {
		blockers = append(blockers, doc{"blocker_code": "inventory_error", "scope": "inventory", "severity": "error", "retryable": true, "message": "File aliases are incomplete"})
	}
	status := "complete"
	code := 0
	if len(blockers) > 0 {
		code = 1
		status = "blocked"
	}
	readview.CaptureClient(o, len(rows), len(projects), len(c.failures))
	result := doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": "native", "engines": []string{"codex"}, "projects": projectRows, "groups": groupRows, "targets": targets, "records": targets, "classifications": totals, "capabilities": doc{"codex": cap}, "frontend_sessions": frontend, "unmapped_frontend_sessions": []doc{}, "frontend_snapshots": []doc{}, "errors": c.failures, "store_errors": c.failures, "count": len(targets), "total_count": len(targets), "goal_status": status, "goal_satisfied": code == 0, "blockers": blockers, "snapshot_id": "inventory:v1:" + sha([]byte(spaced(targets))), "file_aliases": one, "shared_store_file_aliases": shared}
	if projectInventory != nil && len(selectors) == 0 && len(o["project"]) == 0 {
		if items := projectInventory(c.root); len(items) > 0 {
			result["local_environments"] = items
		}
	}
	if code == 0 && val(o, "inspect_clients") == "true" {
		result["frontend_protection"] = inspectProtection(o, targets, c.root)
		evidence := c.selectionEvidence(targets)
		c.inspectAdmission(targets, evidence)
		result["native_evidence"] = evidence
	}
	return result, code
}
