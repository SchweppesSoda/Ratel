package cindyrecords

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const controllerOnly = "cindy_controller_only"
const controllerFamily = "delete_frontend_session"
const witnessType = "ratel.cindy-controller-sqlite.v1"

type controllerSnapshot struct {
	database, profile, id    string
	proof, evidence, witness doc
	messages                 []string
	present                  bool
}
type controllerDB interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func cindyHash(v any) (string, error) {
	b, e := legacy.CanonicalJSON(v)
	if e != nil {
		return "", e
	}
	return sum(b), nil
}
func sameCindy(a, b any) bool {
	x, e := cindyHash(a)
	y, f := cindyHash(b)
	return e == nil && f == nil && x == y
}
func countStrings(v []string) string {
	h := sha256.New()
	for _, s := range v {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
func cindyID(path, kind string) ([]any, error) {
	if hostfs.Local(path) == "" || filepath.Clean(path) != path {
		return nil, bad("cindy_controller_physical_path_required")
	}
	o := hostfs.NewProbe().Inspect(path, "Cindy", kind)
	if o.Status != "present" || o.Info == nil {
		return nil, bad("cindy_controller_physical_path_required")
	}
	id, ok := hostfs.Identity(path, o.Info)
	if !ok || kind == "file" && id.Links != 1 {
		return nil, bad("cindy_controller_physical_identity_unavailable")
	}
	return []any{id.Device, json.Number(id.File)}, nil
}
func controllerIDs(database, profile string) (string, string, error) {
	file, e := cindyID(database, "file")
	if e != nil {
		return "", "", e
	}
	dir, e := cindyID(profile, "dir")
	if e != nil {
		return "", "", e
	}
	host, e := os.Hostname()
	if e != nil || host == "" {
		return "", "", bad("cindy_controller_hostname_unavailable")
	}
	dbID, e := cindyHash([]any{host, "cindy", legacy.PathSpelling(database), file, nil})
	if e != nil {
		return "", "", e
	}
	profileID, e := cindyHash([]any{legacy.PathSpelling(profile), dir[0], dir[1]})
	return dbID, profileID, e
}

func queryCindy(ctx context.Context, db controllerDB, q string, args []any, apply func(doc, []string) error) error {
	rows, e := db.QueryContext(ctx, q, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil || len(cols) > 512 {
		return bad("cindy_controller_column_budget_exceeded")
	}
	for n := 0; rows.Next(); n++ {
		if n >= maxRows {
			return bad("cindy_controller_row_budget_exceeded")
		}
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range cols {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			return e
		}
		row := doc{}
		for i, k := range cols {
			switch val := vals[i].(type) {
			case []byte:
				if len(val) > 16<<20 {
					return bad("cindy_controller_value_budget_exceeded")
				}
			case string:
				if len(val) > 16<<20 {
					return bad("cindy_controller_value_budget_exceeded")
				}
			}
			row[k] = vals[i]
		}
		if e = apply(row, cols); e != nil {
			return e
		}
	}
	return rows.Err()
}
func quoteCol(s string) string { return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\"" }

type controllerTables struct {
	names     []string
	byName    map[string]bool
	schemaSHA string
	packaged  bool
}

var tableName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,100}$")
var sessionDirect = map[string]string{"messages": "session_id", "messages_fts": "session_id", "media_refs": "origin_session_id", "skill_usage_sources": "session_id", "skill_usage_exposures": "session_id", "ghost_cards": "session_id"}

func inspectControllerSchema(ctx context.Context, db controllerDB) (controllerTables, error) {
	schema, err := legacy.ReadCindySchema(ctx, db)
	if err != nil {
		return controllerTables{}, err
	}
	return controllerSchema(ctx, db, schema)
}

func controllerSchema(ctx context.Context, db controllerDB, schema legacy.CindySchema) (controllerTables, error) {
	t := controllerTables{byName: map[string]bool{}, schemaSHA: schema.Digest}
	for _, r := range schema.Definitions {
		name := r[1]
		if !tableName.MatchString(name) {
			return t, bad("cindy_controller_schema_unqualified")
		}
		switch r[0] {
		case "index":
			continue
		case "table":
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(r[3])), "CREATE VIRTUAL") || name == "auto_review_projections" || name == "chat_messages_vec_v1" {
				return t, bad("cindy_controller_virtual_or_projection_unqualified")
			}
			t.byName[name] = true
			t.names = append(t.names, name)
		default:
			return t, bad("cindy_controller_trigger_or_view_unqualified")
		}
	}
	if !t.byName["sessions"] || !t.byName["messages"] {
		return t, bad("cindy_controller_tables_missing")
	}
	if t.byName["review_start_receipts"] {
		return t, bad("cindy_controller_review_receipt_schema_unqualified")
	}
	for _, n := range t.names {
		e := queryCindy(ctx, db, "PRAGMA table_xinfo("+quoteCol(n)+")", nil, func(r doc, _ []string) error {
			if r["hidden"] != int64(0) {
				return bad("cindy_controller_generated_column_unqualified")
			}
			return nil
		})
		if e != nil {
			return t, e
		}
		e = queryCindy(ctx, db, "PRAGMA foreign_key_list("+quoteCol(n)+")", nil, func(r doc, _ []string) error {
			parent, from, to, del, update := str(r["table"]), str(r["from"]), str(r["to"]), str(r["on_delete"]), str(r["on_update"])
			if update != "NO ACTION" && update != "RESTRICT" {
				return bad("cindy_controller_foreign_update_unqualified")
			}
			if del == "NO ACTION" || del == "RESTRICT" {
				return nil
			}
			if parent == "sessions" && (to == "id" || to == "") {
				if from == "session_id" && n == "messages" && del == "CASCADE" {
					return nil
				}
				if del == "SET NULL" && (n == "sessions" && from == "parent_session_id" || n == "schedule_runs" && from == "session_id") {
					return nil
				}
				if del == "CASCADE" && sessionDirect[n] == from {
					return nil
				}
			}
			return bad("cindy_controller_foreign_action_unqualified")
		})
		if e != nil {
			return t, e
		}
	}
	return t, nil
}
func cindySessionSchema(ctx context.Context, db controllerDB) (string, error) {
	fields := []doc{}
	cols := map[string]bool{}
	e := queryCindy(ctx, db, "PRAGMA table_xinfo(sessions)", nil, func(r doc, _ []string) error {
		k := str(r["name"])
		if k == "" || cols[k] || r["hidden"] != int64(0) {
			return bad("cindy_controller_sessions_schema_unqualified")
		}
		cols[k] = true
		fields = append(fields, doc{"cid": r["cid"], "name": k, "type": str(r["type"]), "notnull": r["notnull"] != int64(0), "default": r["dflt_value"], "pk": r["pk"]})
		return nil
	})
	if e != nil {
		return "", e
	}
	for _, k := range []string{"id", "status", "sdk_session_id", "agent_kind"} {
		if !cols[k] {
			return "", bad("cindy_controller_sessions_schema_unqualified")
		}
	}
	return jsonHash(fields)
}
func checkedTurn(r doc) error {
	var clocks [3]int64
	for i, k := range []string{"active_turn_started_at", "last_turn_ended_at", "cleared_at"} {
		if v := r[k]; v != nil {
			t, ok := v.(int64)
			if !ok || t < 0 {
				return bad("cindy_ssh_turn_state_unverified")
			}
			clocks[i] = t
		}
	}
	if clocks[0] > clocks[1] && clocks[0] > clocks[2] {
		return bad("cindy_ssh_turn_unfinished")
	}
	return nil
}
func controllerState(ctx context.Context, db controllerDB, database, profile, sid, dbID, profileID string, allowAbsent bool) (controllerSnapshot, error) {
	t, e := inspectControllerSchema(ctx, db)
	if e != nil {
		return controllerSnapshot{}, e
	}
	return sessionState(ctx, db, t, database, profile, sid, dbID, profileID, allowAbsent, "", "")
}

// The remote controller and the local joint writer share the retained-row
// proof. Only the latter supplies an independently qualified native ID.
func sessionState(ctx context.Context, db controllerDB, t controllerTables, database, profile, sid, dbID, profileID string, allowAbsent bool, localNative, localEngine string) (controllerSnapshot, error) {
	s := controllerSnapshot{database: database, profile: profile, id: sid}
	schemaSHA, e := cindySessionSchema(ctx, db)
	if e != nil {
		return s, e
	}
	var selected doc
	var cols []string
	e = queryCindy(ctx, db, "SELECT * FROM sessions WHERE id=?", []any{sid}, func(row doc, names []string) error {
		if selected != nil || row["id"] != sid {
			return bad("cindy_controller_exact_task_required")
		}
		selected = row
		cols = names
		return nil
	})
	if e != nil {
		return s, e
	}
	if selected == nil && !allowAbsent {
		return s, bad("cindy_controller_only_exact_remote_task_required")
	}
	s.present = selected != nil
	if t.packaged && t.byName["review_start_receipts"] {
		// The source FK cascades, while child_id is an independently assigned
		// session ID with no FK. Protect retained reviewers in both directions.
		var linked bool
		e = db.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM review_start_receipts r
			WHERE r.child_id = ?
			   OR (r.source_session_id = ? AND EXISTS (SELECT 1 FROM sessions s WHERE s.id = r.child_id))
		)`, sid, sid).Scan(&linked)
		if e != nil {
			return s, e
		}
		if linked {
			return s, bad("cindy_joint_review_child_reference")
		}
	}
	counts := map[string]int{}
	msgSet := map[string]bool{}
	messageOwners := map[string]string{}
	e = queryCindy(ctx, db, "SELECT id,session_id FROM messages ORDER BY session_id,id", nil, func(r doc, _ []string) error {
		id := str(r["id"])
		owner := str(r["session_id"])
		if _, dup := messageOwners[id]; id == "" || owner == "" || dup {
			return bad("cindy_controller_message_identity_unqualified")
		}
		messageOwners[id] = owner
		if owner == sid {
			s.messages = append(s.messages, id)
			msgSet[id] = true
		}
		return nil
	})
	if e != nil {
		return s, e
	}
	if t.packaged {
		// The delete trigger resolves FTS rowids through messages_fts_rows.
		// A crossed mapping can target a retained search result even when
		// each logical record has a plausible session and message ID.
		var mismatched bool
		e = db.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM messages_fts f
			LEFT JOIN messages_fts_rows r ON r.fts_rowid = f.rowid
			LEFT JOIN messages m ON m.id = f.message_id
			WHERE r.message_id IS NOT f.message_id OR m.session_id IS NOT f.session_id
		)`).Scan(&mismatched)
		if e != nil {
			return s, e
		}
		if mismatched {
			return s, bad("cindy_joint_fts_mapping_unqualified")
		}
	}
	before, retained := map[string][]string{}, map[string][]string{}
	for _, table := range t.names {
		before[table] = []string{}
		retained[table] = []string{}
		withoutRowID := t.packaged && (table == "hook_group_messages_fts_config" || table == "hook_group_messages_fts_idx")
		projection := "_rowid_ AS __ratel_physical_rowid,*"
		if withoutRowID {
			projection = "*"
		}
		e = queryCindy(ctx, db, "SELECT "+projection+" FROM "+quoteCol(table), nil, func(r doc, cols []string) error {
			if _, ok := r["__ratel_physical_rowid"].(int64); !ok && !withoutRowID {
				return bad("cindy_controller_rowid_unqualified")
			}
			for _, name := range cols[1:] {
				if strings.EqualFold(name, "__ratel_physical_rowid") || strings.EqualFold(name, "_rowid_") {
					return bad("cindy_controller_rowid_unqualified")
				}
			}
			owned := false
			switch table {
			case "sessions":
				owned = r["id"] == sid
				if r["parent_session_id"] == sid && !owned {
					return bad("cindy_controller_task_has_children")
				}
			case "messages_fts":
				owned = r["session_id"] == sid
				if msg := str(r["message_id"]); msg == "" || owned != msgSet[msg] && (owned || msgSet[msg]) {
					return bad("cindy_controller_fts_ownership_unqualified")
				}
			case "messages_fts_rows":
				owned = msgSet[str(r["message_id"])]
			case "review_start_receipts":
				owned = t.packaged && r["source_session_id"] == sid
			case "auto_review_projections":
				// The two session FKs independently invalidate this derived
				// projection. Other (session, lead) pairs must survive intact.
				owned = t.packaged && (r["session_id"] == sid || r["lead_id"] == sid)
			case "embedding_jobs":
				owned = msgSet[str(r["source_id"])]
				if owned && t.packaged {
					return bad("cindy_joint_embedding_requires_vector_writer")
				}
				if owned && r["vec_table"] != nil && r["vec_table"] != "" && r["vec_table"] != "chat_messages_vec_v1" {
					return bad("cindy_controller_vector_unqualified")
				}
			case "schedule_runs":
				if r["session_id"] == sid {
					return bad("cindy_controller_schedule_reference_unqualified")
				}
			case "video_settlements":
				if r["session_id"] == sid {
					return bad("cindy_joint_video_settlement_reference")
				}
			default:
				if col, ok := sessionDirect[table]; ok {
					owned = r[col] == sid
				}
			}
			if localNative != "" && !owned {
				for _, col := range cols {
					// Accounting survives session removal. It contains no
					// native locator and remains in the retained-row digest.
					if t.packaged && col == "session_id" && (table == "auxiliary_usage_receipts" || table == "daily_session_usage" || table == "plugin_usage_events") {
						continue
					}
					if (strings.HasSuffix(col, "session_id") && r[col] == sid) ||
						(strings.HasSuffix(col, "message_id") && msgSet[str(r[col])]) {
						if t.packaged && tableName.MatchString(table) && tableName.MatchString(col) {
							return bad("cindy_joint_unqualified_dependent_row:" + table + "." + col)
						}
						return bad("cindy_joint_unqualified_dependent_row")
					}
				}
			}
			if owned {
				counts[table]++
			}
			h, err := fingerprint(r, cols)
			if err != nil {
				return err
			}
			before[table] = append(before[table], h)
			if !owned {
				retained[table] = append(retained[table], h)
			}
			return nil
		})
		if e != nil {
			return s, e
		}
		sort.Strings(before[table])
		sort.Strings(retained[table])
	}
	pre, e := cindyHash(before)
	if e != nil {
		return s, e
	}
	post, e := cindyHash(retained)
	if e != nil {
		return s, e
	}
	s.witness = doc{"schema": witnessType, "schema_sha256": t.schemaSHA, "expected_rows_sha256": post, "original_rows_sha256": pre}
	if !s.present {
		return s, nil
	}
	if e = checkedTurn(selected); e != nil {
		return s, e
	}
	host, e := owner(selected, nil, false)
	if localNative != "" {
		bound := localEngine == "codex" && selected["agent_kind"] == "codex"
		if localEngine == "claude" {
			bound = engine(str(selected["agent_kind"])) == "claude"
		}
		if localEngine == "antigravity" {
			bound = localAgyPlugin(selected) && selected["source"] == "desktop"
		}
		pointer := selected["sdk_session_id"] == localNative
		if localEngine == "pi" {
			bound = selected["agent_kind"] == "pi" && filepath.IsAbs(localNative)
			pointer = pointer || selected["status"] == "deleted" && selected["sdk_session_id"] == nil
		}
		if e != nil || host != "local" || !bound || !pointer {
			return s, bad("cindy_joint_native_binding_changed")
		}
		switch selected["status"] {
		case "active", "archived", "deleted":
		default:
			return s, bad("cindy_joint_status_unqualified")
		}
		s.witness["session_schema_sha256"] = schemaSHA
		s.witness["message_ids_sha256"] = countStrings(s.messages)
		s.witness["owned_rows"] = counts
		return s, nil
	}
	if e != nil || host == "unknown" || !(strings.HasPrefix(host, "device:") || strings.HasPrefix(host, "share:") || strings.HasPrefix(host, "ssh:")) {
		return s, bad("cindy_controller_only_exact_remote_task_required")
	}
	backend := engine(str(selected["agent_kind"]))
	if backend != "pi" && backend != "claude" && backend != "codex" {
		return s, bad("cindy_controller_engine_unqualified")
	}
	status := str(selected["status"])
	if status != "deleted" && status != "active" && status != "archived" {
		return s, bad("cindy_controller_status_unqualified")
	}
	if native, ok := selected["sdk_session_id"].(string); !ok || native == "" || len(native) > 65536 {
		return s, bad("cindy_controller_remote_locator_unqualified")
	}
	s.proof = doc{"database": database, "database_id": dbID, "profile_root": profile, "profile_id": profileID, "session_id": sid, "completion_scope": controllerOnly, "execution_host": host, "engine": backend, "native_id": selected["sdk_session_id"]}
	if backend == "pi" && strings.HasPrefix(host, "device:") {
		owner := legacy.CindyOwnerDigest(database)
		if owner == "" || filepath.Dir(database) != profile {
			return s, bad("cindy_controller_account_unverified")
		}
		rel := "owners/" + owner[:20] + "/native-history-backups/" + sum([]byte(sid)) + ".backup"
		entry := hostfs.NewProbe().Entry(filepath.Join(profile, filepath.FromSlash(rel)))
		if entry.Status != "missing" {
			return s, bad("cindy_controller_checkpoint_requires_separate_qualification")
		}
		s.proof["backup"] = doc{"path": rel, "absent": true}
	}
	rowHash, e := fingerprint(selected, cols)
	if e != nil {
		return s, e
	}
	stableCols := []string{}
	for _, c := range cols {
		if c != "sdk_session_id" {
			stableCols = append(stableCols, c)
		}
	}
	stable, e := fingerprint(selected, stableCols)
	if e != nil {
		return s, e
	}
	s.evidence = doc{"schema_version": 1, "platform": "cindy", "operation": "delete_terminal_frontend_session", "database": database, "table": "sessions", "session_id": sid, "expected_status": status, "explicit_unbound_active": false, "explicitly_selected": true, "remote_native": s.proof, "session_schema_fingerprint": schemaSHA, "session_row_fingerprint": rowHash, "stable_session_row_fingerprint": stable, "expected_sdk_session_id": selected["sdk_session_id"], "schema_bundle_fingerprint": t.schemaSHA, "expected_message_count": len(s.messages), "message_id_fingerprint": countStrings(s.messages), "expected_fts_count": counts["messages_fts"], "expected_embedding_count": counts["embedding_jobs"], "expected_vector_count": 0, "expected_media_ref_count": counts["media_refs"], "expected_skill_source_count": counts["skill_usage_sources"], "expected_skill_exposure_count": counts["skill_usage_exposures"], "expected_ghost_card_count": counts["ghost_cards"], "auto_review_row_fingerprint": "", "exact": true}
	return s, nil
}

func readController(database, profile, sid string, absent bool) (controllerSnapshot, error) {
	var s controllerSnapshot
	dbID, profileID, e := controllerIDs(database, profile)
	if e != nil {
		return s, e
	}
	e = agy.ReadReplica(database, func(ctx context.Context, db *sql.DB) error {
		var seq int
		var alias, path string
		if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &alias, &path); err != nil || alias != "main" {
			return bad("cindy_controller_replica_path_unqualified")
		}
		raw, err := readControllerImage(path)
		if err != nil {
			return err
		}
		s, err = controllerState(ctx, db, database, profile, sid, dbID, profileID, absent)
		if err == nil {
			s.witness["original_file_sha256"] = sum(raw)
		}
		return err
	})
	if e != nil {
		return s, e
	}
	d, p, e := controllerIDs(database, profile)
	if e != nil || dbID != d || profileID != p {
		return s, bad("cindy_controller_database_changed")
	}
	return s, nil
}

func controllerError(e error) string {
	if e != nil && strings.HasPrefix(e.Error(), "cindy_") {
		return e.Error()
	}
	if errors.Is(e, sql.ErrNoRows) {
		return "cindy_controller_only_exact_remote_task_required"
	}
	return "cindy_controller_proof_unavailable"
}
