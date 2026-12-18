package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

func missingT3Workspace(root string) error {
	if root == "" || hostfs.Local(root) != root || root == filepath.Dir(root) {
		return errors.New("t3code_invalid_workspace_root")
	}
	if _, err := hostfs.DirectoryIdentity(filepath.Dir(root)); err != nil {
		return err
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		return errors.New("t3code_workspace_present_or_unavailable")
	}
	return nil
}

func staleT3Project(ctx context.Context, tx *sql.Tx, ids []string, proof doc) ([]t3Change, error) {
	if len(ids) != 1 || !native.IsThreadID(ids[0]) {
		return nil, errors.New("t3code_exact_project_id_required")
	}
	if err := t3schema.CompactedProjectStore(ctx, tx); err != nil {
		return nil, err
	}
	return compactedProjectChanges(ctx, tx, ids[0], proof)
}

// The surviving stream is a project metadata update. Its create event
// was pruned, but both accepted receipts and the prune marker survive.
// A projection alone cannot authorize deleting a different stream.
func compactedProjectChanges(ctx context.Context, tx *sql.Tx, id string, proof doc) ([]t3Change, error) {
	var root string
	err := tx.QueryRowContext(ctx, `SELECT p.workspace_root FROM projection_projects p
 JOIN orchestration_events e ON e.stream_id=p.project_id
 JOIN orchestration_command_receipts r ON r.aggregate_id=p.project_id AND r.command_id=e.command_id AND r.result_sequence=e.sequence
 JOIN orchestration_command_receipts c ON c.aggregate_id=p.project_id AND c.command_type='project.create'
 WHERE p.project_id=? AND p.deleted_at IS NULL AND p.scripts_json='[]' AND p.tracked_folders_json='[]'
 AND p.favicon_path IS NULL AND p.project_icon_json IS NULL
 AND e.aggregate_kind='project' AND e.event_type='project.meta-updated' AND e.stream_version=1
 AND e.application_event_version=2 AND e.actor_kind='client' AND json_valid(e.payload_json)
 AND json_extract(e.payload_json,'$.projectId')=p.project_id
 AND json_extract(e.payload_json,'$.workspaceRoot')=p.workspace_root
 AND json_extract(e.payload_json,'$.updatedAt')=p.updated_at
 AND (SELECT count(*) FROM json_each(e.payload_json))=4
 AND json_extract(e.payload_json,'$.title')=p.title
 AND r.command_type='project.meta.update' AND c.result_sequence<e.sequence
 AND r.aggregate_kind='project' AND c.aggregate_kind='project' AND r.status='accepted' AND c.status='accepted'
 AND r.error IS NULL AND c.error IS NULL
 AND c.result_sequence<=(SELECT last_sequence FROM orchestration_v2_projection_metadata WHERE projection_name='event-log-pruned-through')
 AND NOT EXISTS(SELECT 1 FROM orchestration_events WHERE sequence=c.result_sequence OR command_id=c.command_id)
 AND (SELECT count(*) FROM orchestration_events WHERE stream_id=p.project_id)=1
 AND (SELECT count(*) FROM orchestration_command_receipts WHERE aggregate_id=p.project_id)=2
 AND NOT EXISTS(SELECT 1 FROM orchestration_events WHERE aggregate_kind IS NOT 'project' OR event_type NOT IN ('project.created','project.meta-updated')
 OR json_extract(payload_json,'$.projectId') IS NOT stream_id)
 AND NOT EXISTS(SELECT 1 FROM orchestration_command_receipts WHERE aggregate_kind IS NOT 'project' OR status IS NOT 'accepted')`, id).Scan(&root)
	if err != nil {
		return nil, errors.New("t3code_compacted_project_unverified")
	}
	if err = missingT3Workspace(root); err != nil {
		return nil, err
	}
	if err = query(ctx, tx, "SELECT workspace_root FROM projection_projects WHERE project_id<>?", func(row doc) error {
		path := hostfs.Local(text(row["workspace_root"]))
		if path == "" || strings.EqualFold(path, root) {
			return errors.New("t3code_project_path_ambiguous")
		}
		return nil
	}, id); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "CREATE TEMP TABLE ratel_selected(id TEXT PRIMARY KEY NOT NULL)"); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO temp.ratel_selected VALUES(?)", id); err != nil {
		return nil, err
	}
	proof["workspace_root"] = root
	return []t3Change{{"orchestration_events", "stream_id" + t3Selected, 1}, {t3Receipts, "aggregate_id" + t3Selected, 2}, {"projection_projects", "project_id" + t3Selected, 1}}, nil
}
