package frontrecords

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"math"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

// The frozen WorkBuddy writer hashes an online backup with three mutable
// SQLite header fields cleared.
func buddyPageDigest(root, path string) (string, error) {
	if path != filepath.Join(root, "workbuddy.db") {
		return "", errors.New("invalid WorkBuddy database binding")
	}
	raw, e := native.SQLiteBackupImage(root, path, 128<<20)
	if e != nil || len(raw) < 100 || string(raw[:16]) != "SQLite format 3\x00" {
		return "", errors.New("workbuddy_database_unverified")
	}
	clear(raw[18:20])
	clear(raw[24:28])
	clear(raw[92:100])
	return sha(raw), nil
}

type officeDigest struct {
	h           hash.Hash
	bytes, rows int
}

func (s *officeDigest) field(v any) error {
	var prefix byte
	var data []byte
	switch t := v.(type) {
	case nil:
		prefix = 'n'
	case string:
		prefix = 's'
		data = []byte(t)
	case []byte:
		prefix = 'b'
		data = t
	case int64:
		prefix = 'i'
		data = strconv.AppendInt(nil, t, 10)
	case float64:
		prefix = 'f'
		data = binary.BigEndian.AppendUint64(nil, math.Float64bits(t))
	default:
		return errors.New("office_database_value_unverified")
	}
	s.bytes += len(data) + 1
	if s.bytes > 512<<20 {
		return errors.New("office_database_budget_exceeded")
	}
	s.h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(data)+1)))
	s.h.Write([]byte{prefix})
	s.h.Write(data)
	return nil
}

func sqlName(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

var withoutRowID = regexp.MustCompile(`(?i)\bWITHOUT\s+ROWID\b`)

func officeTableRows(ctx context.Context, tx *sql.Tx, s *officeDigest, name, ddl string) error {
	return digestTableRows(ctx, tx, s, name, ddl, "*", "")
}

func digestTableRows(ctx context.Context, tx *sql.Tx, s *officeDigest, name, ddl, projection, filter string) error {
	if e := s.field(name); e != nil {
		return e
	}
	if e := s.field(ddl); e != nil {
		return e
	}
	order := "rowid"
	if withoutRowID.MatchString(ddl) {
		keys := []string{}
		if e := query(ctx, tx, "SELECT name FROM pragma_table_info(?) WHERE pk>0 ORDER BY pk", func(m doc) error {
			keys = append(keys, sqlName(text(m["name"])))
			return nil
		}, name); e != nil {
			return e
		}
		if len(keys) == 0 {
			return errors.New("office_primary_key_unverified")
		}
		order = strings.Join(keys, ",")
	}
	rows, e := tx.QueryContext(ctx, "SELECT "+projection+" FROM "+sqlName(name)+filter+" ORDER BY "+order)
	if e != nil {
		return e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return e
	}
	values, args := make([]any, len(cols)), make([]any, len(cols))
	for i := range values {
		args[i] = &values[i]
	}
	for rows.Next() {
		s.rows++
		if s.rows > 400000 {
			return errors.New("office_database_budget_exceeded")
		}
		if e = rows.Scan(args...); e != nil {
			return e
		}
		if e = s.field(int64(len(cols))); e != nil {
			return e
		}
		for _, v := range values {
			if e = s.field(v); e != nil {
				return e
			}
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	return s.field(nil)
}

func qualifiedLogicalDigest(root, path string, qualify func(context.Context, *sql.Tx) error) (string, error) {
	s := officeDigest{h: sha256.New()}
	e := native.ReadOnlySQLite(root, path, func(ctx context.Context, tx *sql.Tx) error {
		if e := qualify(ctx, tx); e != nil {
			return e
		}
		var tables [][2]string
		if e := query(ctx, tx, "SELECT name,sql FROM sqlite_master WHERE type='table' ORDER BY name", func(row doc) error {
			tables = append(tables, [2]string{text(row["name"]), text(row["sql"])})
			return nil
		}); e != nil {
			return e
		}
		for _, t := range tables {
			if e := officeTableRows(ctx, tx, &s, t[0], t[1]); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	return hex.EncodeToString(s.h.Sum(nil)), nil
}

// Read the original storage-qualified approvals and cumulative journal. No
// live database or recovery directory is ever opened for writing by this path.
func historicalObservation(p doc, opts options, verb string) (any, int, bool) {
	client := text(p["scope"].(doc)["client"])
	id := text(p["operation_id"])
	result, statusCode := legacy.Run([]string{"operation", "status"}, opts)
	d, ok := result.(doc)
	if !ok {
		return nil, 0, false
	}
	d["command"], d["subcommand"] = "operation", verb
	if verb == "apply" {
		d["command"] = "delete"
	}
	goal := text(d["goal_status"])
	d["historical_goal_status"] = goal
	if d["plan_sha256"] != p["plan_sha256"] || last(opts, "operation_id") != "" && last(opts, "operation_id") != id {
		d["blockers"] = []doc{previewBlock("integrated_approval_mismatch", "The original plan and requested operation do not match.")}
		d["goal_status"] = "blocked"
		d["goal_satisfied"] = false
		return d, 3, true
	}
	evs, e := historyActions(p, client)
	if e != nil {
		d["blockers"] = []doc{previewBlock("integrated_original_scope_unverified", e.Error())}
		d["goal_status"], d["goal_satisfied"] = "unknown", false
		return d, 1, true
	}
	if goal == "unknown" {
		batches, _ := p["child_batches"].([]any)
		for _, raw := range batches {
			b, _ := raw.(doc)
			child, err := legacy.ChildDocument(p, b)
			if err == nil {
				m, s := legacy.ContendedBatchFacts(text(b["location"]), text(child["operation_id"]), text(child["plan_sha256"]))
				d["modified"] = m || d["modified"] == true
				d["mutation_started"] = s || d["mutation_started"] == true
			}
		}
	}
	if verb == "status" {
		return d, statusCode, true
	}
	d["goal_status"], d["goal_satisfied"] = "unknown", false
	if verb == "apply" && d["mutation_started"] != true && d["modified"] != true {
		d["goal_status"] = "blocked"
	}
	if verb == "apply" && last(opts, "authorized_plan_sha256") != p["plan_sha256"] {
		d["blockers"] = []doc{previewBlock("integrated_approval_mismatch", "The supplied digest differs from the original approval.")}
		return d, 3, true
	}
	observations := []doc{}
	seen := map[string]bool{}
	for _, ev := range evs {
		root := text(ev["root"])
		path := text(ev["database"])
		bound, _ := ev["database_file"].(doc)
		before, after := text(ev["database_sha256"]), text(ev["after_database_sha256"])
		if client == "qwenwork" {
			db, _ := ev["database"].(doc)
			root = text(ev["profile_root"])
			path = filepath.Join(root, "data", "agents.db")
			if db["root"] != root || db["relative"] != "data/agents.db" {
				continue
			}
			bound = db
			before, after = text(db["before_sha256"]), text(db["after_sha256"])
		} else if path != filepath.Join(root, "workbuddy.db") {
			continue
		}
		if hostfs.Local(root) == "" || seen[path] {
			continue
		}
		seen[path] = true
		view := doc{"database": path, "database_state": "unverified", "original_file_identity": false}
		if client == "qwenwork" {
			view["app_binding_state"] = "not_in_original_approval"
		}
		observations = append(observations, view)
		orig, ok := bound["identity"].([]any)
		current, found := fileIdentity(path, "file")
		if !ok || !found || len(orig) != 2 || !slicesEqualID(current, orig) {
			continue
		}
		view["original_file_identity"] = true
		var h string
		var startup doc
		var chats map[string]string
		if client == "workbuddy" {
			h, e = buddyPageDigest(root, path)
			if e == nil {
				startup = observeBuddyStartup(root)
			}
		} else {
			h, chats, e = officeOriginalChats(root, path, bound)
		}
		if e != nil {
			continue
		}
		end, ok := fileIdentity(path, "file")
		if !ok || !slicesEqualID(current, end) {
			view["original_file_identity"] = false
			continue
		}
		view["database_state"] = "changed"
		if startup != nil {
			view["startup_merge"] = startup
		}
		if chats != nil {
			view["selected_chats"] = chats
		}
		switch {
		case h == before && h == after:
			view["database_state"] = "unchanged_in_both"
		case h == before:
			view["database_state"] = "before"
		case h == after:
			view["database_state"] = "after"
		}
	}
	d["database_observations"] = observations
	d["blockers"] = []doc{previewBlock(client+"_original_closure_unverified", "The original journal and database are reported separately. SDK files, UI recovery and writer ownership remain prerequisites for settling the full operation.")}
	if d["goal_status"] == "blocked" {
		return d, 3, true
	}
	return d, 1, true
}

func slicesEqualID(a, b []any) bool {
	x, e := legacy.CanonicalJSON(a)
	if e != nil {
		return false
	}
	y, e := legacy.CanonicalJSON(b)
	return e == nil && reflect.DeepEqual(x, y)
}
