package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

const buddySession = "delete_workbuddy_session"
const buddyPin = "remove_workbuddy_ui_reference"

type buddyImage struct {
	proof doc
	data  []byte
}

// The launcher merges sessions and usage by ID alone. Interruptions have no
// ownership column. Model changes DO have one and cascade on session DELETE.
// Remove and count them first, after checking every owner against its session.
func buddyChanges(s *buddyData, ids []string) ([]t3Change, error) {
	var usage, switches, interruptions int64
	for _, id := range ids {
		r := s.sessions[id]
		if !buddyUUID.MatchString(id) || r == nil || r.row == nil || r.codes["workbuddy_model_switch_owner_unverified"] {
			return nil, errors.New("workbuddy_relation_owner_changed")
		}
		if r.usage != nil {
			usage++
		}
		switches += r.modelSwitches
		interruptions += r.interruptions
	}
	// Only validated canonical UUIDs enter this fixed predicate.
	match := " IN ('" + strings.Join(ids, "','") + "')"
	var changes []t3Change
	if s.layout.modelSwitches {
		changes = append(changes, t3Change{"session_model_switch_events", "session_id" + match, switches})
	}
	if s.layout.display != "" {
		changes = append(changes, t3Change{"session_turn_interruptions", "session_id" + match, interruptions})
	}
	return append(changes, t3Change{"session_usage", "session_id" + match, usage}, t3Change{"sessions", "id" + match, int64(len(ids))}), nil
}

func buddyIntegrity(ctx context.Context, tx *sql.Tx) error {
	var result string
	if err := tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil || result != "ok" {
		return errors.New("workbuddy_database_integrity_unverified")
	}
	return query(ctx, tx, "PRAGMA foreign_key_check", func(doc) error {
		return errors.New("workbuddy_foreign_key_violation")
	})
}

func buddyTransform(ctx context.Context, db *sql.DB, s *buddyData, ids []string) (buddyImage, error) {
	var im buddyImage
	var seq int
	var name, path string
	if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path); err != nil ||
		name != "main" || path == "" || strings.EqualFold(path, filepath.Join(s.root, "workbuddy.db")) {
		return im, errors.New("workbuddy_replica_path_unverified")
	}
	// Only the disposable private image can skip the extra SQLite flushes.
	// The original files and both receipts are synced by the NTFS writer.
	if _, err := db.ExecContext(ctx, "PRAGMA synchronous=OFF; PRAGMA foreign_keys=ON; PRAGMA secure_delete=ON"); err != nil {
		return im, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return im, err
	}
	defer tx.Rollback()
	if err = s.readSQL(ctx, tx); err != nil {
		return im, err
	}
	if err = buddyIntegrity(ctx, tx); err != nil {
		return im, err
	}
	tables := map[string]string{}
	if err = query(ctx, tx, "SELECT name,sql FROM sqlite_schema WHERE type='table'", func(m doc) error {
		tables[text(m["name"])] = text(m["sql"])
		return nil
	}); err != nil {
		return im, err
	}
	var changes []t3Change
	if len(ids) > 0 {
		changes, err = buddyChanges(s, ids)
		if err != nil {
			return im, err
		}
	}
	keep, err := t3Retained(ctx, tx, tables, changes, false)
	if err != nil {
		return im, err
	}
	affected := doc{}
	im.proof = doc{"affected_rows": affected, "retained_rows_sha256": keep}
	if len(changes) == 0 {
		return im, nil
	}
	for _, change := range changes {
		res, err := tx.ExecContext(ctx, "DELETE FROM "+sqlName(change.table)+" WHERE "+change.predicate)
		if err != nil {
			return im, err
		}
		n, err := res.RowsAffected()
		if err != nil || n != change.count {
			return im, errors.New("workbuddy_affected_counts_changed")
		}
		affected[change.table] = n
	}
	if err = tx.Commit(); err != nil {
		return im, err
	}
	var busy, log, done int
	if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil || busy != 0 || log != done {
		return im, errors.New("workbuddy_replica_checkpoint_failed")
	}
	check, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return im, err
	}
	defer check.Rollback()
	if err = buddyIntegrity(ctx, check); err != nil {
		return im, err
	}
	after, err := t3Retained(ctx, check, tables, nil, false)
	if err != nil || after != keep {
		return im, errors.New("workbuddy_retained_rows_changed")
	}
	im.data, err = ordinaryBytes(path, 512<<20)
	return im, err
}

// SQLite only receives an ACL-private copy. Zeroing the original WAL and
// SHM, when present, is staged with the replacement bytes on the original ID.
func buddyReadStore(root string, ids []string) (*buddyData, buddyImage, error) {
	s := &buddyData{root: root, sessions: map[string]*buddyRecord{}, deps: map[string]bool{}, synced: map[string]bool{}, files: newBuddyFiles()}
	src := filepath.Join(root, "workbuddy.db")
	var im buddyImage
	if err := s.files.checkDB(src); err != nil {
		return nil, im, err
	}
	err := agy.ReadReplica(src, func(ctx context.Context, db *sql.DB) error {
		var err error
		im, err = buddyTransform(ctx, db, s, ids)
		return err
	})
	if err == nil {
		err = s.readFiles()
	}
	if err == nil {
		err = s.files.check()
	}
	return s, im, err
}
