package frontrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/native"
)

func TestBuddyDigestFoldsCommittedWALAndNormalizesBackupHeader(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "workbuddy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; CREATE TABLE keeper(id); CREATE TABLE selected(id); INSERT INTO keeper VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	before, err := buddyPageDigest(root, path)
	if err != nil {
		t.Fatal(err)
	}
	image, err := native.SQLiteBackupImage(root, path, 1<<20)
	if err != nil || len(image) < 100 || image[43] != 1 {
		t.Fatalf("expected fresh backup schema cookie: %v", err)
	}
	clear(image[18:20])
	clear(image[24:28])
	clear(image[92:100])
	if sha(image) != before {
		t.Fatal("digest differs from backup")
	}
	if _, err = db.Exec("UPDATE keeper SET id=2"); err != nil {
		t.Fatal(err)
	}
	changed, err := buddyPageDigest(root, path)
	if err != nil || changed == before {
		t.Fatal("unselected WAL update missing from the observed digest", err)
	}
	if _, err = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	again, err := buddyPageDigest(root, path)
	if err != nil || again != changed {
		t.Fatal("checkpoint changed logical backup digest", err)
	}
}

func TestOfficeSourceSelectionRetainsDatabaseIdentity(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sources := []string{"agents.db", "agents.identity-v2.db"}
	var targets []target
	for _, name := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target{id: "shared", root: root, database: path, kind: "office_chat"})
	}
	seen, err := officeSourceSet(root)
	if err != nil || len(seen) != 2 {
		t.Fatal(seen, err)
	}
	if _, err := chosenTargets("qwenwork", targets, options{"record_id": {"shared"}}); err == nil {
		t.Fatal("bare record id selected two databases")
	}
	got, err := chosenTargets("qwenwork", targets, options{"record_id": {targets[1].key("qwenwork")}})
	if err != nil || len(got) != 1 || got[0].database != targets[1].database {
		t.Fatal("wrong physical database", err)
	}
}
