package orcarecords

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

// Fingerprint every table, index and trigger, including generated columns.
// The Windows 1.4.304 writer adds connector acknowledgement columns and
// indexes to domain v2. Both generations use the same session ownership.
const (
	orcaDomain302  = "0ba90675997d5242c5576a3109c69cf00ecb0cb2a008c4755143e16f96e1af48"
	orcaDomain304  = "a1c2d47e28a620a82d99d2bcc059c8732c83e861751dce8b686fe2f588a99e1d"
	orcaFixtureSQL = "663d2f75c2ba65cbc3e76d66d415aafeeffccc6fe376de8ca6a6575acd1d1b80"
	orcaJournalSQL = "77fb71ec5ced89e2cc95d6dc37ce56aec20499d148220a75169e785bba4be4e0"
	orcaProfileSQL = "14f9f2fee82e1fc69d37bfe161d5790f888c432a42d492064cd3b48c30fc3e84"
	orcaPartsSQL   = "216610a1eee489490990ff2759b7ce60fd4d07a43c53798e51616de4d1456bd8"
)

func productDomain(schema string) bool {
	return schema == orcaDomain302 || schema == orcaDomain304
}

func orcaSchema(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT GLOB 'sqlite_*' ORDER BY type,name`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ddl strings.Builder
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return "", err
		}
		if ddl.Len()+len(s) > 2<<20 {
			return "", errors.New("orca_schema_too_large")
		}
		ddl.WriteString(strings.ReplaceAll(s, "\r\n", "\n"))
		ddl.WriteByte(0)
	}
	return hashController([]byte(ddl.String())), rows.Err()
}

// Only a private replica is opened by SQLite. The product files remain closed
// until the original identity and every byte have been checked under TxF.
func (s *jointSnapshot) database(path string, version int, transform func(context.Context, *sql.Tx, string) error) error {
	return agy.ReadReplica(path, func(readCtx context.Context, db *sql.DB) error {
		// The replica reader supplies a fixed 20-second inventory budget.
		// Building and checking an entire private after-image also performs
		// a transaction and a WAL checkpoint. Bound that work separately.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(readCtx), 3*time.Minute)
		defer cancel()
		var seq, v int
		var alias, copyPath string
		if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &alias, &copyPath); err != nil || alias != "main" {
			return errors.New("orca_replica_unavailable")
		}
		if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v != version {
			return errors.New("orca_store_version_changed")
		}
		schema, err := orcaSchema(ctx, db)
		if err != nil {
			return err
		}
		switch {
		case v == 2 && (productDomain(schema) || schema == orcaFixtureSQL):
		case v == 4 && schema == orcaJournalSQL:
		case v == 3 && profileSchema(schema):
		default:
			return errors.New("orca_writer_schema_unverified")
		}
		old, err := os.ReadFile(copyPath)
		if err != nil || hashController(old) != s.files[path].before["sha256"] {
			return errors.New("orca_replica_source_changed")
		}
		pragmas := "PRAGMA trusted_schema=ON; PRAGMA foreign_keys=ON; PRAGMA secure_delete=ON"
		if s.readOnly {
			pragmas = "PRAGMA query_only=ON"
		}
		if _, err = db.ExecContext(ctx, pragmas); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = transform(ctx, tx, schema); err != nil {
			return err
		}
		var ok string
		if err = tx.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&ok); err != nil || ok != "ok" {
			return errors.New("orca_database_integrity_unverified")
		}
		var bad int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&bad); err != nil || bad != 0 {
			return errors.New("orca_foreign_key_unverified")
		}
		if s.readOnly {
			return nil
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		var busy, frames, copied int
		if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &copied); err != nil || busy != 0 || frames != copied {
			return errors.New("orca_replica_checkpoint_incomplete")
		}
		if err = db.Close(); err != nil {
			return err
		}
		after, err := os.ReadFile(copyPath)
		if err != nil {
			return err
		}
		s.files[path].before["schema_sha256"] = schema
		s.replace(path, after)
		return nil
	})
}
