package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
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

func desktopSettingsSchema(ctx context.Context, db *sql.DB) error {
	bad := errors.New("unqualified Desktop global settings database")
	var version, objects int
	var schema string
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		return bad
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name NOT GLOB 'sqlite_*'").Scan(&objects); err != nil || objects != 1 {
		return bad
	}
	if err := db.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='settings'").Scan(&schema); err != nil ||
		strings.Join(strings.Fields(schema), "") != strings.Join(strings.Fields(desktopSettingsDDL), "") {
		return bad
	}
	return nil
}

func desktopSettingChanges(ctx context.Context, db *sql.DB, ids []string, owners desktopOwnerEvidence) ([]desktopSettingEdit, int, error) {
	if err := desktopSettingsSchema(ctx, db); err != nil {
		return nil, 0, err
	}
	bad := errors.New("unqualified Desktop global settings database")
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
	privateRows := map[string]doc{}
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
		if private {
			if _, err := parseDesktopJSON([]byte(value)); err != nil {
				return nil, 0, bad
			}
			obj, e := hostfs.DecodeJSON([]byte(value))
			if e != nil {
				return nil, 0, bad
			}
			if privateRows[scope] == nil {
				privateRows[scope] = doc{}
			}
			privateRows[scope][key] = obj
			continue
		}
		// Reuse the JSON ownership rules for each key and its value. Leave
		// untouched rows byte-for-byte intact, including account-private data.
		name, err := json.Marshal(key)
		if err != nil {
			return nil, 0, err
		}
		b, count, err := ownerJSONImage([]byte("{"+string(name)+":"+value+"}"), selected, owners)
		if err != nil {
			return nil, 0, err
		}
		if count == 0 {
			continue
		}

		var changed map[string]json.RawMessage
		if err := json.Unmarshal(b, &changed); err != nil {
			return nil, 0, err
		}
		edits = append(edits, desktopSettingEdit{scope, key, changed[key]})
		refs += count
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	for _, scope := range keys(privateRows) {
		atoms := privateRows[scope]
		before := map[string]string{}
		for key, v := range atoms {
			before[key] = canonical(v)
		}
		refs += editOwnedAtoms(scope, atoms, owners.scopes)
		// Any residual selected reference in an owner scope still blocks.
		if _, _, e := desktopJSONImage([]byte(canonical(doc{scope: atoms})), selected); e != nil {
			return nil, 0, e
		}
		for _, key := range keys(before) {
			v, keep := atoms[key]
			if !keep {
				edits = append(edits, desktopSettingEdit{scope, key, nil})
				continue
			}
			raw := canonical(v)
			if raw != before[key] {
				edits = append(edits, desktopSettingEdit{scope, key, json.RawMessage(raw)})
			}
		}
	}
	return edits, refs, nil
}

func desktopEditSettings(ctx context.Context, db *sql.DB, ids []string, owners desktopOwnerEvidence) (map[string]int, error) {
	edits, refs, err := desktopSettingChanges(ctx, db, ids, owners)
	if err != nil || refs == 0 {
		return nil, err
	}
	return applySettingEdits(ctx, db, edits, refs)
}
func applySettingEdits(ctx context.Context, db *sql.DB, edits []desktopSettingEdit, refs int) (map[string]int, error) {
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
