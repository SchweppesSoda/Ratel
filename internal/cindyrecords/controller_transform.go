package cindyrecords

import (
	"context"
	"database/sql"
	"io"
	"os"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

type controllerImage struct {
	old, new []byte
	witness  doc
	backups  map[string]controllerImage
}

func readControllerImage(path string) ([]byte, error) {
	return readDatabaseImage(path, false)
}

func readDatabaseImage(path string, allowCheckpointedWAL bool) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	const maxImage = 128 << 20
	data, e := io.ReadAll(io.LimitReader(f, maxImage+1))
	if e != nil || len(data) > maxImage || len(data) < 100 || string(data[:16]) != "SQLite format 3\x00" {
		return nil, bad("cindy_controller_database_image_unqualified")
	}
	// An external WAL, shared-memory file or rollback journal needs its own
	// physical ownership and commit protocol. Only a standalone image is used.
	if (data[18] != 1 || data[19] != 1) && !(allowCheckpointedWAL && data[18] == 2 && data[19] == 2) {
		return nil, bad("cindy_controller_wal_or_journal_unqualified")
	}
	return data, nil
}
func quietSQLite(ctx context.Context, db controllerDB) error {
	var message string
	if e := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&message); e != nil || message != "ok" {
		return bad("cindy_controller_database_integrity_unverified")
	}
	rows, e := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return e
	}
	defer rows.Close()
	if rows.Next() {
		return bad("cindy_controller_database_foreign_key_unverified")
	}
	return rows.Err()
}
func deleteControllerRows(ctx context.Context, tx *sql.Tx, t controllerTables, sid string) error {
	// All predicates use frozen names. Both the SQLite foreign-key check
	// and the retained full-row digests run before the private commit.
	for _, table := range []string{"messages_fts", "messages_fts_rows", "embedding_jobs", "media_refs", "ghost_cards", "skill_usage_exposures", "skill_usage_sources", "messages", "sessions"} {
		if !t.byName[table] {
			continue
		}
		predicate := sessionDirect[table] + "=?"
		switch table {
		case "messages_fts_rows":
			predicate = "message_id IN (SELECT id FROM messages WHERE session_id=?)"
		case "embedding_jobs":
			predicate = "source_id IN (SELECT id FROM messages WHERE session_id=?)"
		case "sessions":
			predicate = "id=?"
		}
		r, e := tx.ExecContext(ctx, "DELETE FROM "+quoteCol(table)+" WHERE "+predicate, sid)
		if e != nil {
			return bad("cindy_controller_delete_projection_unqualified")
		}
		if table == "sessions" {
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return bad("cindy_controller_delete_row_count_changed")
			}
		}
	}
	return quietSQLite(ctx, tx)
}
func transformController(f cindyFrozen, expected doc) (controllerImage, error) {
	var result controllerImage
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(f.database + suffix); !os.IsNotExist(e) {
			return result, bad("cindy_controller_wal_or_journal_unqualified")
		}
	}
	dbid, pid, e := controllerIDs(f.database, f.profile)
	if e != nil || dbid != f.proof["database_id"] || pid != f.proof["profile_id"] {
		return result, bad("cindy_controller_database_or_profile_changed")
	}
	e = agy.ReadReplica(f.database, func(ctx context.Context, db *sql.DB) error {
		var seq int
		var alias, path string
		if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &alias, &path); err != nil || alias != "main" {
			return bad("cindy_controller_replica_path_unqualified")
		}
		var er error
		result.old, er = readControllerImage(path)
		if er != nil {
			return er
		}
		if _, er = db.ExecContext(ctx, "PRAGMA foreign_keys=ON"); er != nil {
			return er
		}
		tx, er := db.BeginTx(ctx, nil)
		if er != nil {
			return er
		}
		defer tx.Rollback()
		if er = quietSQLite(ctx, tx); er != nil {
			return er
		}
		original, er := controllerState(ctx, tx, f.database, f.profile, f.id, dbid, pid, false)
		if er != nil {
			return er
		}
		original.witness["original_file_sha256"] = sum(result.old)
		if !sameCindy(original.evidence, f.evidence) || !sameCindy(original.witness, expected) {
			return bad("cindy_controller_frozen_rows_changed")
		}
		tables, er := inspectControllerSchema(ctx, tx)
		if er != nil {
			return er
		}
		if er = deleteControllerRows(ctx, tx, tables, f.id); er != nil {
			return er
		}
		after, er := controllerState(ctx, tx, f.database, f.profile, f.id, dbid, pid, true)
		if er != nil {
			return er
		}
		if after.present || after.witness["original_rows_sha256"] != expected["expected_rows_sha256"] || after.witness["schema_sha256"] != expected["schema_sha256"] {
			return bad("cindy_controller_delete_would_change_other_rows")
		}
		if er = tx.Commit(); er != nil {
			return er
		}
		result.new, er = readControllerImage(path)
		if er != nil {
			return er
		}
		if sum(result.old) == sum(result.new) {
			return bad("cindy_controller_delete_image_unchanged")
		}
		result.witness = original.witness
		return nil
	})
	return result, e
}
func oldControllerWriteScope(ev doc) bool {
	// A Python v1 approval signs message IDs and counts. It carries no digest
	// for the contents or keys of several other session-owned tables.
	for _, key := range strings.Fields("expected_message_count expected_fts_count expected_embedding_count expected_vector_count expected_media_ref_count expected_skill_source_count expected_skill_exposure_count expected_ghost_card_count") {
		if !sameCindy(ev[key], 0) {
			return false
		}
	}
	return ev["auto_review_row_fingerprint"] == ""
}
