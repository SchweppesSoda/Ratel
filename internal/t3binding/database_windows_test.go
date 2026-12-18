package t3binding

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestBindingReadsPrivateDatabase(t *testing.T) {
	for _, mode := range []string{"DELETE", "WAL"} {
		t.Run(mode, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "statev2.sqlite")
			db, err := sql.Open("sqlite", source)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec("PRAGMA journal_mode=" + mode + "; CREATE TABLE binding (provider TEXT); INSERT INTO binding VALUES('codex')"); err != nil {
				t.Fatal(err)
			}
			var replica string
			err = databaseSnapshot(source, func(r reader) error {
				var provider string
				if err := r.tx.QueryRowContext(r.ctx, "SELECT provider FROM binding").Scan(&provider); err != nil || provider != "codex" {
					t.Fatal(provider, err)
				}
				if err := r.tx.QueryRowContext(r.ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&replica); err != nil {
					t.Fatal(err)
				}
				a, err := os.Stat(source)
				if err != nil {
					t.Fatal(err)
				}
				b, err := os.Stat(replica)
				if err != nil || os.SameFile(a, b) {
					t.Fatal("bound original database", err)
				}
				if _, err := r.tx.ExecContext(r.ctx, "DELETE FROM binding"); err == nil {
					t.Fatal("writable projection")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(replica); !os.IsNotExist(err) {
				t.Fatal("replica retained")
			}
		})
	}
}
