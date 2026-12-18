package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Join only a local Codex handle in the database owner's exact namespace.
// A join is historical routing evidence, never sufficient proof of ownership.
type cindyThread struct{ owner, id string }
type cindyLocation struct {
	history, sqlite hostfs.IdentityInfo
	rollout         string
}
type cindySession struct {
	thread cindyThread
	prefix string
}
type cindyHistory struct {
	sessions  []cindySession
	locations map[cindyThread]cindyLocation
}

func (p *referenceProbe) cindySessions(ctx context.Context, tx *sql.Tx, path, prefix string) error {
	var columns int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_xinfo('sessions') WHERE hidden=0 AND name IN ('sdk_session_id','agent_kind','remote_host_id','agent_device_id')").Scan(&columns); err != nil {
		return err
	}
	field := prefix + "sessions"
	if columns != 4 {
		p.counts[prefix+"routing_schema_unverified"]++
		return p.project(ctx, tx, referenceQuery{"sessions", field, "SELECT sdk_session_id FROM sessions"}, field)
	}
	name := filepath.Base(path)
	if prefix == "backup_" {
		i := strings.Index(strings.ToLower(name), ".bak.")
		if i < 0 {
			return unproven
		}
		name = name[:i]
	}
	owner := legacy.CindyOwnerDigest(name)
	rows, err := tx.QueryContext(ctx, `SELECT sdk_session_id, lower(agent_kind) IS 'codex', remote_host_id IS NOT NULL OR agent_device_id IS NOT NULL FROM sessions`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		p.counts[field]++
		if p.counts[field] > rowLimit {
			return unproven
		}
		var handle any
		var codex, remote bool
		if err = rows.Scan(&handle, &codex, &remote); err != nil {
			return err
		}
		id, ok := handle.(string)
		if handle != nil && (!ok || len(id) > 64<<10) {
			return unproven
		}
		p.match(field, id)
		switch {
		case !codex:
			p.counts[prefix+"other_engine_sessions"]++
		case remote:
			p.counts[prefix+"device_or_remote_sessions"]++
		case !IsThreadID(id) || owner == "":
			p.counts[prefix+"unbound_codex_sessions"]++
		default:
			p.cindyIndex.sessions = append(p.cindyIndex.sessions, cindySession{cindyThread{owner, id}, prefix})
		}
	}
	return rows.Err()
}

func (h cindyHistory) reconcile(root string, p *referenceProbe) error {
	seen := map[cindyThread]bool{}
	for _, session := range h.sessions {
		if _, ok := h.locations[session.thread]; !ok {
			p.counts[session.prefix+"location_unmapped"]++
			continue
		}
		p.counts[session.prefix+"owner_location_matches"]++
		seen[session.thread] = true
	}
	p.counts["locations_without_local_session"] = len(h.locations) - len(seen)
	// Never open an arbitrary SQLite file named in an index, including legacy
	// provider paths. Only the dedicated catalog under this profile is probed.
	home := filepath.Join(root, "codex-home")
	info, err := hostfs.DirectoryIdentity(home)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	path := filepath.Join(home, "state_5.sqlite")
	if _, err = observed(path, "file"); errors.Is(err, os.ErrNotExist) {
		p.counts["dedicated_catalog_missing"]++
		return nil
	}
	catalog := map[string]string{}
	err = p.inspectSQLite(home, path, func(ctx context.Context, tx *sql.Tx) error {
		for _, table := range []string{"threads", "thread_spawn_edges"} {
			ok, e := plainTable(ctx, tx, table)
			if e != nil || !ok {
				return unproven
			}
		}
		rows, e := tx.QueryContext(ctx, "SELECT id,rollout_path FROM threads")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var id, rollout string
			if e = rows.Scan(&id, &rollout); e != nil || !IsThreadID(id) || rollout == "" || len(rollout) > 4096 || len(catalog) >= rowLimit || catalog[id] != "" {
				return unproven
			}
			p.match("dedicated_thread", id)
			p.match("dedicated_rollout", filepath.Base(rollout))
			catalog[id] = rollout
		}
		if e = rows.Err(); e != nil {
			return e
		}
		for _, key := range []string{"parent", "child"} {
			field := "dedicated_spawn_" + key
			query := referenceQuery{"thread_spawn_edges", field, "SELECT " + key + "_thread_id FROM thread_spawn_edges"}
			if e = p.project(ctx, tx, query, field); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.counts["dedicated_threads"] = len(catalog)
	for key, loc := range h.locations {
		if seen[key] {
			p.counts["session_locations"]++
		}
		if !info.SameObject(loc.history) || !info.SameObject(loc.sqlite) {
			p.counts["outside_dedicated_or_unverified"]++
			if seen[key] {
				p.counts["session_locations_outside_dedicated"]++
			}
			continue
		}
		if gap := locatorGap(home, key.id, loc.rollout, catalog[key.id]); gap != "" {
			p.counts[gap]++
			p.counts["dedicated_locator_unverified"]++
			if seen[key] {
				p.counts["session_locations_unverified"]++
			}
			continue
		}
		if seen[key] {
			p.counts["session_catalog_matches"]++
		}
		p.counts["dedicated_catalog_matches"]++
	}
	if end, err := hostfs.DirectoryIdentity(home); err != nil || !info.SameObject(end) {
		return changed
	}
	return nil
}

// Classify stale metadata without chasing a locator into a foreign store.
func locatorGap(home, id, path, indexed string) string {
	path = indexedLocator(path)
	if !canonicalRollout(home, id, path) {
		return "noncanonical_locations"
	}
	_, _, err := identity(path)
	if indexed == "" {
		if errors.Is(err, os.ErrNotExist) {
			return "location_without_row_or_file"
		}
		if err == nil {
			return "location_without_row"
		}
		return "location_file_unverified"
	}
	if errors.Is(err, os.ErrNotExist) {
		return "location_without_file"
	}
	if err != nil {
		return "location_file_unverified"
	}
	if filepath.IsLocal(indexed) {
		indexed = filepath.Join(home, indexed)
	}
	if hostfs.Local(indexed) == "" {
		return "catalog_locator_unqualified"
	}
	indexed = indexedLocator(indexed)
	if !canonicalRollout(home, id, indexed) || !samePath(indexed, path) {
		return "location_catalog_mismatch"
	}
	return ""
}

// A project alias names a workspace, never a resumable session. Check every
// physical table of each generation, including the backing tables of vec0
// and both search indexes. Do not load any extension or read message bodies.
func cindyProjectsOnly(ctx context.Context, tx *sql.Tx) error {
	return cindyCatalog(ctx, tx, false)
}

func cindyCatalog(ctx context.Context, tx *sql.Tx, local bool) error {
	schema, err := legacy.ReadCindySchema(ctx, tx)
	if err != nil || !schema.Packaged() {
		return unproven
	}
	var check string
	if err = tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&check); err != nil || check != "ok" {
		return unproven
	}
	var unexpected []string
	for _, r := range schema.Definitions {
		if r[0] != "table" || strings.HasPrefix(r[3], "CREATE VIRTUAL TABLE") {
			continue
		}
		table := r[1]
		if local && (table == "sessions" || table == "messages" || strings.HasPrefix(table, "messages_fts_")) {
			continue
		}
		filter := ""
		switch table {
		case "sqlite_sequence":
			// The packaged message trigger advances this counter even
			// for an agent_switch excluded from the search index.
			if local {
				filter = "name='messages_fts_rows' AND typeof(seq)='integer' AND seq>=0"
			}
		case "project_aliases":
			filter = `typeof(project_key)='text' AND project_key GLOB 'local:?*' AND typeof(alias)='text' AND length(trim(alias)) BETWEEN 1 AND 80 AND typeof(updated_at)='integer'`
		case "recent_workdirs":
			filter = `typeof(path)='text' AND length(path)>0 AND typeof(last_used_at)='integer'`
		case "chat_messages_vec_v1_info":
			filter = `(key='CREATE_VERSION' AND typeof(value)='text' AND value GLOB 'v[0-9]*.[0-9]*.[0-9]*' AND length(value)<=32) OR (key IN ('CREATE_VERSION_MAJOR','CREATE_VERSION_MINOR','CREATE_VERSION_PATCH') AND typeof(value)='integer')`
		case "hook_group_messages_fts_config", "messages_fts_config":
			filter = "k='version' AND typeof(v)='integer'"
		case "hook_group_messages_fts_data", "messages_fts_data":
			filter = "(id=1 AND block=X'') OR (id=10 AND block=X'00000000000000')"
		}
		q := "SELECT 1 FROM " + table
		if filter != "" {
			q += " WHERE (" + filter + ") IS NOT TRUE"
		}
		unexpected = append(unexpected, q)
	}
	var occupied bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS("+strings.Join(unexpected, " UNION ALL ")+")").Scan(&occupied); err != nil || occupied {
		return unproven
	}
	return nil
}

func cindyProfile(path string, children []string) (*storageProof, error) {
	files := doc{}
	proof := &storageProof{files: files}
	for _, child := range children {
		name := filepath.Base(child)
		if name == "codex-accounts" || name == "cindy.db"+migrationSuffix {
			continue
		}
		base, role := sqliteMemberRole(name)
		if role != "database" || !cindyStoreName.MatchString(base) {
			return nil, unproven
		}
		if original, _, backup := strings.Cut(base, ".bak."); backup && !slices.Contains(children, filepath.Join(path, original)) {
			return nil, unproven
		}
	}
	for _, child := range children {
		var err error
		switch filepath.Base(child) {
		case "codex-accounts":
			continue
		case "cindy.db" + migrationSuffix:
			files[child], err = migrationEvidence(child)
		default:
			files[child], err = closedDatabase(child, cindyProjectsOnly)
			proof.layout = cindyProjects
		}
		if err != nil {
			return nil, err
		}
	}
	if len(files) == 0 {
		return nil, nil
	}
	return proof, nil
}
