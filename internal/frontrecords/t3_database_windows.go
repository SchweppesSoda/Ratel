package frontrecords

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

const t3Receipts = "orchestration_command_receipts"
const t3Search = "orchestration_v2_message_search"
const t3Selected = " IN (SELECT id FROM temp.ratel_selected)"

type t3Change struct {
	table, predicate string
	count            int64
}

type t3Image struct {
	data  []byte
	proof doc
}

func t3Integrity(ctx context.Context, tx *sql.Tx) error {
	var message string
	if err := tx.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&message); err != nil || message != "ok" {
		return errors.New("t3code_database_corrupt")
	}
	return query(ctx, tx, "PRAGMA foreign_key_check", func(doc) error { return errors.New("t3code_relations_inconsistent") })
}

func rejectT3Rows(ctx context.Context, tx *sql.Tx, table, condition, reason string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+sqlName(table)+" WHERE "+condition+")").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return errors.New(reason)
	}
	return nil
}

// Pending scripts are product work. Startup replays them and the application
// acknowledges the pair (thread_id, settled_at); a reset owns neither action.
func t3Quiescent(ctx context.Context, tx *sql.Tx, tables map[string]string, reset bool) error {
	if _, ok := tables["pending_settle_scripts"]; ok {
		if err := rejectT3Rows(ctx, tx, "pending_settle_scripts", "thread_id"+t3Selected, "t3code_pending_settle_script"); err != nil {
			return err
		}
	}
	if err := rejectT3Rows(ctx, tx, "peer_environment_links", "1", "t3code_peer_environment_closure_unqualified"); err != nil {
		return err
	}
	if !reset {
		return nil
	}
	for _, check := range []struct{ table, allowed string }{
		{v2 + "runs", "'completed','interrupted','failed','cancelled','rolled_back'"},
		{v2 + "provider_sessions", "'stopped','error'"},
		{"projection_thread_sessions", "'stopped','error'"},
		{"provider_session_runtime", "'stopped','error'"},
		{"orchestration_v2_effect_outbox", "'succeeded','cancelled'"},
	} {
		if err := rejectT3Rows(ctx, tx, check.table, "status IS NULL OR status NOT IN ("+check.allowed+")", "t3code_database_reset_not_quiescent"); err != nil {
			return err
		}
	}
	for _, event := range []struct{ table, owner string }{
		{"orchestration_events", "stream_id"},
		{"orchestration_v2_events", "thread_id"},
	} {
		// A removed peer link does not retire a delegation in the event log.
		if err := rejectT3Rows(ctx, tx, event.table, event.owner+t3Selected+` AND
			(json_type(payload_json,'$.delegatedFrom')='object' OR json_type(payload_json,'$.remoteChild')='object')`,
			"t3code_peer_thread_closure_unqualified"); err != nil {
			return err
		}
	}
	return rejectT3Rows(ctx, tx, v2+"provider_sessions", "thread_id"+t3Selected+" AND provider_session_id LIKE 'provider-session:provider-instance:%:shared'", "t3code_shared_provider_session")
}

// Collect identifiers from the selected rows before checking surviving rows.
// References can veto an operation but never expand its deletion predicates.
func t3References(ctx context.Context, tx *sql.Tx, tables map[string]string, actions []t3Change, mode string, nativeIDs []string) error {
	if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE ratel_protected(id TEXT PRIMARY KEY NOT NULL)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO temp.ratel_protected SELECT id FROM temp.ratel_selected"); err != nil {
		return err
	}
	if len(nativeIDs) != 0 {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO temp.ratel_protected SELECT value FROM json_each(?)", string(python(nativeIDs, false))); err != nil {
			return err
		}
	}
	filters := map[string]string{}
	for _, action := range actions {
		filters[action.table] = action.predicate
	}
	if mode != t3Visits {
		for _, q := range []string{
			"SELECT run_id FROM " + v2 + "runs WHERE thread_id" + t3Selected,
			"SELECT provider_session_id FROM " + v2 + "provider_sessions WHERE thread_id" + t3Selected,
			"SELECT provider_session_id FROM " + v2 + "provider_session_bindings WHERE thread_id" + t3Selected,
			"SELECT json_extract(resume_cursor_json,'$.threadId') FROM provider_session_runtime WHERE thread_id" + t3Selected,
		} {
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO temp.ratel_protected "+q); err != nil {
				return err
			}
		}
		if strings.Contains(tables[v2+"threads"], "fork_run_ids_json") {
			if err := rejectT3Rows(ctx, tx, v2+"threads", `EXISTS (SELECT 1 FROM json_each(fork_run_ids_json) f
				WHERE NOT EXISTS (SELECT 1 FROM orchestration_v2_projection_runs r
				WHERE r.run_id=f.value AND r.thread_id`+t3Selected+"))", "t3code_shared_fork_history"); err != nil {
				return err
			}
		}
		for _, c := range actions {
			var payload bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name='payload_json')", c.table).Scan(&payload); err != nil {
				return err
			}
			if !payload {
				continue
			}
			q := "INSERT OR IGNORE INTO temp.ratel_protected SELECT j.atom FROM " + sqlName(c.table) +
				" AS x,json_tree(x.payload_json) j WHERE (" + c.predicate + ") AND j.key='nativeId' AND j.type='text' AND j.atom<>''"
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	for _, name := range sorted(tables) {
		external := strings.HasPrefix(name, "workflow_") || strings.HasPrefix(name, "scheduled_task") ||
			slices.Contains([]string{"agent_feedback", "task_folders", "layout_command_approvals"}, name)
		if !external && !strings.Contains(tables[name], "thread_id") && name != "orchestration_events" && name != t3Receipts && name != "projection_projects" {
			continue
		}
		var checks []string
		if err := query(ctx, tx, "SELECT name FROM pragma_table_info(?)", func(row doc) error {
			col := text(row["name"])
			value := "x." + sqlName(col)
			if mode == t3Joint {
				// Recovery keys and UUIDs can be embedded in compound or
				// JSON-escaped strings, including inside workflow metadata.
				checks = append(checks, "EXISTS(SELECT 1 FROM temp.ratel_protected p WHERE instr(lower(CAST("+value+" AS TEXT)),lower(p.id))>0)")
				if external || strings.HasSuffix(col, "_json") {
					checks = append(checks, "EXISTS(SELECT 1 FROM json_tree(CASE WHEN json_valid("+value+") THEN "+value+" END) j, temp.ratel_protected p WHERE instr(lower(j.atom),lower(p.id))>0 OR instr(lower(j.key),lower(p.id))>0)")
				}
				return nil
			}
			if external {
				checks = append(checks, "EXISTS(SELECT 1 FROM temp.ratel_protected p WHERE instr(CAST("+value+" AS TEXT),p.id)>0)")
			} else if strings.HasSuffix(col, "_id") || col == "run_key" {
				checks = append(checks, value+" IN (SELECT id FROM temp.ratel_protected)")
			}
			if external || strings.HasSuffix(col, "_json") {
				checks = append(checks, "EXISTS(SELECT 1 FROM json_tree(CASE WHEN json_valid("+value+") THEN "+value+" END) j WHERE j.atom IN (SELECT id FROM temp.ratel_protected) OR j.key IN (SELECT id FROM temp.ratel_protected))")
			}
			return nil
		}, name); err != nil {
			return err
		}
		if len(checks) == 0 {
			return errors.New("t3code_reference_columns_unverified")
		}
		condition := "(" + strings.Join(checks, " OR ") + ")"
		if filter := filters[name]; filter != "" {
			condition = "(" + filter + ") IS NOT TRUE AND " + condition
		}
		q := "SELECT EXISTS(SELECT 1 FROM " + sqlName(name) + " AS x WHERE " + condition + ")"
		var match bool
		if err := tx.QueryRowContext(ctx, q).Scan(&match); err != nil {
			return err
		}
		if match {
			if !external {
				return errors.New("t3code_unselected_restore_reference")
			}
			return errors.New("t3code_workflow_or_feedback_reference")
		}
	}
	return nil
}

func t3Changes(ctx context.Context, tx *sql.Tx, tables map[string]string, ids []string, mode string, nativeIDs ...string) ([]t3Change, error) {
	if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE ratel_selected(id TEXT PRIMARY KEY NOT NULL)"); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO temp.ratel_selected SELECT value FROM json_each(?)", string(python(ids, false))); err != nil {
		return nil, err
	}
	if err := t3Quiescent(ctx, tx, tables, mode != t3Visits); err != nil {
		return nil, err
	}
	if mode == t3Reset {
		var mismatch bool
		if err := tx.QueryRowContext(ctx, `WITH present AS (
            SELECT thread_id FROM projection_threads UNION SELECT thread_id FROM orchestration_v2_projection_threads)
            SELECT EXISTS(SELECT thread_id FROM present EXCEPT SELECT id FROM temp.ratel_selected)
            OR EXISTS(SELECT id FROM temp.ratel_selected EXCEPT SELECT thread_id FROM present)`).Scan(&mismatch); err != nil {
			return nil, err
		}
		if mismatch {
			return nil, errors.New("t3code_database_reset_requires_all_thread_ids")
		}
	}
	var actions []t3Change
	add := func(name, where string) error {
		var n int64
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+sqlName(name)+" WHERE "+where).Scan(&n); err != nil {
			return err
		}
		if n > 0 && mode == t3Visits && name != t3Receipts {
			return errors.New("t3code_receipt_thread_not_absent")
		}
		if n > 0 {
			actions = append(actions, t3Change{name, where, n})
		}
		return nil
	}
	// Counters have delete triggers on their sources. Remove selected counters
	// first, then prove the untouched rows survived all trigger activity.
	names := []string{v2 + "thread_item_counts", v2 + "turn_item_counts"}
	names = append(names, t3schema.ThreadTables()...)
	for _, name := range names {
		if _, ok := tables[name]; !ok || name == "orchestration_events" {
			continue
		}
		if err := add(name, "thread_id"+t3Selected); err != nil {
			return nil, err
		}
	}
	for _, edge := range []struct{ table, left, right string }{
		{v2 + "context_transfers", "source_thread_id", "target_thread_id"},
		{v2 + "subagents", "thread_id", "child_thread_id"},
	} {
		where := "(" + edge.left + t3Selected + ") IS NOT (" + edge.right + t3Selected + ")"
		if edge.right == "child_thread_id" {
			where = "child_thread_id IS NOT NULL AND " + where
		}
		if err := rejectT3Rows(ctx, tx, edge.table, where, "t3code_cross_thread_reference"); err != nil {
			return nil, err
		}
	}
	if err := add(v2+"context_transfers", "source_thread_id"+t3Selected); err != nil {
		return nil, err
	}
	for _, entry := range []struct{ table, key string }{{"orchestration_events", "stream_id"}, {t3Receipts, "aggregate_id"}} {
		match := entry.key + t3Selected
		if err := rejectT3Rows(ctx, tx, entry.table, match+" AND aggregate_kind IS NOT 'thread'", "t3code_legacy_aggregate_ownership_unverified"); err != nil {
			return nil, err
		}
		if err := add(entry.table, "aggregate_kind='thread' AND "+match); err != nil {
			return nil, err
		}
	}
	if mode == t3Visits {
		var incomplete bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT s.id FROM temp.ratel_selected s
            LEFT JOIN orchestration_command_receipts r ON r.aggregate_id=s.id
            GROUP BY s.id HAVING count(r.aggregate_id)!=1 OR count(r.command_id)!=1
            OR min(r.command_type) IS NOT 'thread.visit' OR min(r.status) IS NOT 'rejected')`).Scan(&incomplete)
		if err != nil {
			return nil, err
		}
		if incomplete {
			return nil, errors.New("t3code_orphan_visit_receipts_unqualified")
		}
	}
	if err := t3References(ctx, tx, tables, actions, mode, nativeIDs); err != nil {
		return nil, err
	}
	return actions, nil
}

func t3Retained(ctx context.Context, tx *sql.Tx, tables map[string]string, actions []t3Change, reset bool) (string, error) {
	digest := officeDigest{h: sha256.New()}
	filters := map[string]string{}
	for _, c := range actions {
		filters[c.table] = " WHERE (" + c.predicate + ") IS NOT TRUE"
	}
	for _, name := range sorted(tables) {
		// The contentless search index is maintained by message triggers.
		// Its logical emptiness and integrity are checked separately on reset.
		if reset && (name == t3Search || strings.HasPrefix(name, t3Search+"_")) {
			continue
		}
		// Unary + preserves SQLite's storage class while suppressing driver
		// conversion of declared datetime columns into normalized time.Time.
		var fields []string
		if err := query(ctx, tx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", func(row doc) error {
			fields = append(fields, "+"+sqlName(text(row["name"])))
			return nil
		}, name); err != nil {
			return "", err
		}
		if err := digestTableRows(ctx, tx, &digest, name, tables[name], strings.Join(fields, ","), filters[name]); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(digest.h.Sum(nil)), nil
}

func t3Transform(ctx context.Context, db *sql.DB, ids []string, w doc) (doc, error) {
	mode := text(w["binding"])
	if mode != t3Reset && mode != t3Visits && mode != t3Joint && mode != t3Project {
		return nil, errors.New("t3code_invalid_database_scope")
	}
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys=ON; PRAGMA secure_delete=ON"); err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	version, err := t3schema.InventoryVersion(ctx, tx)
	if err != nil {
		return nil, errors.New("t3code_schema_unverified")
	}
	if err = t3Integrity(ctx, tx); err != nil {
		return nil, err
	}
	tables := map[string]string{}
	if err = query(ctx, tx, "SELECT name,sql FROM sqlite_schema WHERE type='table'", func(r doc) error {
		tables[text(r["name"])] = text(r["sql"])
		return nil
	}); err != nil {
		return nil, err
	}
	proof := doc{"database_version": version}
	var nativeIDs []string
	if mode == t3Joint {
		nativeIDs, err = t3JointIDs(ctx, tx, ids, w, proof)
		if err != nil {
			return nil, err
		}
		proof["native_ids"] = nativeIDs
	}
	var changes []t3Change
	if mode == t3Project {
		changes, err = staleT3Project(ctx, tx, ids, proof)
	} else {
		changes, err = t3Changes(ctx, tx, tables, ids, mode, nativeIDs...)
	}
	if err != nil {
		return nil, err
	}
	if mode == t3Joint {
		if err = t3JointRelations(ctx, tx, tables); err != nil {
			return nil, err
		}
	}
	keep, err := t3Retained(ctx, tx, tables, changes, mode != t3Visits)
	if err != nil {
		return nil, err
	}
	counts := doc{}
	for _, c := range changes {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+sqlName(c.table)+" WHERE "+c.predicate)
		if err != nil {
			return nil, fmt.Errorf("t3code_private_transform_%s: %w", c.table, err)
		}
		n, err := result.RowsAffected()
		if err != nil || n != c.count {
			return nil, errors.New("t3code_affected_row_count_changed")
		}
		counts[c.table] = n
	}
	if _, search := tables[t3Search]; mode != t3Visits && mode != t3Project && search {
		if mode == t3Reset {
			if err = rejectT3Rows(ctx, tx, t3Search, "1", "t3code_message_search_residual"); err != nil {
				return nil, err
			}
		} else if err = t3CheckSearch(ctx, tx); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO "+t3Search+"("+t3Search+") VALUES('integrity-check')"); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if mode == t3Reset {
		if _, err = db.ExecContext(ctx, "VACUUM"); err != nil {
			return nil, err
		}
	}
	if err = checkpointT3Replica(ctx, db); err != nil {
		return nil, err
	}
	check, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer check.Rollback()
	if err = t3Integrity(ctx, check); err != nil {
		return nil, err
	}
	after, err := t3Retained(ctx, check, tables, nil, mode != t3Visits)
	if err != nil {
		return nil, err
	}
	if after != keep {
		return nil, errors.New("t3code_unselected_rows_changed")
	}
	proof["affected_rows"], proof["retained_rows_sha256"] = counts, keep
	return proof, nil
}

func checkpointT3Replica(ctx context.Context, db *sql.DB) error {
	var busy, log, checkpointed int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed); err != nil || busy != 0 || log != checkpointed {
		return errors.New("t3code_replica_checkpoint_failed")
	}
	return nil
}

// All SQL mutations, WAL replay and compaction happen on an ACL-private copy.
func prepareT3Image(source string, ids []string, w doc) (t3Image, error) {
	return prepareT3Replica(source, func(ctx context.Context, db *sql.DB) (doc, error) {
		return t3Transform(ctx, db, ids, w)
	})
}

func prepareT3Replica(source string, transform func(context.Context, *sql.DB) (doc, error)) (t3Image, error) {
	var im t3Image
	err := agy.ReadReplica(source, func(ctx context.Context, db *sql.DB) error {
		var seq int
		var name, path string
		if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path); err != nil || name != "main" || path == "" || strings.EqualFold(path, source) {
			return errors.New("t3code_private_replica_unverified")
		}
		var err error
		im.proof, err = transform(ctx, db)
		if err != nil {
			return err
		}
		im.data, err = ordinaryBytes(path, 512<<20)
		if err != nil {
			return err
		}
		im.proof["sha256"] = sha(im.data)
		im.proof["bytes"] = len(im.data)
		return nil
	})
	return im, err
}
