package frontrecords

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Chromium uses base32(SHA256(UTF-16LE(database name))) for SQLite IndexedDB.
// Qualify the full DDL, including the three cascading delete triggers, before
// executing any statement that could fire a trigger on the replica.
const t3CacheFile = "2LQ7OPIAS33W4VT4OSNAXATHCGUA5SD4TKSTFXALNFCPVSRRY3BQ"
const t3CacheDDL = "32d54cf1fe24225bc834972e369c94d348b47d8cad6de0219450b47765b2c2f6"

var errT3Cache = errors.New("t3code_web_cache_unqualified")

func t3ApprovedDirectories(root string, cache doc) []string {
	dirs := []string{root, t3Data(root)}
	if cache != nil {
		dirs = append(dirs, filepath.Dir(text(cache["database"])))
	}
	return dirs
}

func qualifyT3Cache(m *explicitManifest, nativeRoot string) error {
	db, bin := text(m.webCache["database"]), text(m.webCache["browser_binary"])
	dir := filepath.Dir(db)
	port, ok := strings.CutPrefix(filepath.Base(dir), "http_127.0.0.1_")
	number, err := strconv.ParseUint(port, 10, 16)
	if !ok || err != nil || number == 0 || strconv.FormatUint(number, 10) != port ||
		filepath.Base(filepath.Dir(dir)) != "IndexedDB" || filepath.Base(db) != t3CacheFile ||
		!strings.EqualFold(filepath.Ext(bin), ".exe") || !offlineUUID.MatchString(m.owner) {
		return errT3Cache
	}
	for _, path := range []string{db, bin} {
		physical, e := legacy.PhysicalPath(hostfs.Local(path))
		if e != nil || physical != path || hostfs.NewProbe().Inspect(path, "T3 browser cache", "file").Info == nil {
			return errT3Cache
		}
	}
	for _, root := range []string{m.root, nativeRoot} {
		if !outsideRoot(dir, root) || !outsideRoot(root, dir) || !outsideRoot(bin, root) {
			return errT3Cache
		}
	}
	for _, path := range append([]string{m.path, bin, os.TempDir()}, m.runtimes...) {
		if !outsideRoot(path, dir) || strings.EqualFold(path, db) {
			return errT3Cache
		}
	}
	for _, path := range m.runtimes {
		if strings.EqualFold(bin, path) {
			return errT3Cache
		}
	}
	return nil
}

func t3CacheIdle(path string) error {
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return errors.New("t3code_web_cache_sidecar_present")
		}
	}
	return nil
}

// The deployed SQLite backend encodes an ASCII string as 0x30, each byte
// incremented by one, then 0x00. Never match a title, a prefix or a value.
func t3CacheKey(owner, id string) ([]byte, error) {
	if !offlineUUID.MatchString(owner) || !validID.MatchString(id) {
		return nil, errT3Cache
	}
	key := []byte{0x30}
	for _, c := range owner + ":" + id {
		if c < 0x20 || c > 0x7e {
			return nil, errT3Cache
		}
		key = append(key, byte(c)+1)
	}
	return append(key, 0), nil
}

func t3CacheName(s string) []byte {
	var b []byte
	for _, c := range s {
		b = binary.LittleEndian.AppendUint16(b, uint16(c))
	}
	return b
}

func prepareT3Cache(m *explicitManifest, ids []string) (t3Image, error) {
	path := text(m.webCache["database"])
	if err := t3CacheIdle(path); err != nil {
		return t3Image{}, err
	}
	image, err := prepareT3Replica(path, func(ctx context.Context, db *sql.DB) (doc, error) {
		return transformT3Cache(ctx, db, m.owner, ids)
	})
	if err != nil {
		return t3Image{}, err
	}
	before, _, err := offlineStat(path, false, false, 512<<20)
	if err != nil || before["sha256"] == image.proof["sha256"] {
		return t3Image{}, errors.New("t3code_web_cache_image_unverified")
	}
	return image, nil
}

func transformT3Cache(ctx context.Context, db *sql.DB, owner string, ids []string) (doc, error) {
	if _, err := db.ExecContext(ctx, "PRAGMA secure_delete=ON"); err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var ddl []string
	tables := map[string]string{}
	err = query(ctx, tx, "SELECT type,name,sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY name", func(r doc) error {
		ddl = append(ddl, text(r["sql"]))
		if r["type"] == "table" {
			tables[text(r["name"])] = text(r["sql"])
		}
		return nil
	})
	if err != nil || sha([]byte(strings.Join(ddl, "\n"))) != t3CacheDDL {
		return nil, errT3Cache
	}
	if err = t3Integrity(ctx, tx); err != nil {
		return nil, err
	}
	var store int64
	lookup := `SELECT id FROM object_stores WHERE name=? AND key_path IS NULL AND auto_increment=0
		AND (SELECT count(*) FROM indexed_db_metadata)=1
		AND (SELECT name FROM indexed_db_metadata)=?
		AND (SELECT count(*) FROM object_stores WHERE name=?)=1`
	thread := t3CacheName("thread")
	if tx.QueryRowContext(ctx, lookup, thread, t3CacheName("t3code:connection-runtime"), thread).Scan(&store) != nil {
		return nil, errT3Cache
	}
	if _, err = tx.ExecContext(ctx, "CREATE TEMP TABLE ratel_cache_keys (key BLOB PRIMARY KEY) WITHOUT ROWID"); err != nil {
		return nil, err
	}
	for _, id := range ids {
		key, e := t3CacheKey(owner, id)
		if e != nil {
			return nil, e
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO temp.ratel_cache_keys VALUES (?)", key); err != nil {
			return nil, err
		}
	}
	predicate := "object_store_id=" + strconv.FormatInt(store, 10) + " AND key IN (SELECT key FROM temp.ratel_cache_keys)"
	var count int64
	if tx.QueryRowContext(ctx, "SELECT count(*) FROM records WHERE "+predicate).Scan(&count) != nil || count == 0 {
		return nil, errors.New("t3code_web_cache_no_matching_thread")
	}
	// Cache entries with index or blob dependencies require a separate
	// ownership proof. The retained digest covers every table and record.
	keep, err := t3Retained(ctx, tx, tables, []t3Change{{"records", predicate, count}}, false)
	if err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM records WHERE "+predicate)
	if err != nil {
		return nil, err
	}
	if n, e := result.RowsAffected(); e != nil || n != count {
		return nil, errT3Cache
	}
	after, err := t3Retained(ctx, tx, tables, nil, false)
	if err != nil || after != keep || t3Integrity(ctx, tx) != nil {
		return nil, errors.New("t3code_web_cache_retained_rows_changed")
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	// Chromium leaves WAL mode in the header even with no sidecars. The
	// Windows transaction publishes only the main database image.
	if err = checkpointT3Replica(ctx, db); err != nil {
		return nil, err
	}
	return doc{"affected_rows": count, "retained_rows_sha256": keep}, nil
}
