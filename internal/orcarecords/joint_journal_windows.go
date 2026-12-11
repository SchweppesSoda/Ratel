package orcarecords

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var ledgerID = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{32}$`)

func (s *jointSnapshot) selectRecord(j journal, selectors []string) error {
	var selected record
	for _, id := range selectors {
		raw, prefixed := strings.CutPrefix(id, "orca:")
		match := slices.IndexFunc(j.records, func(r record) bool { return r.id == raw })
		switch {
		case match >= 0 && selected.id == "" && (prefixed || !profileID.MatchString(id)):
			selected = j.records[match]
		case match < 0 && profileID.MatchString(id):
			s.ids = append(s.ids, id)
		default:
			return errors.New("orca_joint_select_one_exact_session")
		}
	}
	r := selected
	if !member(s.engine, "codex", "claude") || r.id == "" || r.host != "local" || r.wsl != "" || r.provider != s.engine || r.recovery || len(r.handles) == 0 ||
		hostfs.Local(r.home) != r.home || s.engine == "codex" && !account(s.root, r.home, filepath.Base(filepath.Dir(r.home))) {
		if s.engine == "claude" {
			return errors.New("orca_joint_local_claude_launch_required")
		}
		return errors.New("orca_joint_managed_local_codex_binding_required")
	}
	s.sid, s.workspace, s.home = r.id, r.workspace, r.home
	for _, h := range r.handles {
		if !profileID.MatchString(h.native) {
			return errors.New("orca_joint_invalid_native_id")
		}
		if !slices.Contains(s.handles, h.native) {
			s.handles = append(s.handles, h.native)
		}
	}
	if len(s.ids) == 0 {
		s.ids = slices.Clone(s.handles)
	}
	for _, id := range s.handles {
		if !slices.Contains(s.ids, id) {
			return errors.New("orca_joint_missing_historical_handle")
		}
	}
	if s.engine == "claude" {
		if e := s.claudeOwner(r); e != nil {
			return e
		}
	}
	slices.Sort(s.ids)
	for _, other := range j.records {
		if other.id == s.sid {
			continue
		}
		for _, h := range other.handles {
			if h.provider == s.engine && slices.Contains(s.ids, h.native) {
				return errors.New("orca_joint_protective_native_reference")
			}
		}
	}
	return nil
}

func (s *jointSnapshot) references(v any) bool {
	switch x := v.(type) {
	case string:
		if x == s.sid || s.tab != "" && x == s.tab {
			return true
		}
		for _, id := range s.ids {
			if strings.Contains(x, id) {
				return true
			}
		}
	case doc:
		for k, item := range x {
			if s.references(k) || s.references(item) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if s.references(item) {
				return true
			}
		}
	}
	return false
}

func (s *jointSnapshot) checkRecords(ctx context.Context, tx *sql.Tx) error {
	if e := tx.QueryRowContext(ctx, "SELECT tab_id FROM agent_session_tabs WHERE session_id=?", s.sid).Scan(&s.tab); e != nil && e != sql.ErrNoRows {
		return e
	}
	rows, e := tx.QueryContext(ctx, "SELECT session_id,record_json FROM agent_session_records")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if e = rows.Scan(&id, &raw); e != nil {
			return e
		}
		m, e := jointObject(raw)
		if e != nil {
			return e
		}
		if id != s.sid {
			if s.references(m) || s.engine == "claude" && m["provider"] == "claude" && m["rewind"] != nil {
				return errors.New("orca_joint_protective_session_reference")
			}
			continue
		}
		lease := asControllerDoc(m["lease"])
		if lease["claimStatus"] != "released" || lease["unreconciled"] != false || lease["ownerProcess"] != nil ||
			lease["handoffStage"] != nil || lease["reservedSpawnToken"] != nil || lease["handoffOperationId"] != nil {
			return errors.New("orca_joint_owner_not_released")
		}
		fields := []string{"schemaVersion", "sessionId", "location", "provider", "accountHome", "providerHandleChain", "createdAt", "updatedAt", "lease", "launchedAccount", "options", "conversationName", "launchArgs", "permissionMode"}
		if s.engine == "claude" {
			fields = append(fields, "acquiredAccount", "launchDirectory")
			s.cwd = text(m["launchDirectory"])
			if present(m, "launchDirectory") && hostfs.Local(s.cwd) == "" {
				return errors.New("orca_claude_launch_directory_unproven")
			}
		}
		if !controllerFields(m, fields...) {
			return errors.New("orca_joint_unqualified_session_ownership")
		}
	}
	return rows.Err()
}

// Keep consumed replay keys and expiry. An old success must never spawn
// another session or return the deleted session's launch payload.
func (s *jointSnapshot) replayLedger(ctx context.Context, tx *sql.Tx) error {
	rows, e := tx.QueryContext(ctx, "SELECT operation_key,row_json FROM agent_session_operations ORDER BY operation_key")
	if e != nil {
		return e
	}
	defer rows.Close()
	updates := map[string]string{}
	for rows.Next() {
		var key string
		var raw []byte
		if e = rows.Scan(&key, &raw); e != nil {
			return e
		}
		m, e := jointObject(raw)
		outcome := asControllerDoc(m["outcome"])
		caller, id := text(m["callerKey"]), text(m["operationId"])
		fp := text(m["fingerprint"])
		if e != nil || !ledgerID.MatchString(id) || !validText(caller, 512) || key != caller+"\x00"+id || fp == "" ||
			!num(m["operationTimestamp"], 0) || !num(m["recordedAt"], 0) || !num(m["expiresAt"], 0) ||
			!controllerFields(m, "callerKey", "operationId", "fingerprint", "operationTimestamp", "recordedAt", "expiresAt", "outcome") ||
			!member(outcome["status"], "succeeded", "unknown", "failed", "pending") {
			return errors.New("orca_joint_replay_ledger_unverified")
		}
		if outcome["status"] != "succeeded" || outcome["sessionId"] != s.sid {
			if s.references(outcome) {
				return errors.New("orca_joint_unselected_replay_reference")
			}
			continue
		}
		if !controllerDigest.MatchString(strings.ToLower(fp)) {
			m["fingerprint"] = "larj-cleaned-sha256:" + hashController([]byte(fp))
		}
		m["outcome"] = doc{"status": "unknown"}
		updates[key] = compact(m)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for _, key := range sortedKeys(updates) {
		if _, e = tx.ExecContext(ctx, "UPDATE agent_session_operations SET row_json=? WHERE operation_key=?", updates[key], key); e != nil {
			return e
		}
	}
	s.rows["consumed_keys"] = len(updates)
	return nil
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (s *jointSnapshot) domainGuard(ctx context.Context, tx *sql.Tx, schema string) error {
	if s.engine == "claude" {
		var unsafe int
		if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM journal_chat_state WHERE history_origin_json IS NOT NULL) OR EXISTS(SELECT 1 FROM agent_session_store_meta WHERE key GLOB 'journal.legacy-original:*')").Scan(&unsafe); e != nil || unsafe != 0 {
			return errors.New("orca_claude_restorable_history")
		}
	}
	// A retained turn or submission can pin a provider thread even when
	// the owning record has since acquired another handle.
	for _, id := range s.ids {
		for _, table := range []string{"journal_items", "journal_submission_attempts"} {
			var shared int
			if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE session_id<>? AND codex_thread_id=?)", s.sid, id).Scan(&shared); e != nil || shared != 0 {
				return errors.New("orca_joint_protective_journal_reference")
			}
		}
	}
	checks := []string{
		"SELECT count(*) FROM agent_session_attachment_claims WHERE session_id=?",
		"SELECT count(*) FROM journal_connector_replies WHERE session_id=?",
		"SELECT count(*) FROM journal_chat_state WHERE session_id=? AND (workspace_id<>? OR history_origin_json IS NOT NULL)",
		"SELECT count(*) FROM journal_chat_state WHERE session_id<>? AND instr(history_origin_json,?)>0",
		"SELECT count(*) FROM agent_session_store_meta WHERE key='chat.deleted:'||? OR instr(value,?)>0",
	}
	if productDomain(schema) {
		checks = append(checks, "SELECT count(*) FROM journal_rewind_checkpoints WHERE session_id=?")
	}
	for _, q := range checks {
		args := []any{s.sid}
		if strings.Contains(q, "workspace_id") {
			args = append(args, s.workspace)
		} else if strings.Count(q, "?") == 2 {
			args = append(args, s.sid)
		}
		var count int
		if e := tx.QueryRowContext(ctx, q, args...).Scan(&count); e != nil || count != 0 {
			return errors.New("orca_joint_external_or_recovery_reference")
		}
	}
	return nil
}

func (s *jointSnapshot) removeJournal(ctx context.Context, tx *sql.Tx, schema string) error {
	tables := strings.Fields("journal_rows journal_sessions journal_repairs journal_imports journal_set_aside")
	if schema != orcaJournalSQL {
		if e := s.domainGuard(ctx, tx, schema); e != nil {
			return e
		}
		tables = strings.Fields(`journal_items journal_settlements journal_input_end_observations journal_item_subagent_names
            journal_item_tombstones journal_removed_turns journal_item_aliases journal_submission_attempts journal_send_receipts
            journal_provider_activity journal_events journal_queue_cards journal_edit_leases journal_outline_cache journal_retire_pending
            journal_text_tail agent_session_command_receipts journal_queue_clear_members journal_chat_state
            pr_chat_actions pr_event_deliveries pr_pending_actions`)
		if productDomain(schema) {
			tables = append(tables, "journal_delivered_prompts", "journal_prompt_backfill", "journal_ended_turn_rows", "journal_ended_turn_counts")
		}
	}
	tables = append(tables, "agent_session_tabs", "agent_session_records")
	for _, name := range tables {
		col := "session_id"
		if strings.HasPrefix(name, "pr_") {
			col = "chat_id"
		}
		res, e := tx.ExecContext(ctx, "DELETE FROM "+name+" WHERE "+col+"=?", s.sid)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil || name == "agent_session_records" && n != 1 {
			return errors.New("orca_joint_journal_count_changed")
		}
		if n > 0 {
			s.rows[name] = n
		}
	}
	if productDomain(schema) {
		conversations := []doc{}
		for _, id := range s.handles {
			conversations = append(conversations, doc{"provider": s.engine, "providerSessionId": id})
		}
		tombstone := doc{"chatId": s.sid, "sessionIds": []string{s.sid}, "conversations": conversations}
		_, e := tx.ExecContext(ctx, "INSERT INTO agent_session_store_meta(key,value) VALUES(?,?)", "chat.deleted:"+s.sid, compact(tombstone))
		return e
	}
	return nil
}

func (s *jointSnapshot) prepareJournal(j *journal, ids []string) error {
	version := 2
	if filepath.Base(s.journal) == journalV4 {
		version = 4
	}
	return s.database(s.journal, version, func(ctx context.Context, tx *sql.Tx, schema string) error {
		if e := j.inspect(ctx, tx, version); e != nil {
			return e
		}
		if len(j.errors) != 0 {
			return errors.New(j.errors[0])
		}
		if e := s.indexJournal(ctx, tx, schema, *j); e != nil || s.readOnly {
			return e
		}
		if e := s.selectRecord(*j, ids); e != nil {
			return e
		}
		if e := s.checkRecords(ctx, tx); e != nil {
			return e
		}
		if e := s.replayLedger(ctx, tx); e != nil {
			return e
		}
		return s.removeJournal(ctx, tx, schema)
	})
}
