package records

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func canonical(path string) string {
	plain, e := filepath.Abs(path)
	if e != nil {
		return path
	}
	// Preserve the lexical path until both spellings identify the same object.
	if hostfs.Local(plain) == "" {
		return plain
	}
	before, ok, e := observe(plain, "")
	if e != nil || !ok {
		return plain
	}
	resolved, e := filepath.EvalSymlinks(plain)
	if e != nil {
		return plain
	}
	after, ok, e := observe(resolved, "")
	if e != nil || !ok || !os.SameFile(before, after) {
		return plain
	}
	return filepath.Clean(resolved)
}
func orderedAliasFiles(parts []transcript, files []string, root string, manifest []doc) []string {
	seen := map[string]bool{}
	result := []string{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			result = append(result, p)
		}
	}
	for _, t := range parts {
		add(t.path)
	}
	for _, m := range manifest {
		if m["node_type"] == "file" {
			add(filepath.Join(root, filepath.FromSlash(stringAt(m, "relative_path"))))
		}
	}
	return result
}

// ObserveAliases reports physical identity only for the supplied local files.
func ObserveAliases(root string, paths []string) map[string]any {
	aliases, _ := fileAliases([]doc{{"_root": root, "_files": paths}})
	return aliases
}

func fileAliases(rows []doc) (doc, doc) {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00")
	entries := []doc{}
	roots := []string{}
	rootSet := map[string]bool{}
	pathSet := map[string]bool{}
	groups := map[string][]int{}
	complete := true
	for _, r := range rows {
		root := stringAt(r, "_root")
		if !rootSet[root] {
			rootSet[root] = true
			roots = append(roots, root)
		}
		for _, p := range r["_files"].([]string) {
			if pathSet[p] {
				continue
			}
			pathSet[p] = true
			a := doc{"lexical_path": p, "resolved_path": nil, "readlink": nil, "kind": "unknown", "device_id": nil, "file_id": nil, "nlink": nil,
				"known_paths": []string{}, "known_hardlink_paths": []string{}, "hardlink_count_matches": nil,
				"probe_complete": false, "errors": []string{}, "alias_coverage_complete": false}
			info, ok, e := observe(p, "file")
			if e == nil && ok {
				identity, known := hostfs.Identity(p, info)
				next, present, err := observe(p, "file")
				if known && err == nil && present && os.SameFile(info, next) {
					other, confirmed := hostfs.Identity(p, next)
					if confirmed && identity == other {
						a["kind"] = "regular_file"
						a["resolved_path"] = canonical(p)
						a["device_id"] = identity.Device
						a["file_id"] = json.Number(identity.File)
						a["nlink"] = identity.Links
						a["probe_complete"] = true
						key := fmt.Sprint(identity.Device, ":", identity.File)
						groups[key] = append(groups[key], len(entries))
					}
				}
			}
			if a["probe_complete"] != true {
				complete = false
				a["errors"] = []string{"file_identity_unavailable"}
			}
			entries = append(entries, a)
		}
	}
	for _, indexes := range groups {
		names, resolved := []string{}, []string{}
		seen := map[string]bool{}
		var nlinks uint64
		consistent := true
		for j, i := range indexes {
			entry := entries[i]
			names = append(names, stringAt(entry, "lexical_path"))
			p := stringAt(entry, "resolved_path")
			if !seen[p] {
				seen[p] = true
				resolved = append(resolved, p)
			}
			n := entry["nlink"].(uint64)
			if j > 0 && nlinks != n {
				consistent = false
			}
			nlinks = n
		}
		for _, i := range indexes {
			entries[i]["known_paths"] = names
			entries[i]["known_hardlink_paths"] = resolved
			if consistent {
				entries[i]["hardlink_count_matches"] = uint64(len(resolved)) == nlinks
			}
		}
	}
	return doc{"observed_at": now, "roots": roots, "entries": entries, "errors": []any{}, "probe_complete": complete, "coverage": "supplied_paths_only",
			"alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven"},
		doc{"observed_at": now, "stores": []any{}, "errors": []any{}, "probe_complete": true, "coverage": "selected_codex_store_metadata_paths", "alias_coverage_complete": false,
			"hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven", "sqlite_home_and_api_storage_coverage": "not_probed"}
}
