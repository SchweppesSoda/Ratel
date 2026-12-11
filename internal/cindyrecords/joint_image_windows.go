package cindyrecords

import (
	"context"
	"database/sql"
	"os"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

// The ordinary controller accepts plain tables. The packaged schema also
// has triggers, FTS5 indexes and vec0. Qualify their SQL before enabling
// triggers on the private replica. Only the logical message FTS rows are
// expected to change, never vectors or the separate hook index.
func jointTables(ctx context.Context, db controllerDB) (controllerTables, error) {
	t := controllerTables{byName: map[string]bool{}}
	defs := [][]string{}
	e := queryCindy(ctx, db, "SELECT type,name,tbl_name,coalesce(sql,'') AS definition FROM sqlite_schema WHERE name NOT LIKE 'sqlite_stat%' ORDER BY type,name,tbl_name,definition", nil, func(r doc, _ []string) error {
		name := str(r["name"])
		defs = append(defs, []string{str(r["type"]), name, str(r["tbl_name"]), str(r["definition"])})
		if r["type"] == "table" && name != "chat_messages_vec_v1" && name != "hook_group_messages_fts" && (!strings.HasPrefix(name, "messages_fts_") || name == "messages_fts_rows") {
			t.byName[name] = true
			t.names = append(t.names, name)
		}
		return nil
	})
	if e != nil {
		return t, e
	}
	t.schemaSHA, e = cindyHash(defs)
	if e != nil {
		return t, e
	}
	// Pin all SQL, including cascades, virtual indexes and trigger bodies,
	// before allowing trusted_schema on the private connection.
	switch t.schemaSHA {
	case "d721f9bb365956a5cdbf02e573d144171808e9ba632b291dbdb3f87ab3e21e69": // through 0176
	case "177a2ed9a1b1b344cfd1f0a24e9ec1cb51985e7e1c1109becd0c95f3b60df1e6": // 0177, review-start receipts
	default:
		return inspectControllerSchema(ctx, db)
	}
	t.packaged = true
	return t, nil
}

func jointImage(n namespace, sid, nativeID string, after bool, backend string) (controllerImage, error) {
	var img controllerImage
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(n.db + suffix); !os.IsNotExist(e) {
			return img, bad("cindy_joint_live_sqlite_companion")
		}
	}
	dbID, profileID, e := controllerIDs(n.db, n.root)
	if e != nil {
		return img, e
	}
	e = agy.ReadReplica(n.db, func(ctx context.Context, db *sql.DB) error {
		var seq int
		var alias, path string
		if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &alias, &path); err != nil || alias != "main" {
			return bad("cindy_joint_replica_unavailable")
		}
		original, err := readDatabaseImage(path, true)
		if err != nil {
			return err
		}
		img.old = original
		tables, err := jointTables(ctx, db)
		if err != nil {
			return err
		}
		if tables.packaged {
			if _, err = db.ExecContext(ctx, "PRAGMA trusted_schema=ON"); err != nil {
				return err
			}
		}
		if _, err = db.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = quietSQLite(ctx, tx); err != nil {
			return err
		}
		state := func(absent bool) (controllerSnapshot, error) {
			return sessionState(ctx, tx, tables, n.db, n.root, sid, dbID, profileID, absent, nativeID, backend)
		}
		before, err := state(after)
		if err != nil {
			return err
		}
		img.witness = before.witness
		if after {
			if before.present {
				return bad("cindy_joint_session_remains")
			}
			return nil
		}
		if err = deleteControllerRows(ctx, tx, tables, sid); err != nil {
			return err
		}
		remaining, err := state(true)
		if err != nil {
			return err
		}
		if remaining.present || remaining.witness["original_rows_sha256"] != img.witness["expected_rows_sha256"] {
			return bad("cindy_joint_unselected_rows_would_change")
		}
		if tables.packaged {
			if _, err = tx.ExecContext(ctx, "INSERT INTO messages_fts(messages_fts) VALUES('integrity-check')"); err != nil {
				return err
			}
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		// A closed WAL-mode database can have an empty checkpointed WAL.
		// Fold the replica's commit into its main file before enlisting it.
		if original[18] == 2 {
			var busy, log, done int
			if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil || busy != 0 || log != done {
				return bad("cindy_joint_incomplete_replica_checkpoint")
			}
		}
		img.new, err = readDatabaseImage(path, true)
		if err != nil {
			return err
		}
		if sum(img.new) == sum(img.old) {
			return bad("cindy_joint_unchanged_image")
		}
		return nil
	})
	return img, e
}
