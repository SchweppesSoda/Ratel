package orcarecords

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/pytext"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"github.com/SchweppesSoda/Ratel/internal/refreport"
)

func display(v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	s := pytext.Casefold(v)
	for _, marker := range []string{"transcript start", "the following is the codex agent history", ">>> approval request", "reviewed codex session id:"} {
		if strings.Contains(s, marker) {
			return "Automatic review record"
		}
	}
	runes := []rune(strings.Join(strings.Fields(v), " "))
	if len(runes) > 240 {
		return string(runes[:239]) + "…"
	}
	return string(runes)
}
func boundKey(t refreport.Row) string {
	refs, _ := t.Value["references"].([]doc)
	if len(refs) != 1 {
		return ""
	}
	key, _ := refs[0]["native_record"].(doc)
	return text(key["value"])
}

// Each native row must have independently verified native artifacts. Only a
// matching physical StoreKey within this profile can contribute references.
func joined(root string, s, raw doc, bindings []refreport.Row) (refreport.Row, bool) {
	id := text(raw["thread_id"])
	summary, _ := raw["summary"].(doc)
	rolls, _ := raw["rollouts"].([]doc)
	if id == "" || raw["artifact_present"] != true || raw["indexed"] != true || raw["deletable"] != true || summary == nil || len(rolls) == 0 {
		return refreport.Row{}, false
	}
	nativeKey := text(s["value"]) + ":record:" + id
	r := refreport.Unverified("orca", reason, "codex", root, id, "", nativeKey, doc{}, true)
	r.Frontend = ""
	r.Binding = nativeKey
	d := r.Value
	d["record_key"] = doc{"store": s, "record_id": id, "kind": "record", "value": nativeKey}
	d["frontend_reference_ids"] = []string{}
	d["frontend_binding_keys"] = []string{}
	d["references"] = []doc{}
	d["classification"] = "orphan_native"
	d["blocker_codes"] = []string{"client_capability_limit"}
	d["blockers"] = []doc{{"blocker_code": "record_blocked", "message": "client_capability_limit: orca/codex native_delete is unavailable (" + reason + ")"}}
	for _, b := range bindings {
		ref := b.Value["references"].([]doc)[0]
		if ref["evidence_complete"] != true {
			return refreport.Row{}, false
		}
		front := d["frontend_reference_ids"].([]string)
		if !slices.Contains(front, b.Frontend) {
			d["frontend_reference_ids"] = append(front, b.Frontend)
		}
		d["frontend_binding_keys"] = append(d["frontend_binding_keys"].([]string), b.Binding)
		d["references"] = append(d["references"].([]doc), ref)
		d["classification"] = "healthy"
	}
	if cwd := text(summary["cwd"]); cwd != "" {
		p := hostfs.Local(cwd)
		if p == "" {
			return refreport.Row{}, false
		}
		p = physical(p)
		name := text(summary["project_label"])
		if name == "" {
			name = filepath.Base(p)
		}
		d["project_key"] = doc{"client": "orca", "kind": "path", "value": p, "display_name": display(name), "stable_id": "orca:path:" + p}
	}
	if title := display(text(summary["display_name"])); title != "" {
		d["display_name"] = title
		if label := text(summary["display_name_source"]); label != "" {
			d["display_name_source"] = label
		}
	}
	d["is_subagent"] = summary["is_subagent"]
	if summary["is_subagent"] == true {
		d["record_kind"] = "subagent"
	}
	d["parent_thread_ids"] = summary["parent_thread_ids"]
	d["descendant_thread_ids"] = raw["descendant_thread_ids"]
	d["lineage_status"] = raw["lineage_status"]
	for _, file := range rolls {
		p := text(file["path"])
		if hostfs.Local(p) == "" || !inDir(p, text(s["path"])) {
			return refreport.Row{}, false
		}
		r.Paths = append(r.Paths, p)
	}
	return r, true
}
func (i *inventory) addCatalogs(root string, stores map[string]doc, start int) {
	var added []refreport.Row
	seen := map[string]bool{}
	byKey := map[string][]refreport.Row{}
	for _, r := range i.rows[start:] {
		if k := boundKey(r); k != "" {
			byKey[k] = append(byKey[k], r)
		}
	}
	paths := make([]string, 0, len(stores))
	for path := range stores {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, p := range paths {
		s := stores[p]
		home := text(s["path"])
		if !populated(home) {
			continue
		}
		rows, e := native.NativeCatalogRows(home)
		if e != nil {
			i.issue(root, home, "orca_native_catalog_projection_unavailable", s)
			continue
		}
		for _, raw := range rows {
			k := text(s["value"]) + ":record:" + text(raw["thread_id"])
			bound := byKey[k]
			r, complete := joined(root, s, raw, bound)
			if !complete {
				i.issue(root, home, "orca_native_record_projection_unavailable", s)
				continue
			}
			added = append(added, r)
			for _, b := range bound {
				seen[b.Binding] = true
			}
		}
	}
	residual := []refreport.Row{}
	for _, r := range i.rows[start:] {
		if !seen[r.Binding] {
			residual = append(residual, r)
		}
	}
	i.rows = append(i.rows[:start], added...)
	i.rows = append(i.rows, residual...)
}
func aliasViews(selected []refreport.Row) (doc, doc) {
	roots, files := []string{}, []string{}
	for _, r := range selected {
		key, _ := r.Value["record_key"].(doc)
		s, _ := key["store"].(doc)
		home := text(s["path"])
		if home == "" {
			continue
		}
		if !slices.Contains(roots, home) {
			roots = append(roots, home)
		}
		files = append(files, r.Paths...)
	}
	anchor := ""
	if len(roots) > 0 {
		anchor = roots[0]
	}
	view := records.ObserveAliases(anchor, files)
	view["roots"] = roots
	family := []string{"state_5.sqlite", "state_5.sqlite-wal", "state_5.sqlite-shm", "state_5.sqlite-journal", "session_index.jsonl"}
	roles := []string{"database", "wal", "shm", "rollback_journal", "index"}
	paths, role := []string{}, map[string]string{}
	for _, h := range roots {
		for n, k := range family {
			p := filepath.Join(h, k)
			if !exists(p) {
				continue
			}
			paths = append(paths, p)
			role[p] = roles[n]
		}
	}
	observed := records.ObserveAliases(anchor, paths)
	group := map[string][]doc{}
	entries, _ := observed["entries"].([]doc)
	for _, a := range entries {
		p := text(a["lexical_path"])
		a["role"] = role[p]
		h := filepath.Dir(p)
		group[h] = append(group[h], a)
	}
	stores := []doc{}
	for _, h := range roots {
		complete := true
		part := group[h]
		if part == nil {
			part = []doc{}
		}
		for _, item := range part {
			if item["probe_complete"] != true {
				complete = false
			}
		}
		stores = append(stores, doc{"store": doc{"backend": "codex", "kind": "directory", "path": h}, "scope": "shared_native_store", "known_file_family": family, "entries": part, "probe_complete": complete})
	}
	shared := doc{"observed_at": observed["observed_at"], "stores": stores, "errors": observed["errors"], "probe_complete": observed["probe_complete"], "coverage": "selected_codex_store_metadata_paths", "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven", "sqlite_home_and_api_storage_coverage": "not_probed"}
	return view, shared
}
