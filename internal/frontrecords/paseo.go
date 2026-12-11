package frontrecords

import (
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
	"path/filepath"
)

func (i *inventory) readPaseo(root string) {
	base := filepath.Join(root, "agents")
	var list []paseo.Row
	var issues []paseo.InventoryIssue
	boundRefs := map[string][]doc{}
	if i.binding != nil {
		var err error
		list, err = paseo.BoundRegistry(root)
		if err == nil {
			boundRefs, err = i.binding.paseoReferences(list)
		}
		if err != nil {
			i.issue(root, base, err.Error(), true)
			return
		}
	} else {
		list, issues = paseo.InventorySnapshot(root)
	}
	for _, f := range issues {
		i.issue(root, f.Path, f.Code, true)
	}
	if len(list) == 0 {
		i.engines["unknown"] = true
	}
	groups := map[string][]paseo.Row{}
	for _, r := range list {
		groups[r.ID] = append(groups[r.ID], r)
		for _, h := range r.References {
			if h.Provider != r.Provider {
				i.issue(root, r.SourcePath, "paseo_provider_reference_conflict", true)
				break
			}
		}
		if r.OpaqueNative && !r.Projected {
			i.issue(root, r.SourcePath, "paseo_native_handle_opaque", false)
		}
		if r.OpaqueSession {
			i.issue(root, r.SourcePath, "paseo_session_handle_opaque", false)
		}
	}
	for _, id := range sorted(groups) {
		items := groups[id]
		providers := map[string]bool{}
		allrefs := []doc{}
		anyChild := false
		for _, r := range items {
			providers[engine("paseo", r.Provider)] = true
			anyChild = anyChild || r.Parent != ""
			if len(items) > 1 {
				i.issue(root, r.SourcePath, "paseo_duplicate_agent_snapshots", true)
			}
			for _, h := range r.References {
				m := doc{"provider": h.Provider, "value": h.Value, "kind": h.Kind, "locator": h.Locator}
				key := sha(python([]any{r.SourcePath, id, m}, true))
				allrefs = append(allrefs, reference("paseo", r.SourcePath, id, h.Provider, h.Locator, h.Value, h.Kind, key))
			}
		}
		for _, en := range sorted(providers) {
			if i.binding != nil {
				allrefs = boundRefs[id]
			}
			i.engines[en] = true
			snaps := []doc{}
			cwds := map[string]bool{}
			for _, r := range items {
				if engine("paseo", r.Provider) == en {
					snaps = append(snaps, r.Snapshot)
					cwds[r.Cwd] = true
				}
			}
			cwd := ""
			if len(cwds) == 1 {
				candidate := sorted(cwds)[0]
				if hostfs.Local(candidate) != "" {
					cwd = candidate
				}
			}
			md := doc{"scope": "persisted_agent_registry", "snapshot_count": len(items), "snapshots": snaps, "coverage": doc{"native_root_verified": false, "writer_coverage_complete": false, "saved_status_is_live_probe": false, "native_transcripts_read": false, "full_record_closure": false, "remote_delete": false, "unscanned_stores": []string{"schedules", "projects_and_workspaces", "provider_histories", "daemon_memory", "client_caches"}}}
			if en == "unsupported:antigravity" {
				md["provider_backend_family_hint"] = "antigravity-cli"
				md["native_cleanup_status"] = "requires_paseo_binding"
				for _, r := range items {
					if r.Snapshot["antigravity_handle_qualified"] != true {
						md["native_cleanup_status"] = "unsupported"
					}
				}
			}
			blockers := []string{"paseo_native_roots_and_writer_coverage_unverified"}
			if len(items) > 1 {
				blockers = append(blockers, "paseo_duplicate_agent_snapshots")
			}
			i.rows = append(i.rows, target{id: id, engine: en, root: root, cwd: cwd, kind: "paseo_agent", sub: anyChild, refs: allrefs, blockers: blockers, metadata: md})
		}
	}
	if i.binding == nil {
		i.issue(root, base, "paseo_native_roots_and_writer_coverage_unverified", false)
	}
}
