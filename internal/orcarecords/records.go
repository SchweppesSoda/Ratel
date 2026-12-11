package orcarecords

import (
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"github.com/SchweppesSoda/Ratel/internal/refreport"
	"path/filepath"
	"slices"
	"strings"
)

// A runtime home is eligible only when this record names it verbatim. The
// account marker is different evidence and has an independently checked owner.
func (i *inventory) associate(root, db string, r record, stores map[string]doc) (doc, bool) {
	builtin := r.provider == "codex" || r.provider == "claude"
	complete := !r.recovery
	if r.recovery && builtin {
		i.issue(root, db, "record_recovery_metadata_not_covered", nil)
	}
	if !builtin {
		return nil, false
	}
	if r.provider == "claude" {
		if r.host == "local" && r.wsl == "" && !r.recovery && r.claudeLaunch != "" && hostfs.Local(r.claudeLaunch) == r.claudeLaunch {
			s := store("claude", r.claudeLaunch)
			rows, e := records.ClaudeBindingRows(r.claudeLaunch)
			if e == nil && len(r.handles) > 0 && !slices.ContainsFunc(r.handles, func(h handle) bool {
				return !slices.ContainsFunc(rows, func(row doc) bool { return row["session_id"] == h.native })
			}) {
				return s, true
			}
			i.issue(root, db, "orca_native_catalog_projection_unavailable", s)
		} else {
			i.issue(root, db, "record_native_root_unproven", nil)
		}
		return nil, false
	}
	if r.launched != "" && r.home != r.launched {
		return nil, false
	}
	var candidate doc
	if r.host == "local" && r.wsl == "" {
		if h := hostfs.Local(r.home); h != "" {
			accounts := filepath.Join(root, "codex-accounts")
			expectedRuntime := filepath.Join(root, "codex-runtime-home", "home")
			accountLayout := filepath.Base(h) == "home" && samePath(filepath.Dir(filepath.Dir(h)), accounts)
			runtimeLayout := samePath(h, expectedRuntime)
			if accountLayout || runtimeLayout {
				candidate = store("codex", h)
			}
			if s := stores[physical(h)]; s != nil {
				return s, complete
			}
			if accountLayout && account(root, h, filepath.Base(filepath.Dir(h))) || runtimeLayout && hostfs.NewProbe().Inspect(h, "orca", "dir").Info != nil && inDir(physical(h), physical(root)) && hostfs.NewProbe().Inspect(filepath.Join(h, "sessions"), "orca", "dir").Info != nil {
				stores[physical(h)] = candidate
				return candidate, complete
			}
		}
	}
	i.issue(root, db, "record_native_root_unproven", candidate)
	return nil, false
}
func (i *inventory) record(root, db, canonical string, r record, stores map[string]doc) {
	storeInfo, complete := i.associate(root, db, r, stores)
	engine := r.provider
	builtin := engine == "codex" || engine == "claude"
	if !builtin {
		engine = "unsupported:" + engine
	}
	namespace := "local"
	if r.wsl != "" {
		namespace = "wsl"
	} else if r.host != "local" {
		namespace = "opaque"
	}
	for n, h := range r.handles {
		role, lifecycle := "history", "historical"
		if n == len(r.handles)-1 {
			role, lifecycle = "current", "unknown"
		}
		parts := []any{"orca", canonical, r.id, h.id, role, h.provider, h.native, h.leaf}
		if !builtin {
			parts = append(parts, h.transport)
		}
		key, e := refreport.PythonJSON(parts, true)
		if e != nil {
			i.issue(root, db, "record_json_invalid", nil)
			continue
		}
		ref := doc{"client": "orca", "source": db, "frontend_id": r.id, "native_id": h.native, "raw_backend": h.provider, "engine": engine, "binding_key": key, "kind": role, "lifecycle": lifecycle, "source_locator": "agent_session_records/" + r.id + "/providerHandleChain/" + h.id, "evidence_complete": complete, "host": r.host, "path_namespace": namespace}
		if storeInfo != nil {
			ref["native_record"] = doc{"store": storeInfo, "record_id": h.native, "kind": "record", "value": text(storeInfo["value"]) + ":record:" + h.native}
		} else if r.home != "" {
			ref["opaque_native_locator"] = r.home
		}
		i.rows = append(i.rows, refreport.Unverified("orca", reason, engine, root, h.native, r.id, key, ref, complete))
	}
}
func populated(home string) bool {
	for _, n := range []string{"state_5.sqlite", "state_5.sqlite-wal", "state_5.sqlite-shm", "state_5.sqlite-journal", "session_index.jsonl", "archived_sessions", "sessions"} {
		p := filepath.Join(home, n)
		v := hostfs.NewProbe().Entry(p)
		if v.Status == "missing" {
			continue
		}
		if v.Info == nil || !v.Info.IsDir() {
			return true
		}
		names, status := listDir(p)
		if status != "present" || len(names) > 0 {
			return true
		}
	}
	return false
}
func (i *inventory) profile(root string, inspect bool) {
	db := journalPath(root)
	v := hostfs.NewProbe().Inspect(root, "orca", "dir")
	if v.Info == nil {
		code := "profile_unavailable"
		if v.Status == "unexpected_type" || v.Status == "redirected" {
			code = "orca_directory_redirected"
		}
		i.issue(root, db, code, nil)
	} else {
		start := len(i.rows)
		stores := i.accounts(root)
		j, sources := i.restoration(root, db)
		for _, c := range j.errors {
			i.issue(root, db, c, nil)
		}
		canonical := physical(db)
		for _, rec := range j.records {
			i.record(root, db, canonical, rec, stores)
		}
		i.addCatalogs(root, stores, start)
		if sources != nil {
			i.reportSources(root, start, sources)
		}
	}
	if inspect {
		i.issue(root, root, "orca_runtime_ownership_unproven", nil)
		i.owners[root] = doc{"owner_client": "orca", "owner_process_root": root, "clients_closed": nil, "probe_complete": false, "coverage_complete": false, "errors": []string{"orca_runtime_ownership_unproven"}}
	}
}

// Run reads the selected Orca profiles with process launch disabled.
// --codex-bin describes a possible provider. A records query never runs it.
func Run(o map[string][]string) (any, int) {
	if v := o["platform"]; len(v) > 0 && !slices.Contains(v, "all") && !slices.Contains(v, "orca") {
		return refreport.Invalid("ValueError", "--client orca and --platform "+strings.Join(v, ",")+" conflict")
	}
	if len(o["record_id"]) > 0 && len(o["thread_id"]) > 0 && !slices.Equal(o["record_id"], o["thread_id"]) {
		return refreport.Invalid("ValueError", "--record-id and --thread-id must agree when used together")
	}
	roots, e := roots(o)
	if e != nil {
		return refreport.Invalid("OrcaDiscoveryError", e.Error())
	}
	i := inventory{errors: []doc{}, seen: map[string]bool{}, owners: map[string]doc{}}
	for _, root := range roots {
		i.profile(root, last(o, "inspect_clients") == "true")
	}
	return (refreport.Input{Client: "orca", Reason: reason, Declared: []string{"codex"}, Rows: i.rows, Errors: i.errors, Owners: i.owners, Aliases: aliasViews}).Render(o)
}
