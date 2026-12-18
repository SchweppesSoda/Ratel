package orcarecords

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"path/filepath"
	"strings"
)

type journal struct {
	records []record
	tabs    map[string]string
	errors  []string
}
type column struct {
	kind string
	pk   bool
}

var tables = map[string]map[string]column{
	"agent_session_records":    {"session_id": {"TEXT", true}, "record_json": {"TEXT", false}},
	"agent_session_tabs":       {"tab_id": {"TEXT", true}, "session_id": {"TEXT", false}, "position": {"INTEGER", false}},
	"agent_session_store_meta": {"key": {"TEXT", true}, "value": {"TEXT", false}},
}

func checkTables(ctx context.Context, tx *sql.Tx) error {
	for name, need := range tables {
		var typ, ddl string
		e := tx.QueryRowContext(ctx, "SELECT type,sql FROM sqlite_master WHERE name=?", name).Scan(&typ, &ddl)
		if e == sql.ErrNoRows || typ != "table" || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE VIRTUAL TABLE") {
			return errors.New("journal_metadata_schema_incomplete")
		}
		if e != nil {
			return e
		}
		rows, e := tx.QueryContext(ctx, `PRAGMA table_info("`+name+`")`)
		if e != nil {
			return e
		}
		seen := 0
		for rows.Next() {
			var cid, notnull, pk int
			var col, kind string
			var def any
			if e = rows.Scan(&cid, &col, &kind, &notnull, &def, &pk); e != nil {
				rows.Close()
				return e
			}
			spec, ok := need[col]
			if !ok || !strings.EqualFold(kind, spec.kind) || spec.pk && pk != 1 || !spec.pk && (pk != 0 || notnull != 1) {
				rows.Close()
				return errors.New("journal_metadata_schema_incomplete")
			}
			seen++
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if seen != len(need) {
			return errors.New("journal_metadata_schema_incomplete")
		}
	}
	return nil
}
func (j *journal) inspect(ctx context.Context, tx *sql.Tx, want int) error {
	var n int
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&n); e != nil {
		return e
	}
	if n != want {
		return errors.New("journal_schema_unsupported")
	}
	if e := checkTables(ctx, tx); e != nil {
		return e
	}
	// Never select the chat, journal-event, operation, or credentials tables.
	// Oversized JSON is diagnosed without first copying it into a Go string.
	rows, e := tx.QueryContext(ctx, `SELECT session_id,CASE WHEN typeof(record_json)='text' AND length(CAST(record_json AS BLOB))<=1048576 THEN record_json END FROM agent_session_records ORDER BY rowid`)
	if e != nil {
		return e
	}
	ids := map[string]bool{}
	for rows.Next() {
		var id, raw any
		if e = rows.Scan(&id, &raw); e != nil {
			rows.Close()
			return e
		}
		encoded, ok := raw.(string)
		if !ok {
			j.errors = append(j.errors, "record_size_unsupported")
			continue
		}
		v, e := hostfs.DecodeJSON([]byte(encoded))
		if e != nil {
			j.errors = append(j.errors, "record_json_invalid")
			continue
		}
		r, code := parseRecord(text(id), v)
		if code != "" {
			j.errors = append(j.errors, code)
			continue
		}
		ids[r.id] = true
		j.records = append(j.records, r)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	tabs, e := tx.QueryContext(ctx, "SELECT tab_id,session_id,position FROM agent_session_tabs ORDER BY position")
	if e != nil {
		return e
	}
	tabIDs := map[string]bool{}
	j.tabs = map[string]string{}
	for tabs.Next() {
		var t, s, p any
		if e = tabs.Scan(&t, &s, &p); e != nil {
			tabs.Close()
			return e
		}
		name, id := text(t), text(s)
		position, ok := p.(int64)
		if !validText(t, 512) || strings.Contains(name, ":") || strings.HasPrefix(name, "web-terminal-") || !ids[id] || tabIDs[name] || j.tabs[id] != "" || !ok || position < 0 || position > 1<<53-1 {
			j.errors = append(j.errors, "session_tab_metadata_invalid")
			continue
		}
		tabIDs[name] = true
		j.tabs[id] = name
	}
	e = tabs.Err()
	tabs.Close()
	if e != nil {
		return e
	}
	if e = tx.QueryRowContext(ctx, "SELECT 1 FROM agent_session_store_meta WHERE key='session_tabs_recorded'").Scan(&n); e == sql.ErrNoRows {
		j.errors = append(j.errors, "session_tabs_coverage_unknown")
	} else if e != nil {
		return e
	}
	return nil
}
func readJournal(root, path string) journal {
	j := journal{}
	probe := hostfs.NewProbe()
	for _, s := range suffixes {
		v := probe.Inspect(path+s, "orca", "file")
		if v.Status == "missing" && s != "" {
			continue
		}
		if v.Info == nil {
			code := "journal_unavailable"
			if v.Status == "redirected" || v.Status == "unexpected_type" {
				code = "orca_metadata_file_redirected"
			}
			j.errors = append(j.errors, code)
			return j
		}
	}
	want := 4
	if filepath.Base(path) == journalV2 {
		want = 2
	}
	e := native.ReadOnlySQLite(root, path, func(ctx context.Context, tx *sql.Tx) error { return j.inspect(ctx, tx, want) })
	if e != nil {
		code := e.Error()
		if code != "journal_metadata_schema_incomplete" && code != "journal_schema_unsupported" {
			code = "journal_read_failed"
		}
		return journal{errors: []string{code}}
	}
	return j
}
func text(v any) string { s, _ := v.(string); return s }
func integer(v any, min int64) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	x, e := n.Int64()
	return x, e == nil && x >= min && x <= 1<<53-1 && x >= -(1<<53-1)
}
