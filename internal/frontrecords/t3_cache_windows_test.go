package frontrecords

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestT3WarmCacheSelection(t *testing.T) {
	const owner = "d1e14079-ae42-481f-9d35-8b9f1318838c"
	const target = "import:codex:a9f1cfcd-055b-474b-80ae-0e9719e81b5a"
	const other = "11111111-1111-4111-8111-111111111111"
	ddl, err := os.ReadFile("../../tests/fixtures/t3_chromium_indexeddb.sql")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, t3CacheFile)
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("PRAGMA journal_mode=WAL;" + string(ddl)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO indexed_db_metadata VALUES (?,5)", t3CacheName("t3code:connection-runtime")); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO object_stores VALUES (3,?,NULL,0,1),(4,?,NULL,0,1)", t3CacheName("thread"), t3CacheName("shell")); err != nil {
		t.Fatal(err)
	}
	for i, row := range []struct {
		owner, id string
		store     int
	}{
		{owner, target, 3},
		{owner, target + "-other", 3},
		{other, target, 3},
		{owner, target, 4},
	} {
		key, err := t3CacheKey(row.owner, row.id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO records VALUES (?,?,0,?,?)", i+1, row.store, key, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(source)
	if err != nil || original[18] != 2 {
		t.Fatal("WAL fixture unavailable", err)
	}
	m := &explicitManifest{owner: owner, webCache: doc{"database": source}}
	if _, err = prepareT3Cache(m, []string{"absent"}); err == nil {
		t.Fatal("accepted a cache without a matching thread")
	}
	image, err := prepareT3Cache(m, []string{target})
	if err != nil {
		t.Fatal(err)
	}
	if current, err := os.ReadFile(source); err != nil || !bytes.Equal(current, original) {
		t.Fatal("planning changed the source", err)
	}
	// Reopen just the exact bytes staged by TxF. Reading the planning
	// connection would also see uncheckpointed private WAL records.
	output := filepath.Join(dir, "published")
	if err = os.WriteFile(output, image.data, 0600); err != nil {
		t.Fatal(err)
	}
	check, err := sql.Open("sqlite", output)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var kept string
	if err = check.QueryRow("SELECT group_concat(row_id) FROM (SELECT row_id FROM records ORDER BY row_id)").Scan(&kept); err != nil || kept != "2,3,4" {
		t.Fatalf("unexpected surviving cache rows %q: %v", kept, err)
	}
	if err = os.WriteFile(source+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = prepareT3Cache(m, []string{target}); err == nil {
		t.Fatal("accepted an unapproved sidecar")
	}
}
