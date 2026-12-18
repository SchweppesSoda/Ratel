package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// An ID inside prompt text is not a reference. A reference inside another
// thread's private object cannot be removed with the selected thread.
func desktopJSONImage(raw []byte, ids map[string]bool) ([]byte, int, error) {
	if _, err := parseDesktopJSON(raw); err != nil {
		return nil, 0, err
	}
	value, err := hostfs.DecodeJSON(raw)
	if err != nil {
		return nil, 0, err
	}
	if _, ok := value.(doc); !ok {
		return nil, 0, errors.New("Desktop global state must be an object")
	}
	count := 0
	var walk func(any, bool) (any, error)
	walk = func(value any, protected bool) (any, error) {
		switch v := value.(type) {
		case doc:
			for k, u := range v {
				selected, other := false, protected || strings.HasPrefix(k, "electron-owner-atoms:") || strings.HasPrefix(k, "electron-owner-value:")
				for _, id := range desktopUUID.FindAllString(k, -1) {
					if ids[id] {
						selected = true
					} else {
						other = true
					}
				}
				if selected || ids[str(u)] {
					if other {
						return nil, errors.New("an unselected Desktop object also owns the selected reference")
					}
					if selected {
						encoded, _ := json.Marshal(u)
						for _, id := range desktopUUID.FindAllString(string(encoded), -1) {
							if !ids[id] {
								return nil, errors.New("a selected Desktop key contains another session identity")
							}
						}
					}
					delete(v, k)
					count++
					continue
				}
				child, err := walk(u, other)
				if err != nil {
					return nil, err
				}
				v[k] = child
			}
		case []any:
			retained := v[:0]
			for _, u := range v {
				s := str(u)
				if ids[s] || ids[strings.TrimPrefix(s, "local:")] || ids[strings.TrimPrefix(s, "codex:project:")] || ids[strings.TrimPrefix(s, "chatgpt:project:")] {
					if protected {
						return nil, errors.New("an unselected Desktop list contains the selected reference")
					}
					count++
					continue
				}
				child, err := walk(u, protected)
				if err != nil {
					return nil, err
				}
				retained = append(retained, child)
			}
			return retained, nil
		}
		return value, nil
	}
	if _, err = walk(value, false); err != nil {
		return nil, 0, err
	}
	if count == 0 {
		return raw, 0, nil
	}
	b, err := json.Marshal(value)
	return b, count, err
}

func desktopQuote(s string) string {
	return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
}

// Only host-qualified local rows belong to this adapter. An account-level
// inbox, automation, live turn, or another private relation needs its owner.
func desktopRelations(ctx context.Context, db *sql.DB, ids []string) (map[string]int, error) {
	var unsafe int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='trigger' OR (type='table' AND upper(sql) LIKE 'CREATE VIRTUAL%')").Scan(&unsafe); err != nil || unsafe != 0 {
		return nil, errors.New("unqualified Desktop triggers or virtual tables")
	}
	// An implicit cascade or SET action could change a retained row
	// without appearing in RowsAffected for the selected tables.
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master AS m
		JOIN pragma_foreign_key_list(m.name) AS fk
		WHERE m.type='table' AND fk.on_delete NOT IN ('NO ACTION','RESTRICT')
		AND lower(fk."table") IN ('local_thread_catalog','local_thread_catalog_scan_entries','thread_timeline_ledger')`).Scan(&unsafe); err != nil || unsafe != 0 {
		return nil, errors.New("unqualified Desktop cascading relation")
	}
	rows, err := db.QueryContext(ctx, `SELECT m.name, c.name FROM sqlite_master AS m JOIN pragma_table_xinfo(m.name) AS c
        WHERE m.type='table' AND m.name NOT GLOB 'sqlite_*' ORDER BY m.name,c.cid LIMIT 8193`)
	if err != nil {
		return nil, err
	}
	fields := map[string][]string{}
	n := 0
	for rows.Next() {
		var t, c string
		if err = rows.Scan(&t, &c); err != nil {
			rows.Close()
			return nil, err
		}
		fields[t] = append(fields[t], c)
		n++
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if n > 8192 || !slices.Contains(fields["local_thread_catalog"], "host_id") || !slices.Contains(fields["local_thread_catalog"], "thread_id") {
		return nil, errors.New("unqualified Desktop catalog schema")
	}
	changed := map[string]int{}
	for _, table := range keys(fields) {
		cols := fields[table]
		scoped := slices.Contains(cols, "host_id")
		for _, col := range cols {
			lower := strings.ToLower(col)
			if !strings.HasSuffix(lower, "thread_id") && !strings.HasSuffix(lower, "conversation_id") {
				continue
			}
			known := scoped && col == "thread_id" && slices.Contains([]string{"local_thread_catalog", "local_thread_catalog_scan_entries", "thread_timeline_ledger"}, table)
			// A differently cased UUID can name the same native thread.
			// Only exact local text is writable. Keep remote hosts separate.
			key := desktopQuote(col)
			condition := key + " COLLATE NOCASE = ?1"
			exact := key + " COLLATE BINARY = ?1"
			if scoped {
				condition += " AND (host_id COLLATE NOCASE = 'local' OR typeof(host_id)!='text' OR host_id='')"
				exact += " AND host_id COLLATE BINARY = 'local'"
			}
			query := "SELECT count(*), count(*) FILTER (WHERE " + exact + ") FROM " + desktopQuote(table) + " WHERE " + condition
			for _, id := range ids {
				var count, writable int
				if err = db.QueryRowContext(ctx, query, id).Scan(&count, &writable); err != nil {
					return nil, err
				}
				if count != writable {
					return nil, errors.New("ambiguous Desktop thread or host spelling")
				}
				if count == 0 {
					continue
				}
				if !known {
					return nil, errors.New("unselected Desktop private relation references the selected thread")
				}
				if table == "local_thread_catalog" && count != 1 {
					return nil, errors.New("ambiguous local catalog record")
				}
				changed[table] += count
			}
		}
	}
	return changed, nil
}

// Never open a live SQLite handle. Replay a closed WAL in private storage,
// update exact rows, then publish the checkpointed database and sidecars as
// one transaction. The approved hashes cover remote rows and all neighbors.
func desktopDBImage(path string, files map[string][]byte, ids []string, owners desktopOwnerEvidence) ([]byte, map[string]int, error) {
	return desktopReplica(path, files, func(ctx context.Context, db *sql.DB) (map[string]int, error) {
		if table := protectedDesktopTable(filepath.Base(path)); table != "" {
			return nil, checkDesktopProtection(ctx, db, table, ids)
		}
		if knownCatalog(path) {
			return desktopEditCatalog(ctx, db, ids)
		}
		return desktopEditSettings(ctx, db, ids, owners)
	})
}
func desktopReplica(path string, files map[string][]byte, edit func(context.Context, *sql.DB) (map[string]int, error)) ([]byte, map[string]int, error) {
	dbPath, cleanup, err := agy.PrivateReplicaFile(os.TempDir())
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	for _, suffix := range []string{"", "-wal"} {
		if raw, ok := files[path+suffix]; ok {
			if err = os.WriteFile(dbPath+suffix, raw, 0600); err != nil {
				return nil, nil, err
			}
		}
	}
	uri := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(dbPath), RawQuery: url.Values{"mode": {"rw"}, "_pragma": {"trusted_schema=off", "foreign_keys=on", "temp_store=memory"}}.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	counts, err := edit(ctx, db)
	if err != nil || len(counts) == 0 {
		return files[path], counts, err
	}
	var integrity string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil || integrity != "ok" {
		return nil, nil, errors.New("Desktop integrity check failed")
	}
	var violations int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil || violations != 0 {
		return nil, nil, errors.New("Desktop foreign key check failed")
	}
	if err = db.Close(); err != nil {
		return nil, nil, err
	}
	if _, err = os.Lstat(dbPath + "-wal"); !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("Desktop WAL not checkpointed for %s", filepath.Base(path))
	}
	raw, err := body(dbPath, 512<<20)
	return raw, counts, err
}

func desktopEditCatalog(ctx context.Context, db *sql.DB, ids []string) (map[string]int, error) {
	counts, err := desktopRelations(ctx, db, ids)
	if err != nil || len(counts) == 0 {
		return counts, err
	}
	cols, err := desktopColumns(ctx, db, "local_thread_catalog_metadata")
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, table := range []string{"thread_timeline_ledger", "local_thread_catalog_scan_entries", "local_thread_catalog"} {
		if counts[table] == 0 {
			continue
		}
		total := 0
		for _, id := range ids {
			result, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE host_id COLLATE BINARY='local' AND thread_id COLLATE BINARY=?", id)
			if err != nil {
				return nil, err
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return nil, err
			}
			total += int(affected)
		}
		if total != counts[table] {
			return nil, errors.New("Desktop catalog selection changed")
		}
	}
	if counts["local_thread_catalog"] > 0 && slices.Contains(cols, "catalog_revision") {
		r, err := tx.ExecContext(ctx, "UPDATE local_thread_catalog_metadata SET catalog_revision=catalog_revision+1 WHERE typeof(catalog_revision)='integer' AND catalog_revision<9223372036854775807")
		if err != nil {
			return nil, err
		}
		n, err := r.RowsAffected()
		if err != nil || n != 1 {
			return nil, errors.New("unexpected Desktop catalog revision")
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return counts, nil
}
