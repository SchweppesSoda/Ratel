package t3schema

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"
)

// ProjectHistory qualifies only the project baseline emitted by ApplicationEventSource.
// This does not qualify binding, import or any T3 write. Check the entire schema and
// migration ledger before interpreting a single projection or event.
func ProjectHistory(ctx context.Context, tx *sql.Tx) error {
	digest, err := digestDDL(ctx, tx)
	if err != nil {
		return err
	}
	var expected string
	switch digest {
	case "60d98ec31c46a650216793f14555fc07c39defccc130f263e37b734baaff84f0":
		expected = "eab985d6852bc6a5ee45b393546b46e50b38de5fc49689586f2b7f0ae2b1651e"
	case "a93f3d8e197e96b37b348e7452db5991d3702a6cb6ac2b09836f0f35abdba468", projectDDL5258:
		// The historical search triggers differ. No thread index is used
		// to infer absence. Check every logical store and the earlier ledger.
		expected = "077809683ce79406d28c3161544413fd38839e8c59a0f6444aac5223c6e6647b"
	default:
		return unverified
	}
	var ledger, check string
	if err = tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&check); err != nil || check != "ok" {
		return unverified
	}
	if err = tx.QueryRowContext(ctx, `SELECT group_concat(migration_id||':'||name||char(10),''
 ORDER BY migration_id) FROM effect_sql_migrations HAVING count(*)<=120 AND max(length(name))<=128`).Scan(&ledger); err != nil ||
		fmt.Sprintf("%x", sha256.Sum256([]byte(ledger))) != expected {
		return unverified
	}
	if err = emptyNonProjectStores(ctx, tx, false); err != nil {
		return err
	}
	return projectBaselines(ctx, tx)
}

// CompactedProjectStore requires the upgraded search schema and its actual
// ledger. No thread, import, peer, job or provider state may be present.
func CompactedProjectStore(ctx context.Context, tx *sql.Tx) error {
	digest, err := digestDDL(ctx, tx)
	if err != nil || digest != projectDDL5258 {
		return unverified
	}
	var ledger string
	if err = tx.QueryRowContext(ctx, "SELECT group_concat(migration_id||':'||name||char(10),'' ORDER BY migration_id) FROM effect_sql_migrations HAVING count(*)=120 AND max(length(name))<=128").Scan(&ledger); err != nil || fmt.Sprintf("%x", sha256.Sum256([]byte(ledger))) != "eab985d6852bc6a5ee45b393546b46e50b38de5fc49689586f2b7f0ae2b1651e" {
		return unverified
	}
	return emptyNonProjectStores(ctx, tx, true)
}

func emptyNonProjectStores(ctx context.Context, tx *sql.Tx, receipts bool) error {
	// Require absence across all other data stores, including legacy imports,
	// workflows and the logical FTS index. No payload from those stores is read.
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_list WHERE schema='main'
 AND type IN ('table','virtual') AND name NOT GLOB 'sqlite_*'
 AND name NOT IN ('effect_sql_migrations','projection_projects','orchestration_events',
 'auth_sessions','auth_pairing_links','auth_connect_devices','orchestration_v2_projection_metadata')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		if receipts && name == "orchestration_command_receipts" {
			continue
		}
		tables = append(tables, `SELECT 1 FROM "`+name+`"`)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var occupied bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS("+strings.Join(tables, " UNION ALL ")+")").Scan(&occupied); err != nil || occupied {
		return unverified
	}
	return nil
}

func projectBaselines(ctx context.Context, tx *sql.Tx) error {
	var projects int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM projection_projects").Scan(&projects); err != nil || projects < 1 || projects > 4096 {
		return unverified
	}
	// A project ID or display title may spell a native UUID. Only accept an
	// exact one-to-one baseline with no executable scripts or runtime settings.
	var verified int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM orchestration_events e
 JOIN projection_projects p ON p.project_id=e.stream_id
 WHERE e.aggregate_kind='project' AND e.event_type='project.created'
 AND e.application_event_version=2 AND e.actor_kind='server' AND e.stream_version=0
 AND e.command_id IS NULL AND e.causation_event_id IS NULL AND e.correlation_id IS NULL
 AND e.event_id='migration:39:project:'||p.project_id||':baseline'
 AND e.metadata_json='{"applicationEventVersion":2,"migration":39}'
 AND p.deleted_at IS NULL AND p.default_model_selection_json IS NULL AND p.scripts_json='[]'
 AND p.tracked_folders_json='[]' AND p.project_icon_json IS NULL AND p.favicon_path IS NULL
 AND p.default_thread_env_mode IS NULL AND p.auto_pull=0
 AND typeof(e.payload_json)='text' AND length(CAST(e.payload_json AS BLOB))<=65536 AND json_valid(e.payload_json)
 AND (SELECT count(*)=7 AND count(DISTINCT key)=7 AND count(*) FILTER (WHERE
    (key IN ('projectId','title','workspaceRoot','createdAt','updatedAt') AND type='text' AND length(value)>0)
    OR (key='scripts' AND type='array' AND value='[]')
    OR (key='defaultModelSelection' AND type='null'))=7 FROM json_each(e.payload_json))
 AND json_extract(e.payload_json,'$.projectId')=p.project_id
 AND json_extract(e.payload_json,'$.title')=p.title
 AND json_extract(e.payload_json,'$.workspaceRoot')=p.workspace_root
 AND json_extract(e.payload_json,'$.createdAt')=p.created_at
 AND json_extract(e.payload_json,'$.updatedAt')=p.updated_at AND p.updated_at=e.occurred_at
 AND (SELECT count(*) FROM orchestration_events)=?`, projects).Scan(&verified)
	if err != nil || verified != projects {
		return unverified
	}
	return nil
}
