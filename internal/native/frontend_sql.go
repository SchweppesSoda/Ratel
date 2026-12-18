package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

// Each statement projects only a reference field. Do not pull message bodies,
// tool arguments or arbitrary JSON values into the report or error strings.
type referenceQuery struct{ table, count, query string }

func (p *referenceProbe) inspectSQLite(root, path string, project func(context.Context, *sql.Tx) error) error {
	return p.inspected.withSQLiteCopy(root, path, readTransaction(project))
}

func (p *referenceProbe) database(root, path, prefix string, queries []referenceQuery) error {
	return p.inspectSQLite(root, path, func(ctx context.Context, tx *sql.Tx) error {
		extra, err := p.additionalFields(ctx, tx, prefix)
		if err != nil {
			return err
		}
		queries = append(queries, extra...)
		if prefix != "t3_" {
			if ok, e := plainTable(ctx, tx, "sessions"); e != nil || !ok {
				return unproven
			}
			if err = p.cindySessions(ctx, tx, path, prefix); err != nil {
				return err
			}
		}
		backup := prefix == "t3_" && strings.Contains(strings.ToLower(filepath.Base(path)), ".bak.")
		if prefix == "t3_" {
			if err = p.t3RestoreTables(ctx, tx, backup); err != nil {
				return err
			}
		}
		for _, q := range queries {
			ok, err := plainTable(ctx, tx, q.table)
			if err != nil || !ok {
				return unproven
			}
			field := q.count
			if backup {
				field = "backup_" + field
			}
			if err = p.project(ctx, tx, q, field); err != nil {
				return err
			}
		}
		return nil
	})
}

// No thread payloads are needed to distinguish empty projections from
// populated but unrecognized recovery data. Use the binding reader's
// schema fingerprint and table set without granting binding authority.
func (p *referenceProbe) t3RestoreTables(ctx context.Context, tx *sql.Tx, backup bool) error {
	prefix := ""
	if backup {
		prefix = "backup_"
	}
	if version, err := t3schema.InventoryVersion(ctx, tx); err == nil {
		p.counts[prefix+"recognized_ddl"]++
		p.counts[prefix+"ddl_"+version]++
	} else if t3schema.ProjectHistory(ctx, tx) == nil {
		p.counts[prefix+"project_baselines"]++
	} else {
		p.counts[prefix+"unrecognized_ddl"]++
	}
	for _, table := range append(t3schema.ThreadTables(), "orchestration_v2_projection_context_transfers", "pending_settle_scripts", "peer_environment_links") {
		ok, err := plainTable(ctx, tx, table)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			return err
		}
		p.counts[prefix+"restore_tables"]++
		p.counts[prefix+"restore_rows"] += n
		if n > 0 {
			p.counts[prefix+"populated_restore_tables"]++
			// Only the fixed, reviewed names above may become report keys.
			p.counts[prefix+"rows_in_"+table] += n
			if table == "orchestration_events" {
				if err = p.t3LegacyStreams(ctx, tx, prefix, n); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (p *referenceProbe) t3LegacyStreams(ctx context.Context, tx *sql.Tx, prefix string, total int) error {
	var columns int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_xinfo('orchestration_events') WHERE hidden=0 AND name IN ('stream_id','aggregate_kind')").Scan(&columns); err != nil {
		return err
	}
	if columns != 2 {
		p.counts[prefix+"unclassified_legacy_events"] += total
		return nil
	}
	var threads, projects int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE aggregate_kind COLLATE BINARY='thread'),
	count(*) FILTER (WHERE aggregate_kind COLLATE BINARY='project') FROM orchestration_events`).Scan(&threads, &projects); err != nil {
		return err
	}
	p.counts[prefix+"legacy_project_events"] += projects
	p.counts[prefix+"unclassified_legacy_events"] += total - threads - projects
	field := prefix + "legacy_thread_stream"
	return p.project(ctx, tx, referenceQuery{"orchestration_events", field,
		"SELECT stream_id FROM orchestration_events WHERE aggregate_kind COLLATE BINARY='thread'"}, field)
}

var tableName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,127}$")

// Keep the schema lookup and all projections on the same private snapshot.
// Names from sqlite_schema must pass a strict identifier check. Ignore views,
// FTS shadow tables and generated columns.
func (p *referenceProbe) additionalFields(ctx context.Context, tx *sql.Tx, prefix string) ([]referenceQuery, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name, lower(c.name)
 FROM pragma_table_list m JOIN pragma_table_xinfo(m.name, 'main') c
 WHERE m.schema='main' AND m.type='table' AND c.hidden=0 AND lower(c.name) IN
 ('native_thread_id','native_session_id','sdk_session_id','codex_thread_id','provider_session_id',
  'payload_json','runtime_payload_json')
 ORDER BY m.name,c.cid LIMIT 257`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var extra []referenceQuery
	for n := 0; rows.Next(); n++ {
		var table, field string
		if err := rows.Scan(&table, &field); err != nil || n >= 256 || !tableName.MatchString(table) {
			return nil, unproven
		}
		switch field {
		case "payload_json":
			if prefix != "t3_" || (table != "orchestration_events" && !strings.HasPrefix(table, "orchestration_v2_projection_")) || table == "orchestration_v2_projection_messages" {
				continue
			}
			p.counts["history_tables"]++
			// The required provider mapping already has its own projection.
			if table != "orchestration_v2_projection_provider_threads" {
				extra = append(extra, referenceQuery{table, "projection_references", t3References(table)})
			}
		case "runtime_payload_json":
			if prefix == "t3_" && table == "provider_session_runtime" {
				extra = append(extra, referenceQuery{table, "import_references",
					structuredReferences(table, "runtime_payload_json", "")})
				extra = append(extra, referenceQuery{table, "import_paths",
					`SELECT CASE WHEN item.type='object' AND json_type(item.value,'$.filePath')='text'
					THEN json_extract(item.value,'$.filePath') ELSE 0 END
					FROM provider_session_runtime r,json_each(r.runtime_payload_json,'$.importedTranscripts') item
					WHERE item.type!='object' OR json_type(item.value,'$.filePath') IS NOT NULL`})
			}
		default:
			if field == "sdk_session_id" && table == "sessions" && prefix != "t3_" {
				continue
			}
			p.counts[prefix+"additional_columns"]++
			extra = append(extra, referenceQuery{table, prefix + "additional_handles",
				"SELECT " + field + " FROM \"" + table + "\" WHERE " + field + " IS NOT NULL"})
		}
	}
	return extra, rows.Err()
}

// json_extract alone silently selects the first duplicate. Validate each
// document independently (parent IDs are local to a single json_tree).
// Only named handles leave SQLite. Ignore quoted examples in conversations.
func structuredReferences(table, column, filter string) string {
	source := ` FROM "` + table + `" AS t`
	field := "t." + column
	return `SELECT 0` + source + ` WHERE ` + filter + field + ` IS NOT NULL AND (
 typeof(` + field + `)!='text' OR NOT json_valid(` + field + `) OR json_type(` + field + `)!='object'
 OR EXISTS (SELECT 1 FROM json_tree(` + field + `) AS v
 WHERE (key IN ('payload','payloadJson','resumeCursor','runtimePayload') AND type='text')
 OR (key='importedTranscripts' AND type!='array')
 OR (key IN ('nativeHandle','nativeThreadRef','providerThreadRef') AND type='object' AND
 (SELECT count(*) FROM json_each(v.value) AS h WHERE h.key IN ('id','nativeId'))!=1))
 OR EXISTS (SELECT 1 FROM json_tree(` + field + `) WHERE typeof(key)='text'
 GROUP BY parent,key HAVING count(*)>1))
 UNION ALL SELECT CASE
 WHEN j.key IN ('nativeThreadRef','providerThreadRef','nativeHandle') AND j.type='object' THEN
 CASE WHEN j.key IN ('nativeThreadRef','providerThreadRef') AND json_type(j.value,'$.nativeId')='text' THEN json_extract(j.value,'$.nativeId')
      WHEN j.key='nativeHandle' AND json_type(j.value,'$.id')='text' THEN json_extract(j.value,'$.id')
      ELSE 0 END
 WHEN j.key IN ('nativeThreadRef','providerThreadRef') AND j.type!='null' THEN 0
 WHEN j.type='text' THEN j.value WHEN j.type!='null' THEN 0 END` + source + `, json_tree(` + field + `) AS j
 WHERE ` + filter + `j.key IN ('nativeThreadRef','providerThreadRef','nativeThreadId','nativeHandle','providerSessionId','threadId',
 'native_thread_id','codex_thread_id','codexThreadId','sdkSessionId','fromSdkSessionId','sessionId','nativeSessionId')
 AND NOT EXISTS (SELECT 1 FROM json_each('["message","messages","text","content","prompt","transcript","body","description","title","draft","attachments"]') AS private
 WHERE j.fullkey GLOB ('*.' || private.value || '[.[]*'))
 AND (j.fullkey GLOB '*.toolCalls[.[]*' OR j.fullkey GLOB '*.toolCall[.[]*' OR
 (j.fullkey NOT GLOB '*.input[.[]*' AND j.fullkey NOT GLOB '*.output[.[]*'))`
}
func t3References(table string) string {
	return structuredReferences(table, "payload_json", "")
}

func (p *referenceProbe) project(ctx context.Context, tx *sql.Tx, q referenceQuery, field string) error {
	rows, err := tx.QueryContext(ctx, q.query)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := p.counts[q.count]
	for rows.Next() {
		count++
		if count > rowLimit {
			return unproven
		}
		var value any
		if err = rows.Scan(&value); err != nil {
			return err
		}
		if value == nil {
			continue
		}
		text, ok := value.(string)
		if !ok || len(text) > 64<<10 {
			return unproven
		}
		p.match(field, text)
	}
	p.counts[q.count] = count
	return rows.Err()
}

func (p *referenceProbe) t3(root string) error {
	dir := filepath.Join(root, "userdata")
	paths, err := names(dir, 4096)
	if err != nil {
		return err
	}
	var issue error
	p.members("userdata_", paths,
		"statev2.sqlite|statev2.sqlite-wal|statev2.sqlite-shm|server-owner.sqlite|"+
			"server-owner.sqlite-journal|settings.json|keybindings.json|desktop-settings.json|"+
			"client-settings.json|saved-environments.json|logs|themes|browser-artifacts|attachments|secrets|"+
			"anonymous-id|environment-id|server-runtime.json|cli-command-path-entry|cli-command-first-launch|"+
			"connection-catalog.json|wsl-server-tree|ssh-launcher-id|shell-environment-cache.json|snap-shots|"+
			"push-hooks|usage-model-rates.json|storage-cleanup-leftovers.json|speech|device|backups|snapshots|"+
			"imports|cache|worktrees|tools|plugins|browser|tmp|workspace-icons|project-icons|auth|terminal|"+
			"skills")
	var ownerFiles []string
	for _, path := range paths {
		name := strings.ToLower(filepath.Base(path))
		switch name {
		case "server-owner.sqlite", "server-owner.sqlite-journal":
			ownerFiles = append(ownerFiles, path)
			continue
		case "backups", "snapshots", "imports":
			children, err := names(path, 4096)
			if err != nil || len(children) != 0 {
				issue = unproven
			}
			p.counts["recovery_directory_entries"] += len(children)
			continue
		}
		if name == "statev2.sqlite" {
			continue
		}
		if strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm") {
			if _, _, err := identity(path[:len(path)-4]); err != nil || strings.HasPrefix(name, "server-owner.sqlite") {
				issue = unproven
			}
			p.counts["sidecars"]++
			continue
		}
		p.counts["additional_userdata_entries"]++
		if strings.Contains(name, "backup") || strings.Contains(name, "import") {
			p.counts["possible_recovery_entries"]++
		}
		if !strings.Contains(name, "sqlite") {
			if strings.HasPrefix(name, "state") || strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".bak") {
				issue = unproven
			}
			continue
		}
		if !strings.HasPrefix(name, "statev2.sqlite.bak.") || strings.HasSuffix(name, "-journal") {
			p.counts["unrecognized_database_names"]++
			issue = unproven
			continue
		}
		p.counts["backup_databases"]++
		if p.counts["backup_databases"] > 16 {
			return unproven
		}
		if err = p.t3Database(root, path); err != nil {
			issue = err
		}
	}
	if len(ownerFiles) > 0 {
		owner, e := idleOwner(dir)
		if e != nil || !same(ownerFiles, keys(owner)) {
			issue = unproven
			p.counts["unverified_owner_files"] = len(ownerFiles)
		} else {
			p.counts["idle_owner_files"] = len(ownerFiles)
		}
	}
	if err = p.t3Database(root, filepath.Join(dir, "statev2.sqlite")); err != nil {
		return err
	}
	after, err := names(dir, 4096)
	if err != nil || !same(paths, after) {
		return changed
	}
	return issue
}
func (p *referenceProbe) t3Database(root, path string) error {
	return p.database(root, path, "t3_", []referenceQuery{
		{"orchestration_v2_projection_provider_threads", "provider_threads",
			t3References("orchestration_v2_projection_provider_threads")},
		{"provider_session_runtime", "resume_cursors", structuredReferences("provider_session_runtime", "resume_cursor_json", "")},
		{"orchestration_v2_events", "event_references", t3References("orchestration_v2_events")},
	})
}

var cindyStoreName = regexp.MustCompile(`^(?:cindy|xdt-maker)(?:-[a-zA-Z0-9_-]{1,128})?\.db(?:\.bak\.[a-zA-Z0-9_.-]+)?$`)
var digestName = regexp.MustCompile("^[0-9a-f]{64}$")

func sqliteMemberRole(name string) (base, role string) {
	for _, suffix := range []string{"wal", "shm", "journal"} {
		if base, ok := strings.CutSuffix(name, "-"+suffix); ok {
			return base, suffix
		}
	}
	return name, "database"
}

func (p *referenceProbe) cindy(root string) error {
	p.cindyIndex = cindyHistory{locations: map[cindyThread]cindyLocation{}}
	paths, err := names(root, 4096)
	if err != nil {
		return err
	}
	var issue error
	entries := map[string]string{}
	for _, path := range paths {
		key := strings.ToLower(filepath.Base(path))
		if entries[key] != "" {
			return unproven
		}
		entries[key] = path
	}
	for _, path := range paths {
		name := strings.ToLower(filepath.Base(path))
		base, role := sqliteMemberRole(name)
		if db, ok := strings.CutSuffix(name, migrationSuffix); ok && cindyStoreName.MatchString(db) {
			if _, err := migrationEvidence(path); err != nil || entries[db] == "" {
				issue = unproven
			} else {
				p.counts["migration_manifests"]++
			}
			continue
		}
		if !cindyStoreName.MatchString(base) {
			if (strings.HasPrefix(name, "cindy") || strings.HasPrefix(name, "xdt-maker")) && strings.Contains(name, ".db") {
				p.counts["unrecognized_database_names"]++
				issue = unproven
			}
			continue
		}
		if role != "database" {
			p.counts["sidecars"]++
			if entries[base] == "" || role == "journal" || role == "shm" && entries[base+"-wal"] == "" {
				p.counts["unpaired_or_journal"]++
				issue = unproven
			}
			continue
		}
		prefix := ""
		if strings.Contains(name, ".bak.") {
			prefix = "backup_"
		}
		p.counts[prefix+"databases"]++
		if p.counts["databases"]+p.counts["backup_databases"] > 64 {
			return unproven
		}
		if err = p.database(root, path, prefix, []referenceQuery{
			{"messages", prefix + "switches", structuredReferences("messages", "content", "t.role='agent_switch' AND ")},
		}); err != nil {
			issue = err
		}
	}
	if p.counts["databases"] == 0 {
		issue = unproven
	}
	if err = p.locations(filepath.Join(root, "codex-accounts")); err != nil {
		issue = err
	}
	if err = p.cindyIndex.reconcile(root, p); err != nil {
		issue = err
	}
	after, err := names(root, 4096)
	if err != nil || !same(paths, after) {
		return changed
	}
	return issue
}

func (p *referenceProbe) locations(root string) error {
	if _, err := observed(root, "dir"); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	owners, err := names(root, 256)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		if !digestName.MatchString(filepath.Base(owner)) {
			return unproven
		}
		p.counts["owner_namespaces"]++
		dir := filepath.Join(owner, "thread-index", "locations")
		if _, err := observed(dir, "dir"); errors.Is(err, os.ErrNotExist) {
			continue
		}
		paths, err := names(dir, rowLimit)
		if err != nil {
			return err
		}
		before, err := profileMembers(dir, paths)
		if err != nil {
			return err
		}
		for _, path := range paths {
			id, ok := strings.CutSuffix(filepath.Base(path), ".json")
			if !ok || !IsThreadID(id) || p.counts["locations"] >= rowLimit {
				return unproven
			}
			entry, err := p.referenceObject(path, 64<<10)
			if err != nil || entry["threadId"] != id || hostfs.Local(str(entry["path"])) == "" {
				return unproven
			}
			p.match("location_id", id)
			p.match("location_path", str(entry["path"]))
			p.cindyIndex.locations[cindyThread{filepath.Base(owner), id}] = p.locationHomes(entry)
			for field := range entry {
				if field != "threadId" && field != "path" && field != "sqliteHome" {
					return unproven
				}
			}
			p.counts["locations"]++
		}
		after, err := names(dir, rowLimit)
		if err != nil || !same(paths, after) {
			return changed
		}
		current, err := profileMembers(dir, after)
		if err != nil || !same(before, current) {
			return changed
		}
	}
	after, err := names(root, 256)
	if err != nil || !same(owners, after) {
		return changed
	}
	return nil
}

// A location can split the rollout and SQLite row between two physical
// homes. Their relationship to this inventory is observational only. Always
// retain an ID hit, even when both directories appear to be separate.
func (p *referenceProbe) locationHomes(entry doc) cindyLocation {
	var history string
	for dir := filepath.Dir(str(entry["path"])); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "sessions" || filepath.Base(dir) == "archived_sessions" {
			history = filepath.Dir(dir)
			break
		}
	}
	db := history
	if raw, present := entry["sqliteHome"]; present {
		p.counts["explicit_sqlite_homes"]++
		db = hostfs.Local(str(raw))
	}
	if history == "" || db == "" || p.nativeHome.File == "" {
		p.counts["unverified_locations"]++
		return cindyLocation{}
	}
	a, ea := hostfs.DirectoryIdentity(history)
	b, eb := hostfs.DirectoryIdentity(db)
	touchesSelected := a.SameObject(p.nativeHome) || b.SameObject(p.nativeHome)
	if touchesSelected {
		p.counts["locations_touching_selected_home"]++
	}
	if ea != nil || eb != nil || history == db && !a.SameObject(b) {
		p.counts["unverified_locations"]++
		return cindyLocation{}
	}
	if !a.SameObject(b) {
		p.counts["split_locations"]++
	}
	if !touchesSelected {
		p.counts["locations_outside_selected_home"]++
	}
	return cindyLocation{a, b, str(entry["path"])}
}

func (p *referenceProbe) referenceObject(path string, max int64) (doc, error) {
	proof, raw, err := fileImage(path, max)
	if err != nil {
		return nil, err
	}
	value, err := hostfs.DecodeJSON(raw)
	obj, ok := value.(doc)
	if err != nil || !ok {
		return nil, unproven
	}
	if p.inspected != nil {
		p.inspected.track("locations", path, hash(proof))
	}
	return obj, nil
}

// WebStorage holds quota and bucket metadata independently of IndexedDB.
// Only report counts. Unknown bucket directories and sidecars remain blocked.
func (p *referenceProbe) quota(root string, entries []string) error {
	if len(entries) == 0 {
		return nil
	}
	for _, path := range entries {
		switch filepath.Base(path) {
		case "QuotaManager", "QuotaManager-journal", "QuotaManager-wal", "QuotaManager-shm":
			p.counts["quota_files"]++
		default:
			p.counts["unknown_webstorage_entries"]++
		}
	}
	if p.counts["unknown_webstorage_entries"] != 0 {
		return unproven
	}
	return p.inspectSQLite(root, filepath.Join(root, "QuotaManager"), func(ctx context.Context, tx *sql.Tx) error {
		p.counts["quota_snapshots"]++
		ok, err := plainTable(ctx, tx, "buckets")
		if err != nil || !ok {
			return unproven
		}
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM buckets").Scan(&n); err != nil {
			return err
		}
		p.counts["quota_buckets"] = n
		return nil
	})
}
