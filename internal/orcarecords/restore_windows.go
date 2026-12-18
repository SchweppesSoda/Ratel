package orcarecords

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// The journal owns the session. Profiles and their older copies can add
// witnesses, but cannot create a binding or change its host or workspace.
type restoreIndex struct {
	sessions    map[string]record
	tabs        map[string]string
	identifiers map[string]bool
	sources     map[string][]doc
}

func (s *jointSnapshot) indexJournal(ctx context.Context, tx *sql.Tx, schema string, j journal) error {
	idx := &restoreIndex{sessions: map[string]record{}, tabs: j.tabs, identifiers: map[string]bool{}, sources: map[string][]doc{}}
	s.restore = idx
	for _, r := range j.records {
		idx.sessions[r.id] = r
		idx.identifiers[r.id] = true
		if tab := j.tabs[r.id]; tab != "" {
			idx.identifiers[tab] = true
		}
		for _, h := range r.handles {
			if h.native != "" {
				idx.identifiers[h.native] = true
			}
		}
	}
	var recorded string
	if e := tx.QueryRowContext(ctx, "SELECT value FROM agent_session_store_meta WHERE key='session_tabs_recorded'").Scan(&recorded); e != nil || recorded != "1" {
		return errors.New("orca_session_tabs_coverage_unknown")
	}
	if schema == orcaJournalSQL {
		return nil
	}
	var bad int
	if e := tx.QueryRowContext(ctx, `SELECT EXISTS(
        SELECT 1 FROM agent_session_records r
        LEFT JOIN journal_chat_state c ON c.session_id=r.session_id
        LEFT JOIN agent_session_store_meta d ON d.key='chat.deleted:'||r.session_id
        WHERE c.workspace_id IS NOT json_extract(r.record_json,'$.location.workspaceId') OR d.key IS NOT NULL
        UNION ALL SELECT 1 FROM journal_chat_state c LEFT JOIN agent_session_records r USING(session_id)
        WHERE r.session_id IS NULL)`).Scan(&bad); e != nil || bad != 0 {
		return errors.New("orca_journal_workspace_unverified")
	}
	if !s.readOnly {
		return nil
	}
	// A turn or submission may refer to a thread absent from the current
	// handle chain. Never infer its owner from a same-numbered native row.
	rows, e := tx.QueryContext(ctx, `SELECT session_id,codex_thread_id FROM journal_items WHERE codex_thread_id IS NOT NULL
        UNION SELECT session_id,codex_thread_id FROM journal_submission_attempts WHERE codex_thread_id IS NOT NULL`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var sid, tid string
		if e = rows.Scan(&sid, &tid); e != nil {
			return e
		}
		if !slices.ContainsFunc(idx.sessions[sid].handles, func(h handle) bool { return h.provider == "codex" && h.native == tid }) {
			return errors.New("orca_journal_thread_unverified")
		}
	}
	return rows.Err()
}

func (idx *restoreIndex) protected(v any) bool {
	switch x := v.(type) {
	case string:
		return idx.identifiers[x]
	case doc:
		for k, item := range x {
			if idx.identifiers[k] || idx.protected(item) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if idx.protected(item) {
				return true
			}
		}
	}
	return false
}

func (s *jointSnapshot) observe(state doc, path, profile string, active bool, rev int64) error {
	idx := s.restore
	if s.readOnly && idx.protected(state["automationRuns"]) {
		return errors.New("orca_joint_protected_automation_run")
	}
	if textOfNum(state["schemaVersion"]) != "1" {
		return errors.New("orca_joint_unknown_profile_state_version")
	}
	hosts, ok := state["workspaceSessionsByHostId"].(doc)
	if !ok && present(state, "workspaceSessionsByHostId") {
		return errors.New("orca_joint_unknown_host_layout")
	}
	if present(state, "workspaceSession") {
		if e := idx.workspace(state["workspaceSession"], "local", "workspaceSession", path, profile, active, rev); e != nil {
			return e
		}
	}
	for _, host := range controllerKeys(hosts) {
		if host == "" || controllerCanonicalHost(host) != host {
			return errors.New("orca_joint_unknown_workspace_host")
		}
		if e := idx.workspace(hosts[host], host, "workspaceSessionsByHostId", path, profile, active, rev); e != nil {
			return e
		}
	}
	return nil
}

func (idx *restoreIndex) workspace(value any, host, projection, path, profile string, active bool, rev int64) error {
	state := asControllerDoc(value)
	tabs, ok := state["unifiedTabs"].(doc)
	if state == nil || !ok && present(state, "unifiedTabs") {
		return errors.New("orca_joint_unverified_workspace")
	}
	seen := map[string]bool{}
	for _, ws := range controllerKeys(tabs) {
		list, ok := tabs[ws].([]any)
		if !ok {
			return errors.New("orca_joint_unverified_tab_list")
		}
		for _, item := range list {
			row := asControllerDoc(item)
			id, sid := text(row["id"]), text(row["entityId"])
			if !validText(id, 512) || seen[id] || row["worktreeId"] != ws || !validText(row["contentType"], 512) {
				return errors.New("orca_joint_ambiguous_tab")
			}
			seen[id] = true
			actual := host
			if present(row, "executionHostId") {
				actual = text(row["executionHostId"])
				if actual == "" || controllerCanonicalHost(actual) != actual || projection == "workspaceSessionsByHostId" && actual != host {
					return errors.New("orca_restore_host_conflict")
				}
			}
			if actual != "local" {
				continue
			}
			r, known := idx.sessions[sid]
			if row["contentType"] != "agent-session" && !known && !idx.identifiers[id] {
				continue
			}
			if !known || r.host != "local" || r.wsl != "" || r.workspace != ws || idx.tabs[sid] != id || row["contentType"] != "agent-session" || row["agentSessionAgent"] != r.provider || len(r.handles) == 0 {
				return errors.New("orca_restore_session_conflict")
			}
			witness := doc{"source": path, "profile_id": profile, "active": active, "projection": projection, "workspace_id": ws, "tab_id": id}
			if rev > 0 {
				witness["revision"] = rev
			}
			idx.sources[sid] = append(idx.sources[sid], witness)
		}
	}
	return nil
}

// Keep the narrow journal-only reader for installations without workspace
// state. Unknown recovery families must never slip through that fast path.
func (i *inventory) restoration(root, db string) (journal, *jointSnapshot) {
	paths, code := listDir(root)
	multi := code != "present"
	for _, path := range paths {
		name := strings.ToLower(filepath.Base(path))
		switch name {
		case "agent-hooks":
			i.issue(root, path, "agent_hooks_namespaces_not_covered", nil)
		case "orca-runtime.json":
			i.issue(root, path, "runtime_verification_not_covered", nil)
		case "profiles", "agent-sessions", "profile-move-intents", profileIndex:
			multi = true
		default:
			if strings.HasPrefix(name, "orca-data.") || strings.HasPrefix(name, profileDB) ||
				strings.HasPrefix(name, "agent-session-") && path != db {
				multi = true
			}
		}
	}
	if !multi {
		return readJournal(root, db), nil
	}
	s := newSnapshot(root)
	s.readOnly = true
	var j journal
	if e := s.readRestore(&j); e != nil {
		message := e.Error()
		if !strings.HasPrefix(message, "orca_") {
			message = "orca_restore_snapshot_unverified"
		}
		i.issue(root, root, message, nil)
		return readJournal(root, db), nil
	}
	return j, s
}

func (s *jointSnapshot) readRestore(j *journal) error {
	if e := s.sources(); e != nil {
		return e
	}
	if _, e := s.file(s.journal); e != nil {
		return e
	}
	if e := s.prepareJournal(j, nil); e != nil {
		return e
	}
	return s.prepareProfiles()
}

func (i *inventory) reportSources(root string, start int, s *jointSnapshot) {
	// Recheck the entire generation after projecting the independent native stores.
	if e := checkGeneration(s.proof(nil), s.pairingFileID); e != nil {
		i.issue(root, root, "orca_restore_generation_changed", nil)
		return
	}
	for _, r := range i.rows[start:] {
		refs, _ := r.Value["references"].([]doc)
		for _, ref := range refs {
			sid := text(ref["frontend_id"])
			if sources := s.restore.sources[sid]; len(sources) > 0 {
				for _, source := range sources {
					source["sha256"] = s.files[text(source["source"])].before["sha256"]
				}
				ref["restore_sources"] = sources
			}
			if ref["engine"] == "codex" && r.Value["classification"] != "healthy" {
				i.issue(root, s.journal, "orca_restore_native_binding_unverified", nil)
			}
		}
	}
}
