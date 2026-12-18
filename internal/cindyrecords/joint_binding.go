package cindyrecords

import (
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

var cindyDatabaseName = regexp.MustCompile(`^(?:cindy|xdt-maker)(?:-[A-Za-z0-9_-]{1,128})?\.db$`)
var cindyThreadID = regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func explicitCodex(o options) bool {
	return len(o["engine"]) == 1 && last(o, "engine") == "codex" &&
		len(o["cindy_root"]) == 1 && len(o["cindy_db"]) == 1 && len(o["cindy_codex_home"]) == 1
}

func singleCindyStore(o options, ns []namespace) (namespace, error) {
	var n namespace
	if (!explicitCodex(o) && !explicitClaude(o)) || len(ns) != 1 {
		return n, bad("cindy_joint_single_profile_database_required")
	}
	return checkedCindyStore(o, ns[0])
}
func checkedCindyStore(o options, n namespace) (namespace, error) {
	if !cindyDatabaseName.MatchString(filepath.Base(n.db)) || archived(filepath.Base(n.db)) ||
		legacy.PathSpelling(n.db) != legacy.PathSpelling(last(o, "cindy_db")) || filepath.Dir(n.db) != n.root {
		return n, bad("cindy_joint_database_owner_unqualified")
	}
	for _, path := range []string{n.root, n.db, n.home} {
		if hostfs.Local(path) == "" || filepath.Clean(path) != path {
			return n, bad("cindy_joint_canonical_local_paths_required")
		}
		actual, err := legacy.PhysicalPath(path)
		if err != nil || actual != path {
			return n, bad("cindy_joint_canonical_local_paths_required")
		}
	}
	if rel, err := filepath.Rel(n.home, n.root); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return n, bad("cindy_joint_profile_inside_native_store")
	}
	if _, err := cindyID(n.home, "dir"); err != nil {
		return n, err
	}
	return n, nil
}

func cindyNativeCatalog(n namespace) (map[string]doc, error) {
	rows, err := native.NativeCatalogRows(n.home)
	if err != nil {
		return nil, err
	}
	qualified := map[string]doc{}
	for _, row := range rows {
		id := str(row["thread_id"])
		rollouts, _ := row["rollouts"].([]doc)
		if cindyThreadID.MatchString(id) && row["artifact_present"] == true && row["indexed"] == true &&
			row["deletable"] == true && len(rollouts) == 1 && row["codex_home"] == n.home {
			qualified[id] = row
		}
	}
	return qualified, nil
}

func embeddedCindyHome(n namespace) bool {
	rel, err := filepath.Rel(n.root, n.home)
	return err == nil && filepath.IsLocal(rel)
}

func jointCapability() doc {
	if runtime.GOOS != "windows" {
		code, reason := "cindy_joint_windows_required", "Offline Cindy transactions require Windows."
		c := capability("codex", false)
		c["reason"], c["blocker_codes"], c["blockers"] = reason, []string{code}, []doc{{"blocker_code": code, "message": reason}}
		return c
	}
	return doc{"client": "cindy", "engine": "codex", "inventory": true, "native_delete": true,
		"frontend_session_delete": true, "frontend_reference_delete": true, "frontend_project_delete": false,
		"remote_delete": false, "verify": true, "mode": "partial", "blocker_codes": []string{}, "blockers": []doc{},
		"reason": "Joint deletion requires an exact local session and native thread, closed clients and a qualified offline plan."}
}

func pairedCindyTarget(t doc, b binding, row, cap doc) {
	id := str(b.handle)
	store := doc{"backend": "codex", "kind": "codex_home", "path": b.home, "canonical_path": b.home, "value": "codex:codex_home:" + b.home}
	if b.engine == "claude" {
		store = doc{"backend": "claude", "kind": "config_dir", "path": b.home, "canonical_path": b.home, "value": "claude:config_dir:" + b.home}
		t["transcript_paths"], t["manifest_sha256"] = row["transcript_paths"], row["manifest_sha256"]
	}
	key := doc{"record_id": id, "kind": "record", "store": store, "value": str(store["value"]) + ":record:" + id}
	t["record_id"], t["record_key"], t["classification"] = id, key, row["classification"]
	t["references"].([]doc)[0]["native_record"] = key
	summary := cindyObj(row["summary"])
	t["is_subagent"], t["parent_thread_ids"] = summary["is_subagent"], summary["parent_thread_ids"]
	if t["is_subagent"] == true {
		t["record_kind"] = "subagent"
	}
	t["descendant_thread_ids"], t["lineage_status"] = row["descendant_thread_ids"], row["lineage_status"]
	t["capability"], t["blocker_codes"], t["blockers"] = cap, cap["blocker_codes"], cap["blockers"]
}
