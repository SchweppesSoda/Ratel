package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

type desktopRow struct {
	host, id, title, database string
	raw                       doc
}
type desktopDatabase struct {
	path     string
	matched  bool
	revision any
	rows     []desktopRow
}

func desktopBytes(raw []byte) string {
	quote := byte('\'')
	if strings.ContainsRune(string(raw), '\'') && !strings.ContainsRune(string(raw), '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte('b')
	b.WriteByte(quote)
	for _, v := range raw {
		switch {
		case v == quote || v == '\\':
			b.WriteByte('\\')
			b.WriteByte(v)
		case v == '\n':
			b.WriteString("\\n")
		case v == '\r':
			b.WriteString("\\r")
		case v == '\t':
			b.WriteString("\\t")
		case v >= 32 && v < 127:
			b.WriteByte(v)
		default:
			fmt.Fprintf(&b, "\\x%02x", v)
		}
	}
	b.WriteByte(quote)
	return b.String()
}
func desktopCell(kind string, v any) (any, error) {
	switch kind {
	case "null":
		return nil, nil
	case "text":
		b, ok := v.([]byte)
		if ok && utf8.Valid(b) {
			return string(b), nil
		}
	case "blob":
		b, ok := v.([]byte)
		if ok {
			return desktopBytes(b), nil
		}
	case "integer":
		if n, ok := v.(int64); ok {
			return n, nil
		}
	case "real":
		if n, ok := v.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			s := strconv.FormatFloat(n, 'g', -1, 64)
			if !strings.ContainsAny(s, ".eE") {
				s += ".0"
			}
			return json.Number(s), nil
		}
	}
	return nil, errors.New("unqualified Codex Desktop SQLite value")
}
func desktopColumns(ctx context.Context, db *sql.DB, name string) ([]string, error) {
	var kind, ddl string
	e := db.QueryRowContext(ctx, "SELECT type,coalesce(sql,'') FROM sqlite_master WHERE name=?", name).Scan(&kind, &ddl)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if kind != "table" || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE TABLE ") {
		return nil, errors.New("Codex Desktop catalog must use a local SQLite table")
	}
	// Only two fixed, vetted metadata tables ever enter this query.
	rows, e := db.QueryContext(ctx, "PRAGMA table_info("+name+")")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cid, nn, pk int
		var col, typ string
		var value any
		if e = rows.Scan(&cid, &col, &typ, &nn, &value, &pk); e != nil {
			return nil, e
		}
		if col == "" || len(col) > 512 || len(out) >= 512 {
			return nil, errors.New("Codex Desktop column budget exceeded")
		}
		out = append(out, col)
	}
	return out, rows.Err()
}
func readDesktopDatabase(path string) (desktopDatabase, error) {
	d := desktopDatabase{path: path}
	err := agy.ReadReplica(path, func(ctx context.Context, db *sql.DB) error {
		cols, e := desktopColumns(ctx, db, "local_thread_catalog")
		if e != nil || cols == nil {
			return e
		}
		d.matched = true
		columns := setFrom(cols)
		missing := []string{}
		for _, k := range []string{"host_id", "thread_id"} {
			if !columns[k] {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("%s local_thread_catalog is missing column(s): %s", path, strings.Join(missing, ", "))
		}
		var title string
		for _, k := range []string{"display_title", "title", "name"} {
			if columns[k] {
				title = k
				break
			}
		}
		expr := []string{}
		for _, col := range cols {
			q := "\"" + strings.ReplaceAll(col, "\"", "\"\"") + "\""
			expr = append(expr, "typeof("+q+"),CASE WHEN typeof("+q+")='text' THEN CAST("+q+" AS BLOB) ELSE "+q+" END")
		}
		rows, e := db.QueryContext(ctx, "SELECT "+strings.Join(expr, ",")+" FROM local_thread_catalog WHERE host_id='local' ORDER BY thread_id LIMIT 20001")
		if e != nil {
			return e
		}
		budget := 0
		seen := map[string]bool{}
		for rows.Next() {
			if len(d.rows) >= 20000 {
				rows.Close()
				return errors.New("Codex Desktop catalog row budget exceeded")
			}
			values, ptr := make([]any, len(cols)*2), make([]any, len(cols)*2)
			for i := range values {
				ptr[i] = &values[i]
			}
			if e = rows.Scan(ptr...); e != nil {
				rows.Close()
				return e
			}
			raw := doc{}
			for i, k := range cols {
				v, err := desktopCell(str(values[2*i]), values[2*i+1])
				if err != nil {
					rows.Close()
					return err
				}
				if s, ok := v.(string); ok {
					budget += len(s)
				}
				raw[k] = v
			}
			if budget > 64<<20 {
				rows.Close()
				return errors.New("Codex Desktop metadata budget exceeded")
			}
			id := str(raw["thread_id"])
			if !validID(id) || raw["host_id"] != "local" {
				rows.Close()
				return errors.New("Codex Desktop local row identity is unqualified")
			}
			if seen[id] {
				rows.Close()
				return fmt.Errorf("Duplicate local Codex Desktop catalog rows in %s", path)
			}
			seen[id] = true
			text, ok := raw[title].(string)
			if title != "" && raw[title] != nil && !ok {
				rows.Close()
				return errors.New("Codex Desktop title metadata is unqualified")
			}
			d.rows = append(d.rows, desktopRow{"local", id, text, path, raw})
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		meta, e := desktopColumns(ctx, db, "local_thread_catalog_metadata")
		if e != nil {
			return e
		}
		if setFrom(meta)["catalog_revision"] {
			var revision any
			e = db.QueryRowContext(ctx, "SELECT MAX(catalog_revision) FROM local_thread_catalog_metadata").Scan(&revision)
			if e != nil {
				return e
			}
			if _, ok := revision.(int64); ok {
				d.revision = revision
			}
		}
		return nil
	})
	return d, err
}
