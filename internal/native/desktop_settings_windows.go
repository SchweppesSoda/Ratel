package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// This is the v1 layout created by Desktop's global-state worker. Other
// relations, triggers and user-defined indexes require separate qualification.
const desktopSettingsDDL = `CREATE TABLE settings (
	scope TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL,
	PRIMARY KEY (scope, key)
) WITHOUT ROWID`

type desktopSettingEdit struct {
	scope, key string
	value      json.RawMessage
}

func desktopSettingChanges(ctx context.Context, db *sql.DB, ids []string) ([]desktopSettingEdit, int, error) {
	bad := errors.New("unqualified Desktop global settings database")
	var version, objects int
	var schema string
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		return nil, 0, bad
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name NOT GLOB 'sqlite_*'").Scan(&objects); err != nil || objects != 1 {
		return nil, 0, bad
	}
	if err := db.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='settings'").Scan(&schema); err != nil ||
		strings.Join(strings.Fields(schema), "") != strings.Join(strings.Fields(desktopSettingsDDL), "") {
		return nil, 0, bad
	}
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	rows, err := db.QueryContext(ctx, `SELECT scope, key, value, typeof(scope)='text' AND typeof(key)='text' AND typeof(value)='text'
		FROM settings ORDER BY scope, key LIMIT 200001`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var edits []desktopSettingEdit
	total, refs := 0, 0
	for rows.Next() {
		total++
		var scope, key, value string
		var valid bool
		if err := rows.Scan(&scope, &key, &value, &valid); err != nil || !valid || total > 200000 ||
			!utf8.ValidString(scope) || !utf8.ValidString(key) || !json.Valid([]byte(value)) {
			return nil, 0, bad
		}
		private := strings.HasPrefix(scope, "electron-owner-atoms:")
		if scope != "global" && scope != "atom" && !private {
			return nil, 0, bad
		}
		// Reuse the JSON ownership rules for each key and its value. Leave
		// untouched rows byte-for-byte intact, including account-private data.
		name, err := json.Marshal(key)
		if err != nil {
			return nil, 0, err
		}
		b, count, err := desktopJSONImage([]byte("{"+string(name)+":"+value+"}"), selected)
		if err != nil {
			return nil, 0, err
		}
		if count == 0 {
			continue
		}
		if private {
			return nil, 0, errors.New("an independent Desktop account references the selected thread")
		}
		var changed map[string]json.RawMessage
		if err := json.Unmarshal(b, &changed); err != nil {
			return nil, 0, err
		}
		edits = append(edits, desktopSettingEdit{scope, key, changed[key]})
		refs += count
	}
	return edits, refs, rows.Err()
}

func desktopEditSettings(ctx context.Context, db *sql.DB, ids []string) (map[string]int, error) {
	edits, refs, err := desktopSettingChanges(ctx, db, ids)
	if err != nil || refs == 0 {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, edit := range edits {
		var r sql.Result
		if edit.value == nil {
			r, err = tx.ExecContext(ctx, "DELETE FROM settings WHERE scope=? AND key=?", edit.scope, edit.key)
		} else {
			r, err = tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE scope=? AND key=?", string(edit.value), edit.scope, edit.key)
		}
		if err != nil {
			return nil, err
		}
		if n, err := r.RowsAffected(); err != nil || n != 1 {
			return nil, errors.New("Desktop settings row changed")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]int{"references": refs}, nil
}
