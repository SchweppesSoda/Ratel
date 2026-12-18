package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// The published 2.0.2 and 2.5.1 migration journals share these columns. Identify
// the columns used for metadata, allowing unrelated runtime tables to coexist.
// Generated columns, views and virtual tables cannot stand in for stored data.
func officeCurrentSchema(ctx context.Context, tx *sql.Tx) error {
	return officeStoredColumns(ctx, tx, map[string]string{
		"projects":            "id path",
		"chats":               "id project_id created_at updated_at archived_at deleted_at worktree_path identity_key session_namespace",
		"sub_chats":           "id chat_id session_id mode created_at updated_at stream_id",
		"messages":            "chat_id sub_chat_id",
		"rc_session_mappings": "chat_id sub_chat_id",
		"task_run_logs":       "chat_id sub_chat_id",
		"nudge_logs":          "sub_chat_id",
		"agent_turn_inputs":   "chat_id sub_chat_id",
		"session_event_log":   "session_id event_stream_id",
		"identity_claim_jobs": "job_id state",
	})
}

func officeStoredColumns(ctx context.Context, tx *sql.Tx, fields map[string]string) error {
	for _, table := range sorted(fields) {
		var kind string
		err := tx.QueryRowContext(ctx, "SELECT type FROM pragma_table_list WHERE schema='main' AND name=?", table).Scan(&kind)
		if err != nil || kind != "table" {
			return errors.New("office_schema_unverified")
		}
		have := map[string]bool{}
		if err = query(ctx, tx, "SELECT name FROM pragma_table_xinfo(?) WHERE hidden=0", func(m doc) error {
			have[text(m["name"])] = true
			return nil
		}, table); err != nil {
			return err
		}
		for _, column := range strings.Fields(fields[table]) {
			if !have[column] {
				return errors.New("office_schema_unverified")
			}
		}
	}
	return nil
}

// An installation may have both selective and identity databases. Each is
// inventoried as a physical source. The active account is a separate fact.
func officeSourceSet(root string) (doc, error) {
	set := doc{}
	for _, rel := range []string{"data/agents.db", "data/agents.identity-v2.db", "data/.local-identity-format.json", "identity-isolation.flag", "identity-claim/v1", "identity-transition/v2"} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		v := hostfs.NewProbe().Inspect(path, "Office identity source", "")
		if v.Status == "missing" {
			continue
		}
		if v.Info == nil {
			return nil, errors.New("office_identity_source_unverified")
		}
		kind := "file"
		if rel == "identity-claim/v1" || rel == "identity-transition/v2" {
			kind = "dir"
		}
		id, ok := fileIdentity(path, kind)
		if !ok {
			return nil, errors.New("office_identity_source_unverified")
		}
		set[rel] = id
	}
	return set, nil
}
