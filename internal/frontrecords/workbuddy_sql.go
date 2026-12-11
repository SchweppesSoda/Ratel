package frontrecords

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"hash"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/native"
)

// The frozen 5.6.2 database has 34 schema objects, including ordinary and
// automatic indices, and ten ordinary tables. It has no FTS virtual table.
const buddyDDL = "253903289f31716dca40dc17e4666ae1e6f6e713b5a7d4bb15d5453d9b896729"
const buddyColumns = "80014ceae59fc3e8af39ab58d562bd334723cb77d44988dbde66e36dcb46a0cf"

var buddyUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var buddyTables = strings.Fields("__workbuddy_drizzle_migrations automation_delivery_outbox automation_runs automation_runtime_state automations buddy_snapshots migration_meta session_usage sessions workspaces")
var buddySessionFields = strings.Fields("id cwd user_id status created_at updated_at last_activity_at deleted_at is_playground source_mode is_background_automation mode project_id transport conversation_origin visibility group_id agent_dirty agent_dirty_at agent_last_synced verified_at unread buddy_snapshot_id")

func buddyHash(value any) string {
	var buf bytes.Buffer
	if json.Compact(&buf, python(value, true)) != nil {
		return ""
	}
	return sha(buf.Bytes())
}
func (s *buddyData) readSchema(ctx context.Context, tx *sql.Tx) error {
	objects := [][]any{}
	err := query(ctx, tx, "SELECT type,name,tbl_name,sql FROM sqlite_master ORDER BY type,name", func(m doc) error {
		ddl := strings.TrimRight(strings.Join(strings.Fields(text(m["sql"])), " "), ";")
		objects = append(objects, []any{m["type"], m["name"], m["tbl_name"], ddl})
		return nil
	})
	if err != nil {
		return err
	}
	if ddl := buddyHash(objects); ddl != buddyDDL {
		return s.readCurrentSchema(ctx, tx, ddl, objects)
	}
	columns := map[string][][]any{}
	for _, table := range buddyTables {
		if err = query(ctx, tx, "PRAGMA table_info("+table+")", func(m doc) error {
			columns[table] = append(columns[table], []any{m["cid"], m["name"], m["type"], m["notnull"], m["dflt_value"], m["pk"]})
			return nil
		}); err != nil {
			return err
		}
		if err = query(ctx, tx, "PRAGMA foreign_key_list("+table+")", func(doc) error { return errors.New("workbuddy_schema_unknown") }); err != nil {
			return err
		}
	}
	if buddyHash(columns) != buddyColumns {
		return errors.New("workbuddy_schema_unknown")
	}
	return nil
}
func buddyText(v any) bool {
	s, ok := v.(string)
	return ok && utf8.RuneCountInString(s) <= 4096 && !strings.ContainsRune(s, 0)
}
func (s *buddyData) validRow(m doc) bool {
	owner, isText := m["user_id"].(string)
	unknownOwner := s.layout.display != "" && isText && owner == ""
	if !buddyUUID.MatchString(text(m["id"])) || (!unknownOwner && !buddyUUID.MatchString(owner)) {
		return false
	}
	for _, field := range strings.Fields("cwd status transport source_mode mode project_id conversation_origin visibility group_id buddy_snapshot_id") {
		if m[field] == nil && !slices.Contains([]string{"cwd", "status", "transport"}, field) {
			continue
		}
		if !buddyText(m[field]) {
			return false
		}
	}
	for _, k := range strings.Fields("created_at updated_at last_activity_at deleted_at is_playground is_background_automation agent_dirty agent_dirty_at agent_last_synced verified_at unread") {
		if m[k] == nil && k != "created_at" && k != "updated_at" {
			continue
		}
		if s.currentFileClock(k, m[k]) {
			continue
		}
		n, ok := m[k].(int64)
		cloudActive := s.layout.display != "" && k == "deleted_at" && n == -1 && m["transport"] == "cloud"
		if !ok || (n < 0 && !cloudActive) || slices.Contains([]string{"is_playground", "is_background_automation", "agent_dirty", "unread"}, k) && n > 1 {
			return false
		}
	}
	return true
}

type buddyRecord struct {
	interruptions, modelSwitches int64
	relations                    hash.Hash
	spaceHistory                 doc
	spaceHistorySHA              string
	row, usage                   doc
	files, dirs, refs            []doc
	refSources                   []buddyRef
	codes                        map[string]bool
	rollbacks                    doc
}
type buddyData struct {
	layout       buddyLayout
	startupMerge doc
	root         string
	sessions     map[string]*buddyRecord
	deps, synced map[string]bool
	files        buddyFiles
}

func (s *buddyData) record(id string) *buddyRecord {
	if s.sessions[id] == nil {
		s.sessions[id] = &buddyRecord{files: []doc{}, dirs: []doc{}, refs: []doc{}, codes: map[string]bool{}, rollbacks: doc{}}
	}
	return s.sessions[id]
}
func (s *buddyData) readSQL(ctx context.Context, tx *sql.Tx) error {
	if e := s.readSchema(ctx, tx); e != nil {
		return e
	}
	if e := query(ctx, tx, "SELECT "+strings.Join(buddySessionFields, ",")+" FROM sessions ORDER BY id", func(m doc) error {
		if !s.validRow(m) {
			return errors.New("workbuddy_session_metadata_unknown")
		}
		record := s.record(text(m["id"]))
		record.row = compact(m)
		if m["user_id"] == "" {
			record.codes["workbuddy_session_owner_unverified"] = true
		}
		return nil
	}); e != nil {
		return e
	}
	if e := query(ctx, tx, "SELECT session_id,used,size,updated_at FROM session_usage ORDER BY session_id", func(m doc) error {
		id := text(m["session_id"])
		if !buddyUUID.MatchString(id) {
			return errors.New("workbuddy_usage_metadata_unknown")
		}
		for _, k := range []string{"used", "size", "updated_at"} {
			v, ok := m[k].(int64)
			if !ok || v < 0 {
				return errors.New("workbuddy_usage_metadata_unknown")
			}
		}
		s.record(id).usage = m
		return nil
	}); e != nil {
		return e
	}
	for _, q := range []string{"SELECT thread_id AS id FROM automation_runs", "SELECT running_conversation_id AS id FROM automation_runtime_state WHERE running_conversation_id IS NOT NULL", "SELECT run_id AS id FROM automation_delivery_outbox"} {
		if e := query(ctx, tx, q, func(m doc) error {
			if m["id"] != nil {
				if !buddyText(m["id"]) {
					return errors.New("workbuddy_dependency_metadata_unknown")
				}
				s.deps[text(m["id"])] = true
			}
			return nil
		}); e != nil {
			return e
		}
	}
	return s.currentRelations(ctx, tx)
}
func (s *buddyData) sync(path string) error {
	names := map[string][]string{"edge_sync_mapping": strings.Fields("session_id conversation_id msg_channel created_at"), "edge_sync_image_mapping": strings.Fields("blob_id cos_uri session_id created_at"), "edge_sync_artifact_cache": strings.Fields("file_path mtime_ms size file_hash download_url smh_path content_type expires_at uploaded_at")}
	return native.ReadOnlySQLite(s.root, path, func(ctx context.Context, tx *sql.Tx) error {
		seen := map[string]bool{}
		if e := query(ctx, tx, "SELECT type,name FROM sqlite_master ORDER BY type,name", func(row doc) error {
			name := text(row["name"])
			switch text(row["type"]) {
			case "table":
				if _, ok := names[name]; !ok {
					return errors.New("workbuddy_sync_schema_unknown")
				}
				seen[name] = true
			case "index":
			default:
				return errors.New("workbuddy_sync_schema_unknown")
			}
			return nil
		}); e != nil {
			return e
		}
		if len(seen) != len(names) {
			return errors.New("workbuddy_sync_schema_unknown")
		}
		for _, table := range sorted(names) {
			want := append([]string{}, names[table]...)
			slices.Sort(want)
			got := []string{}
			if e := query(ctx, tx, "PRAGMA table_info("+table+")", func(row doc) error { got = append(got, text(row["name"])); return nil }); e != nil {
				return e
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				return errors.New("workbuddy_sync_schema_unknown")
			}
		}
		for _, t := range []string{"edge_sync_mapping", "edge_sync_image_mapping"} {
			if e := query(ctx, tx, "SELECT session_id FROM "+t, func(m doc) error {
				sid := text(m["session_id"])
				if !buddyUUID.MatchString(sid) {
					return errors.New("workbuddy_sync_metadata_unknown")
				}
				s.synced[sid] = true
				return nil
			}); e != nil {
				return e
			}
		}
		return nil
	})
}
func (i *inventory) readBuddy(root string) {
	i.engines["workbuddy"] = true
	src := filepath.Join(root, "workbuddy.db")
	s := buddyData{root: root, sessions: map[string]*buddyRecord{}, deps: map[string]bool{}, synced: map[string]bool{}, files: newBuddyFiles()}
	e := s.files.checkDB(src)
	if e == nil {
		e = native.ReadOnlySQLite(root, src, func(ctx context.Context, tx *sql.Tx) error {
			if err := s.readSQL(ctx, tx); err != nil {
				return err
			}
			if err := s.readFiles(); err != nil {
				return err
			}
			return s.files.check()
		})
	}
	if e != nil {
		code := e.Error()
		if strings.Contains(code, "budget_exceeded") {
			code = "workbuddy_discovery_limit_exceeded"
		}
		if !strings.HasPrefix(code, "workbuddy_") {
			code = "workbuddy_inventory_unreadable"
		}
		i.issue(root, src, code, true)
		return
	}
	ids := sorted(s.sessions)
	for _, hasRow := range []bool{true, false} {
		for _, id := range ids {
			if (s.sessions[id].row != nil) == hasRow {
				i.rows = append(i.rows, s.render(id))
			}
		}
	}
}
