package native

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf16"
)

const desktopTitleSource = "codex-desktop.local_thread_catalog"
const desktopArtifactOnly = "Only Codex Desktop host catalog/UI state remains; use the explicit clean remove_desktop_state action"

func (c *catalog) desktopRecord(r doc) {
	id := str(r["thread_id"])
	if index, ok := r["thread_index"].(doc); ok {
		for k, v := range c.indexTimes[id] {
			if v != nil {
				index[k] = v
			}
		}
	}
	d := c.desktopThread(id)
	if len(d.sessions) == 0 {
		return
	}
	r["frontend_sessions"], r["desktop_state_present"] = d.sessions, true
	s := r["summary"].(doc)
	for _, ref := range d.sessions {
		if title := str(ref["title"]); title != "" {
			s["display_name"], s["display_name_source"] = title, desktopTitleSource
			break
		}
	}
	if r["artifact_present"] != true {
		r["classification"] = "orphan_frontend"
		blocks, _ := r["blockers"].([]string)
		for i, b := range blocks {
			if b == "No SQLite thread row or verifiable rollout remains" {
				blocks[i] = desktopArtifactOnly
			}
		}
		r["deletable"] = false
	}
}

func (c *catalog) nativeCascadeUnknown() bool {
	for _, err := range c.failures {
		if err["source"] != "frontend:native" {
			return true
		}
	}
	return false
}
func (c *catalog) desktopFailure() bool {
	for _, err := range c.failures {
		if err["source"] == "frontend:native" {
			return true
		}
	}
	return false
}
func desktopBindingKey(values []any) string {
	raw := canonical(values)
	var b strings.Builder
	for _, r := range raw {
		if r < 0x80 {
			b.WriteRune(r)
		} else if r <= 0xffff {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			a, z := utf16.EncodeRune(r)
			fmt.Fprintf(&b, "\\u%04x\\u%04x", a, z)
		}
	}
	return b.String()
}
func (c *catalog) desktopTarget(t, r doc) []doc {
	d := c.desktopThread(str(r["thread_id"]))
	if stored, ok := r["blockers"].([]string); ok && len(stored) > 0 {
		why := []doc{}
		for _, v := range stored {
			why = append(why, doc{"blocker_code": "record_blocked", "message": v})
		}
		t["blockers"] = why
	}
	if len(d.sessions) == 0 {
		return nil
	}
	keys := []string{}
	references := []doc{}
	for _, session := range d.sessions {
		id, record, source := str(session["platform_session_id"]), str(session["thread_id"]), str(session["database"])
		binding := desktopBindingKey([]any{"codex-desktop", source, id, "codex", record, "desktop_host_catalog", nil})
		keys = append(keys, "codex-desktop:"+id)
		references = append(references, doc{"client": "codex-desktop", "source": source, "frontend_id": id, "native_id": record, "raw_backend": "codex", "engine": "codex", "binding_key": binding, "native_record": t["record_key"], "kind": "desktop_host_catalog", "lifecycle": "unknown", "source_locator": id, "evidence_complete": true, "host": "local", "path_namespace": "local"})
	}
	t["frontend_reference_ids"], t["references"] = keys, references
	s := r["summary"].(doc)
	if s["display_name"] != nil {
		t["display_name"], t["display_name_source"] = s["display_name"], s["display_name_source"]
	}
	return d.sessions
}
func (c *catalog) desktopFindings(o options, findings, talk *[]doc) {
	if c.desktop == nil || !c.hasDB {
		return
	}
	for _, id := range keys(c.desktop.threads) {
		if c.rows[id] != nil || len(c.rollouts[id]) > 0 {
			continue
		}
		if len(o["thread_id"]) > 0 {
			matched := false
			for _, want := range o["thread_id"] {
				if strings.HasPrefix(id, want) {
					matched = true
				}
			}
			if !matched {
				continue
			}
		}
		d := c.desktop.threads[id]
		titles, paths := map[string]bool{}, []string{}
		for _, title := range d.rawTitles {
			titles[title] = true
		}
		for _, row := range d.sessions {
			paths = append(paths, str(row["database"]))
		}
		rawTitles := keys(titles)
		titleList := make([]any, 0, len(rawTitles))
		for _, v := range rawTitles {
			titleList = append(titleList, display(v))
		}
		owner := c.desktop.databases[0]
		details := doc{"finding_type": "desktop_state_orphan", "desktop_database": owner, "desktop_database_paths": c.desktop.databases, "desktop_catalog_database_paths": paths, "desktop_host_id": "local", "desktop_catalog_record_count": len(d.sessions), "desktop_explicit_json_only": false, "desktop_catalog_titles": titleList, "desktop_global_state_paths": d.locations, "desktop_global_state_reference_count": d.refCount, "desktop_state_snapshot_fingerprint": d.fingerprint, "thread_delete_supported": false, "cleanable": false, "requires_explicit_selection": true, "needs_quarantine": false, "manual_review_required": true, "diagnostic_artifact_present": true, "private_host_schema": true, "cleanup_blocker_codes": []string{"desktop_writer_unavailable"}}
		*findings = append(*findings, doc{"platform": "codex-desktop", "platform_session_id": "local:" + id, "thread_id": id, "reason": "Codex Desktop host state remains after the native thread row and rollout were deleted", "platform_updated_at_ms": nil, "codex_indexed": false, "codex_archived": nil, "has_codex_artifacts": true, "rollout": nil, "details": details, "platform_db": owner, "codex_home": c.root, "codex_bin_hint": nil})
		s := c.summary(id)
		if s["display_name"] == nil && len(rawTitles) > 0 {
			s["title"], s["display_name"], s["display_name_source"] = rawTitles[0], titleList[0], desktopTitleSource
			sources, _ := s["metadata_sources"].([]string)
			s["metadata_sources"] = append(sources, desktopTitleSource)
			a := doc{"schema_version": 1}
			for k, v := range s {
				if k != "display_name" && k != "display_name_source" && k != "project_label" && k != "metadata_fingerprint" {
					a[k] = v
				}
			}
			s["metadata_fingerprint"] = "v1:" + hash(a)
			s["title"] = titleList[0]
		}
		*talk = append(*talk, doc{"target": doc{"storage_id": "storage-" + sha([]byte(c.root))[:16], "thread_id": id}, "codex_home": c.root, "summary": s})
	}
	sort.SliceStable(*talk, func(i, j int) bool {
		return str((*talk)[i]["target"].(doc)["thread_id"]) < str((*talk)[j]["target"].(doc)["thread_id"])
	})
}
func (c *catalog) desktopFilter(o options, findings, fail []doc) (doc, bool) {
	if c.desktop == nil || len(c.desktop.databases) == 0 || len(o["thread_id"]) == 0 || len(fail) > 0 {
		return nil, false
	}
	for _, selector := range o["thread_id"] {
		hits := map[string]bool{}
		for _, f := range findings {
			id := str(f["thread_id"])
			if id == selector {
				hits = map[string]bool{id: true}
				break
			}
			if strings.HasPrefix(id, selector) {
				hits[id] = true
			}
		}
		if len(hits) == 0 {
			return doc{"command": "scan", "error": doc{"type": "thread_selection_error", "kind": "not_found", "selector": selector, "matches": []string{}, "homes": []string{}, "message": fmt.Sprintf("Thread selector '%s' did not match any finding", selector)}, "errors": fail}, true
		}
		if len(hits) > 1 {
			ids := keys(hits)
			homes := make([]string, len(ids))
			for i := range ids {
				homes[i] = c.root
			}
			return doc{"command": "scan", "error": doc{"type": "thread_selection_error", "kind": "ambiguous", "selector": selector, "matches": ids, "homes": homes, "message": fmt.Sprintf("Thread selector '%s' is ambiguous (%d matching cleanup targets)", selector, len(ids))}, "errors": fail}, true
		}
	}
	return nil, false
}
