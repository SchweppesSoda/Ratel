package agy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func ident(s string) string { return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\"" }
func sqliteTables(ctx context.Context, db *sql.DB) ([][2]string, error) {
	rows, e := db.QueryContext(ctx, "SELECT name,sql FROM sqlite_master WHERE type='table' ORDER BY name")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := [][2]string{}
	for rows.Next() {
		var n, ddl string
		if e = rows.Scan(&n, &ddl); e != nil {
			return nil, e
		}
		if len(out) >= rowLimit {
			return nil, failure("database_schema_budget_exceeded")
		}
		out = append(out, [2]string{n, ddl})
	}
	return out, rows.Err()
}

type tableField struct {
	name string
	pk   int
}

func tableFields(ctx context.Context, db *sql.DB, name string) ([]tableField, error) {
	r, e := db.QueryContext(ctx, "PRAGMA table_info("+ident(name)+")")
	if e != nil {
		return nil, e
	}
	defer r.Close()
	cols := []tableField{}
	for r.Next() {
		var n, typ string
		var index, nn, pk int
		var def any
		if e = r.Scan(&index, &n, &typ, &nn, &def, &pk); e != nil {
			return nil, e
		}
		if len(cols) >= 512 {
			return nil, failure("database_schema_budget_exceeded")
		}
		cols = append(cols, tableField{n, pk})
	}
	return cols, r.Err()
}
func tableRecords(ctx context.Context, db *sql.DB, table, ddl string, apply func([]any) error) error {
	cols, e := tableFields(ctx, db, table)
	if e != nil {
		return e
	}
	if len(cols) == 0 {
		return failure("database_schema_unqualified")
	}
	q, keys := []string{}, []tableField{}
	for _, c := range cols {
		n := ident(c.name)
		q = append(q, "typeof("+n+"),CASE WHEN typeof("+n+")='text' THEN CAST("+n+" AS BLOB) ELSE "+n+" END")
		if c.pk > 0 {
			keys = append(keys, c)
		}
	}
	order := "rowid"
	if strings.Contains(strings.ToUpper(ddl), "WITHOUT ROWID") {
		sort.Slice(keys, func(i, j int) bool { return keys[i].pk < keys[j].pk })
		if len(keys) == 0 {
			return failure("database_schema_unqualified")
		}
		pk := []string{}
		for _, c := range keys {
			pk = append(pk, ident(c.name))
		}
		order = strings.Join(pk, ",")
	}
	r, e := db.QueryContext(ctx, "SELECT "+strings.Join(q, ",")+" FROM "+ident(table)+" ORDER BY "+order)
	if e != nil {
		return e
	}
	defer r.Close()
	for n := 0; r.Next(); n++ {
		if n >= rowLimit*20 {
			return failure("database_budget_exceeded")
		}
		vs, ptr := make([]any, 2*len(cols)), make([]any, 2*len(cols))
		for i := range vs {
			ptr[i] = &vs[i]
		}
		if e = r.Scan(ptr...); e != nil {
			return e
		}
		row := make([]any, len(cols))
		for i := range row {
			typ, _ := vs[2*i].(string)
			v := vs[2*i+1]
			if typ == "text" {
				raw, ok := v.([]byte)
				if !ok || !utf8.Valid(raw) {
					return failure("database_value_unverified")
				}
				v = string(raw)
			}
			row[i] = v
		}
		if e = apply(row); e != nil {
			return e
		}
	}
	return r.Err()
}
func logicalHash(ctx context.Context, db *sql.DB) (string, error) {
	h := sha256.New()
	budget := 0
	field := func(v any) error {
		var typ byte
		var raw []byte
		switch data := v.(type) {
		case nil:
			typ = 'n'
		case string:
			typ = 's'
			raw = []byte(data)
		case []byte:
			typ = 'b'
			raw = data
		case int64:
			typ = 'i'
			raw = []byte(strconv.FormatInt(data, 10))
		case float64:
			typ = 'f'
			raw = binary.BigEndian.AppendUint64(nil, math.Float64bits(data))
		default:
			return failure("database_value_unverified")
		}
		n := 1 + len(raw)
		budget += n
		if budget > 512<<20 {
			return failure("database_budget_exceeded")
		}
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(n)))
		h.Write([]byte{typ})
		h.Write(raw)
		return nil
	}
	tables, e := sqliteTables(ctx, db)
	if e != nil {
		return "", e
	}
	for _, t := range tables {
		if e = field(t[0]); e != nil {
			return "", e
		}
		if e = field(t[1]); e != nil {
			return "", e
		}
		e = tableRecords(ctx, db, t[0], t[1], func(row []any) error {
			if e := field(int64(len(row))); e != nil {
				return e
			}
			for _, v := range row {
				if e := field(v); e != nil {
					return e
				}
			}
			return nil
		})
		if e != nil {
			return "", e
		}
		if e = field(nil); e != nil {
			return "", e
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func schemaID(rows []schemaObject) (string, error) {
	fields := [][]string{}
	for _, o := range rows {
		fields = append(fields, []string{o.kind, o.name, o.table, o.sql})
	}
	raw, e := legacy.CanonicalJSON(fields)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}
func sameSchema(found, want []schemaObject) bool {
	if len(found) != len(want) {
		return false
	}
	for i, a := range found {
		b := want[i]
		if a.kind != b.kind || a.name != b.name || a.table != b.table || !reflect.DeepEqual(tokens.FindAllString(a.sql, -1), tokens.FindAllString(b.sql, -1)) {
			return false
		}
	}
	return true
}

type summaryView struct {
	parents               map[string]string
	rawHashes             map[string]string
	ids                   []string
	before, after, schema string
	replacement           []byte
}

func inspectPlanSummary(root string, requested []string) (summaryView, error) {
	return prepareSummary(root, requested, false)
}

func prepareSummary(root string, requested []string, capture bool) (summaryView, error) {
	v := summaryView{parents: map[string]string{}, rawHashes: map[string]string{}}
	e := withReplica(join(root, "conversation_summaries.db"), func(ctx context.Context, db *sql.DB, copyPath string) error {
		// Only the private rehearsal copy is disposable. The approved file
		// stays under the durable writer and recovery-image protocol.
		if _, err := db.ExecContext(ctx, "PRAGMA synchronous=OFF"); err != nil {
			return err
		}
		edges, e := validateDatabase(ctx, db)
		if e != nil {
			return e
		}
		found, e := objects(ctx, db)
		if e != nil {
			return e
		}
		search := false
		for _, o := range found {
			if o.name == "conversations_fts" {
				search = true
			}
			// Inventory accepts extra indices. An unqualified index's expressions
			// must never be invoked by a private source transformation.
			if o.kind == "index" && o.name != requiredSchema[0].name && o.name != requiredSchema[1].name {
				return failure("plan_summary_layout_unqualified")
			}
		}
		v.schema, e = schemaID(found)
		if e != nil {
			return e
		}
		records, e := readRows(ctx, db, root, false, edges)
		if e != nil {
			return e
		}
		for _, r := range records {
			id := r["record_id"].(string)
			parent, _ := r["parent_record_id"].(string)
			v.parents[id] = parent
		}
		selected := map[string]bool{}
		for _, sid := range requested {
			if _, exists := v.parents[sid]; !exists {
				return failure("selected_session_missing")
			}
			selected[sid] = true
		}
		for count := -1; count != len(selected); {
			count = len(selected)
			for id, parent := range v.parents {
				if selected[parent] {
					selected[id] = true
				}
			}
		}
		for id := range selected {
			if p := v.parents[id]; p != "" && !selected[p] {
				return failure("unselected_parent_reference")
			}
			v.ids = append(v.ids, id)
		}
		sort.Strings(v.ids)
		rows, e := db.QueryContext(ctx, "SELECT conversation_id,raw_summary FROM conversation_summaries")
		if e != nil {
			return e
		}
		for rows.Next() {
			var sid string
			var raw []byte
			if e = rows.Scan(&sid, &raw); e != nil {
				rows.Close()
				return e
			}
			v.rawHashes[sid] = fmt.Sprintf("%x", sha256.Sum256(raw))
			if !selected[sid] {
				for _, id := range v.ids {
					if bytes.Contains(raw, []byte(id)) {
						rows.Close()
						return failure("unselected_summary_restore_reference")
					}
				}
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		v.before, e = logicalHash(ctx, db)
		if e != nil {
			return e
		}
		if _, e = db.ExecContext(ctx, "PRAGMA secure_delete=ON"); e != nil {
			return e
		}
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if edges {
			for _, id := range v.ids {
				if _, e = tx.ExecContext(ctx, "DELETE FROM conversation_parents WHERE conversation_id=?", id); e != nil {
					return e
				}
			}
		}
		if search {
			for _, id := range v.ids {
				if _, e = tx.ExecContext(ctx, "DELETE FROM conversations_fts WHERE conversation_id=?", id); e != nil {
					return e
				}
			}
			if _, e = tx.ExecContext(ctx, "INSERT INTO conversations_fts(conversations_fts) VALUES('rebuild')"); e != nil {
				return e
			}
		}
		for _, id := range v.ids {
			if _, e = tx.ExecContext(ctx, "DELETE FROM conversation_summaries WHERE conversation_id=?", id); e != nil {
				return e
			}
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		for _, stmt := range []string{"PRAGMA wal_checkpoint(TRUNCATE)", "PRAGMA journal_mode=DELETE", "VACUUM"} {
			if _, e = db.ExecContext(ctx, stmt); e != nil {
				return e
			}
		}
		v.after, e = logicalHash(ctx, db)
		if e == nil && capture {
			st, err := os.Stat(copyPath)
			if err != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > maxFile {
				return failure("database_budget_exceeded")
			}
			v.replacement, e = os.ReadFile(copyPath)
			if e == nil && int64(len(v.replacement)) != st.Size() {
				return failure("database_changed")
			}
		}
		return e
	})
	return v, e
}
func checkTrajectory(root, id string, chosen bool, ids []string) error {
	path := join(root, "conversations", id+".db")
	return ReadReplica(path, func(ctx context.Context, db *sql.DB) error {
		actual, e := objects(ctx, db)
		if e != nil {
			return e
		}
		if !sameSchema(actual, trajectorySchema) {
			return failure("database_schema_unqualified")
		}
		var ok string
		if e = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&ok); e != nil || ok != "ok" {
			return failure("database_corrupt")
		}
		rows, e := db.QueryContext(ctx, "SELECT * FROM trajectory_meta")
		if e != nil {
			return e
		}
		var identifier, owner string
		var version, other any
		if !rows.Next() || rows.Scan(&identifier, &owner, &version, &other) != nil || rows.Next() || rows.Err() != nil || !validID.MatchString(identifier) || owner != id || version != int64(4) {
			rows.Close()
			return failure("session_identity_mismatch")
		}
		rows.Close()
		if _, ok := other.(int64); !ok {
			return failure("session_identity_mismatch")
		}
		var count int
		for _, query := range []string{"SELECT count(*) FROM parent_references", "SELECT count(*) FROM steps WHERE has_subtrajectory IS NOT 0"} {
			if e = db.QueryRowContext(ctx, query).Scan(&count); e != nil {
				return e
			}
			if count != 0 {
				return failure("opaque_trajectory_relationship")
			}
		}
		if chosen {
			return nil
		}
		// An unselected record may refer back to selected data inside serialized
		// step/generation fields. Unknown nonempty payloads block this first slice.
		for _, table := range []string{"steps", "gen_metadata"} {
			if e = db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); e != nil {
				return e
			}
			if count != 0 {
				return failure("unselected_trajectory_payload_unqualified")
			}
		}
		for _, table := range []string{"trajectory_metadata_blob", "executor_metadata", "battle_mode_infos"} {
			if e = tableRecords(ctx, db, table, "", func(v []any) error {
				for _, cell := range v {
					var raw []byte
					switch a := cell.(type) {
					case string:
						raw = []byte(a)
					case []byte:
						raw = a
					}
					if refers(raw, ids) {
						return failure("unselected_trajectory_restore_reference")
					}
				}
				return nil
			}); e != nil {
				return e
			}
		}
		return nil
	})
}
