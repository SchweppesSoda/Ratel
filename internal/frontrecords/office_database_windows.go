package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

var errOfficeDatabase = errors.New("office_service_database_unverified")

// Each operation is rehearsed on a private replica. The final comparison
// includes every retained page, not just the absence of the selected ID.
func officeChange(ctx context.Context, tx *sql.Tx, kind string, w doc) error {
	fields := map[string]string{}
	switch kind {
	case "native":
		fields["chats"] = "id version updated_at deleted_at identity_key session_namespace"
		if e := officeCurrentSchema(ctx, tx); e != nil {
			return e
		}
	case "app":
		fields["agent_sessions"] = "id revision kind state_json"
		fields["agent_session_native_bindings"] = "session_id sub_chat_id chat_id installation_id creation_status"
		fields["app_agent_metadata"] = "app_id"
	case "content":
		fields["session_content_references"] = "reference_id session_id app_id content_id"
		fields["session_content_snapshots"] = "session_id revision references_json updated_at"
		fields["content_resources"] = "app_id id content"
	default:
		return errOfficeDatabase
	}
	if err := officeStoredColumns(ctx, tx, fields); err != nil {
		return err
	}
	// UPDATE/DELETE triggers and cascading references would introduce writes
	// outside the per-row contract. Normal messages FTS triggers are unrelated.
	for _, name := range sorted(fields) {
		var unsafe bool
		const changes = `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger' AND lower(tbl_name)=?
           UNION ALL SELECT 1 FROM sqlite_schema t,pragma_foreign_key_list(t.name) fk
           WHERE t.type='table' AND lower(fk."table")=?
             AND (fk.on_update NOT IN ('NO ACTION','RESTRICT')
               OR (fk.on_delete NOT IN ('NO ACTION','RESTRICT') AND ?='session_content_references')))`
		if err := tx.QueryRowContext(ctx, changes, name, name, name).Scan(&unsafe); err != nil || unsafe {
			return errOfficeDatabase
		}
	}
	for _, raw := range array(w["sessions"]) {
		row := obj(raw)
		var result sql.Result
		var err error
		switch kind {
		case "native":
			// NativeConversationRepository.delete performs one version CAS and
			// sets deleted_at. Both Drizzle timestamp columns use Unix seconds.
			const cas = `UPDATE OR ABORT chats SET version=coalesce(version,0)+1,updated_at=?1,deleted_at=?1
               WHERE id=?2 AND coalesce(version,0)=CAST(?3 AS INTEGER) AND deleted_at IS NULL AND session_namespace='standard'`
			result, err = tx.ExecContext(ctx, cas, w["deleted_at"], row["chat_id"], row["version"])
		case "app":
			const desk = `UPDATE OR ABORT agent_session_native_bindings SET creation_status='deleted'
                WHERE session_id=? AND chat_id=? AND sub_chat_id=? AND creation_status='accepted'
                AND EXISTS(SELECT 1 FROM agent_sessions WHERE id=agent_session_native_bindings.session_id AND kind='desk' AND revision=?)`
			result, err = tx.ExecContext(ctx, desk, row["desk_session_id"], row["chat_id"], row["sub_chat_id"], row["revision"])
		case "content":
			// The native notification and the subsequent Desk callback both
			// materialize the empty reference list. Shared content survives.
			sid := row["desk_session_id"]
			if _, err = tx.ExecContext(ctx, "DELETE FROM session_content_references WHERE session_id=?", sid); err != nil {
				return errOfficeDatabase
			}
			const materialize = `INSERT OR ABORT INTO session_content_snapshots(session_id,revision,references_json,updated_at)
                VALUES (?,1,'[]',?) ON CONFLICT(session_id) DO UPDATE SET revision=revision+1,
                references_json=excluded.references_json,updated_at=max(updated_at+1,excluded.updated_at)`
			result, err = tx.ExecContext(ctx, materialize, sid, w["content_updated_ms"])
		}
		if err != nil {
			return errOfficeDatabase
		}
		if n, e := result.RowsAffected(); e != nil || n != 1 {
			return errors.New("office_revision_or_selection_changed")
		}
	}
	return nil
}

func officeImage(ctx context.Context, db *sql.DB, kind string, w doc) ([]byte, error) {
	var seq int
	var name, path string
	if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path); err != nil || name != "main" || path == "" || strings.EqualFold(path, text(w[kind])) {
		return nil, errOfficeDatabase
	}
	// Only this disposable ACL-private replica can skip a durable SQLite
	// commit. The original image and its receipts use the file transaction.
	if _, e := db.ExecContext(ctx, "PRAGMA foreign_keys=ON; PRAGMA synchronous=OFF"); e != nil {
		return nil, errOfficeDatabase
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = t3Integrity(ctx, tx); err != nil {
		return nil, errOfficeDatabase
	}
	if err = officeChange(ctx, tx, kind, w); err != nil {
		return nil, err
	}
	if err = t3Integrity(ctx, tx); err != nil {
		return nil, errOfficeDatabase
	}
	if err = tx.Commit(); err != nil {
		return nil, errOfficeDatabase
	}
	var busy, pages, flushed int
	if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &pages, &flushed); err != nil || busy != 0 || pages != flushed {
		return nil, errOfficeDatabase
	}
	return ordinaryBytes(path, 512<<20)
}

func officeImages(w doc, first, last int) (map[int]map[string][]byte, error) {
	result := map[int]map[string][]byte{}
	for i := first; i <= last; i++ {
		result[i] = map[string][]byte{}
	}
	for _, kind := range []string{"native", "app", "content"} {
		path := text(w[kind])
		if kind == "app" && last < 2 || kind == "native" && first > 1 {
			continue
		}
		err := agy.ReadReplica(path, func(ctx context.Context, db *sql.DB) error {
			for i := first; i <= last; i++ {
				if kind != "content" && kind != officeRoles[i] {
					continue
				}
				data, e := officeImage(ctx, db, kind, w)
				if e != nil {
					return fmt.Errorf("office_%s_replica: %w", kind, e)
				}
				result[i][path] = data
				for _, suffix := range []string{"-wal", "-shm"} {
					if obj(w["objects"])[path+suffix] != nil {
						result[i][path+suffix] = nil
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func officeImageHashes(images map[string][]byte) doc {
	proof := doc{}
	for path, b := range images {
		proof[path] = doc{"sha256": sha(b), "bytes": len(b)}
	}
	return proof
}
