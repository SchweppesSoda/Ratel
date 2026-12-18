// Package cindyrecords inventories Cindy frontend references without starting a provider.
package cindyrecords

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type doc = map[string]any
type binding struct {
	database, root, home, id, engine, kind, host, key                      string
	handle, foreign, status, cwd, updated, boundary, created, rewind       any
	sessionSchema, sessionHash, messageSchema, messageHash, messageContent string
	source, sessionCreated, parent                                         any
	agyProviderID                                                          string
}

const maxRows = 20000

func localAgyPlugin(row doc) bool {
	device, hasDevice := row["agent_device_id"]
	ssh, hasSSH := row["remote_host_id"]
	if row["agent_kind"] != "acp" || !hasDevice || !hasSSH || device != nil || ssh != nil {
		return false
	}
	switch row["provider_id"] {
	case "acp-plugin:_ns__local__agy-acp:agy", "acp-plugin:_root__cindy-antigravity-acp:agy":
		return true
	}
	return false
}

func bad(message string) error { return errors.New(message) }
func str(v any) string         { s, _ := v.(string); return s }
func optional(v any, label string) (any, error) {
	if v == nil {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("%s is not text", label)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if len(s) > 65536 || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return nil, bad("Cindy metadata is not bounded text")
	}
	return s, nil
}
func required(v any, label string) (string, error) {
	a, e := optional(v, label)
	if e != nil {
		return "", e
	}
	if a == nil {
		return "", fmt.Errorf("%s contains an invalid value", label)
	}
	return a.(string), nil
}
func number(v any, label string) (any, error) {
	if v == nil {
		return nil, nil
	}
	if _, ok := v.(int64); !ok {
		return nil, fmt.Errorf("%s is not an integer", label)
	}
	return v, nil
}
func sum(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }
func jsonHash(v any) (string, error) {
	b, e := legacy.CanonicalJSON(v)
	if e != nil {
		return "", e
	}
	return "sha256:" + sum(b), nil
}
func sqliteValue(v any) (any, error) {
	switch a := v.(type) {
	case []byte:
		return doc{"type": "blob", "base64": base64.StdEncoding.EncodeToString(a)}, nil
	case float64:
		if math.IsInf(a, 0) || math.IsNaN(a) {
			return nil, bad("Cindy fingerprint contains a nonfinite value")
		}
		n := strconv.FormatFloat(a, 'g', -1, 64)
		if !strings.ContainsAny(n, ".eE") {
			n += ".0"
		}
		return json.Number(n), nil
	case string:
		if !utf8.ValidString(a) {
			return nil, bad("Cindy fingerprint contains invalid text")
		}
	}
	return v, nil
}
func scan(ctx context.Context, db *sql.DB, query string, fn func(doc, []string) error) error {
	rows, e := db.QueryContext(ctx, query)
	if e != nil {
		return bad("Could not read Cindy native references")
	}
	defer rows.Close()
	names, e := rows.Columns()
	if e != nil || len(names) > 512 {
		return bad("Could not qualify Cindy table columns")
	}
	for n := 0; rows.Next(); n++ {
		if n >= maxRows {
			return bad("Cindy row budget exceeded")
		}
		vals, ptr := make([]any, len(names)), make([]any, len(names))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			return e
		}
		row := doc{}
		for i, name := range names {
			switch v := vals[i].(type) {
			case []byte:
				if len(v) > 16<<20 {
					return bad("Cindy row budget exceeded")
				}
			case string:
				if len(v) > 16<<20 {
					return bad("Cindy row budget exceeded")
				}
			}
			row[name] = vals[i]
		}
		if e = fn(row, names); e != nil {
			return e
		}
	}
	return rows.Err()
}
func schema(ctx context.Context, db *sql.DB, table string, needs []string) (string, error) {
	var kind, ddl string
	e := db.QueryRowContext(ctx, "SELECT type,sql FROM sqlite_master WHERE name=?", table).Scan(&kind, &ddl)
	if errors.Is(e, sql.ErrNoRows) && table == "messages" {
		return "", nil
	}
	if e != nil || kind != "table" || strings.Contains(strings.ToUpper(ddl), "VIRTUAL TABLE") {
		return "", bad("Could not read Cindy native references")
	}
	fields := []doc{}
	found := map[string]bool{}
	// table is selected internally from the two fixed Cindy table names.
	e = scan(ctx, db, "PRAGMA table_xinfo("+table+")", func(r doc, _ []string) error {
		n := str(r["name"])
		if n == "" || found[n] || r["hidden"] != int64(0) {
			return bad("Could not qualify Cindy table columns")
		}
		found[n] = true
		fields = append(fields, doc{"cid": r["cid"], "name": n, "type": str(r["type"]), "notnull": r["notnull"] != int64(0), "default": r["dflt_value"], "pk": r["pk"]})
		return nil
	})
	if e != nil {
		return "", e
	}
	for _, n := range needs {
		if !found[n] {
			return "", bad("Could not read Cindy native references")
		}
	}
	return jsonHash(fields)
}
func fingerprint(r doc, names []string) (string, error) {
	values := make([]doc, 0, len(names))
	for _, n := range names {
		v, e := sqliteValue(r[n])
		if e != nil {
			return "", e
		}
		values = append(values, doc{"name": n, "value": v})
	}
	return jsonHash(values)
}
func owner(row, payload doc, relocated bool) (string, error) {
	ssh, device := row["remote_host_id"], row["agent_device_id"]
	if ssh != nil {
		if device != nil || payload != nil {
			return "unknown", nil
		}
		s, e := required(ssh, "sessions.remote_host_id")
		return "ssh:" + s, e
	}
	if payload != nil {
		v, set := payload["fromAgentDeviceId"]
		if !set {
			if relocated || device != nil {
				return "unknown", nil
			}
			return "local", nil
		}
		device = v
	}
	if device == nil {
		return "local", nil
	}
	s, e := required(device, "agent device ID")
	if e != nil {
		return "", e
	}
	if strings.HasPrefix(s, "share:") {
		return s, nil
	}
	return "device:" + s, nil
}
func engine(kind string) string {
	switch kind {
	case "cc":
		return "claude"
	case "pi", "codex":
		return kind
	}
	return "unsupported:" + kind
}

type sessionRow struct {
	row      doc
	id, hash string
}

func readDatabase(path, root, home string) ([]binding, error) {
	return readCheckedDatabase(path, root, home, nil)
}

func readCheckedDatabase(path, root, home string, check func(context.Context, *sql.DB) error) ([]binding, error) {
	items := []binding{}
	err := agy.ReadReplica(path, func(ctx context.Context, db *sql.DB) error {
		if check != nil {
			if err := check(ctx, db); err != nil {
				return err
			}
		}
		if _, e := db.ExecContext(ctx, "PRAGMA query_only=ON"); e != nil {
			return e
		}
		ss, e := schema(ctx, db, "sessions", []string{"id", "sdk_session_id", "status", "agent_kind"})
		if e != nil {
			return e
		}
		ms, e := schema(ctx, db, "messages", []string{"id", "session_id", "role", "content", "created_at", "rewind_at"})
		if e != nil {
			return e
		}
		sessions := map[string]sessionRow{}
		current := func(s sessionRow, kind string, handle any, host string) (binding, error) {
			r := s.row
			b := binding{database: path, root: root, home: home, id: s.id, sessionHash: s.hash, sessionSchema: ss, kind: kind, engine: engine(kind), host: host, source: r["source"], sessionCreated: r["created_at"], parent: r["parent_session_id"]}
			var err error
			b.status, err = optional(r["status"], "sessions.status")
			if err != nil {
				return b, err
			}
			b.cwd, err = optional(r["working_dir"], "sessions.working_dir")
			if err != nil {
				return b, err
			}
			b.updated, err = number(r["updated_at"], "sessions.updated_at")
			if host == "local" {
				b.handle = handle
			} else {
				b.foreign = handle
			}
			return b, err
		}
		e = scan(ctx, db, "SELECT * FROM sessions ORDER BY id", func(r doc, names []string) error {
			id, e := required(r["id"], "sessions.id")
			if e != nil {
				return e
			}
			if _, dup := sessions[id]; dup {
				return bad("sessions.id is duplicated")
			}
			kind, e := required(r["agent_kind"], "sessions.agent_kind")
			if e != nil {
				return e
			}
			h, e := fingerprint(r, names)
			if e != nil {
				return e
			}
			s := sessionRow{r, id, h}
			sessions[id] = s
			handle, e := optional(r["sdk_session_id"], "sessions.sdk_session_id")
			if e != nil {
				return e
			}
			host, e := owner(r, nil, false)
			if e != nil {
				return e
			}
			b, e := current(s, strings.ToLower(kind), handle, host)
			if e != nil {
				return e
			}
			if localAgyPlugin(r) && (b.source == "desktop" || b.source == "side-chat") {
				b.engine = "antigravity"
				b.agyProviderID = str(r["provider_id"])
			}
			items = append(items, b)
			return nil
		})
		if e != nil || ms == "" {
			return e
		}
		seen, relocated := map[string]bool{}, map[string]bool{}
		return scan(ctx, db, "SELECT * FROM messages WHERE role='agent_switch' ORDER BY created_at DESC,rowid DESC", func(row doc, names []string) error {
			sid, e := required(row["session_id"], "messages.session_id")
			if e != nil {
				return e
			}
			s, ok := sessions[sid]
			if !ok {
				return bad("agent_switch row refers to a missing Cindy session")
			}
			raw, ok := row["content"].(string)
			if !ok {
				return bad("agent_switch content is not JSON text")
			}
			v, e := hostfs.DecodeJSON([]byte(raw))
			if e != nil {
				return bad("agent_switch content is malformed JSON")
			}
			payload, ok := v.(doc)
			if !ok {
				return bad("agent_switch content is not a JSON object")
			}
			mid, e := required(row["id"], "messages.id")
			if e != nil {
				return e
			}
			if seen[mid] {
				return bad("messages.id is duplicated")
			}
			seen[mid] = true
			k, e := required(payload["fromAgentKind"], "agent_switch.fromAgentKind")
			if e != nil {
				return e
			}
			id, e := optional(payload["fromSdkSessionId"], "agent_switch.fromSdkSessionId")
			if e != nil {
				return e
			}
			if _, moved := payload["toAgentDeviceId"]; moved || payload["fromAgentDeviceId"] != nil {
				relocated[sid] = true
			}
			host, e := owner(s.row, payload, relocated[sid])
			if e != nil {
				return e
			}
			if host == "local" && id == nil {
				return nil
			}
			b, e := current(s, strings.ToLower(k), id, host)
			if e != nil {
				return e
			}
			b.boundary = mid
			b.created, e = number(row["created_at"], "messages.created_at")
			if e != nil {
				return e
			}
			b.rewind, e = number(row["rewind_at"], "messages.rewind_at")
			if e != nil {
				return e
			}
			b.messageSchema = ms
			b.messageHash, e = fingerprint(row, names)
			if e != nil {
				return e
			}
			b.messageContent = "sha256:" + sum([]byte(raw))
			items = append(items, b)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.id != b.id {
			return a.id < b.id
		}
		if (a.boundary == nil) != (b.boundary == nil) {
			return a.boundary == nil
		}
		ta, _ := a.created.(int64)
		tb, _ := b.created.(int64)
		if ta != tb {
			return ta < tb
		}
		return str(a.boundary) < str(b.boundary)
	})
	return items, nil
}
func canonical(p string) string {
	if phys, e := legacy.PhysicalPath(p); e == nil {
		return phys
	}
	return filepath.Clean(p)
}
