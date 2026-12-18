package cindyrecords

import (
	"context"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Projection keys from the packaged fixture. Table names only partition the
// definitions. Every core table, trigger, index and shadow still has to match.
const cindyCoreTables = `
account_usage_snapshots agent_input_queue_snapshots auto_review_projections auxiliary_usage_receipts
bot_delegations bot_direct_message_threads bot_direct_messages bot_group_members bot_group_messages
bot_group_plan_steps bot_group_plans bot_groups bot_lifecycle_events bot_profile_versions
bot_profiles bot_runtime_snapshots bot_session_links chat_cache_messages chat_cache_rooms
chat_messages_vec_v1 chat_messages_vec_v1_chunks chat_messages_vec_v1_info
chat_messages_vec_v1_rowids chat_messages_vec_v1_vector_chunks00 custom_mcp_servers custom_providers
daily_model_usage daily_session_usage daily_spend daily_token_attribution deleted_chat_vector_rows
device_link_ownership embedding_jobs embedding_meta ghost_cards github_observations
hook_group_context_cursors hook_group_message_stats hook_group_messages hook_group_messages_fts
hook_group_messages_fts_config hook_group_messages_fts_data hook_group_messages_fts_docsize
hook_group_messages_fts_idx im_bindings im_notification_origins mcp_app_view_states media_blobs
media_invocations media_refs messages messages_fts messages_fts_config messages_fts_content
messages_fts_data messages_fts_docsize messages_fts_idx messages_fts_rows migration_history
migration_meta orca_remote_opens orca_teams orca_worker_creation_reservations orca_workers
pi_usage_receipts plugin_task_requests plugin_usage_events plugin_usage_subjects project_aliases
project_automation_consents recent_workdirs review_start_receipts right_sidebar_tabs schedule_runs
schedule_session_latest_runs schedules session_goals session_imports session_pr_refs
session_task_tags sessions shared_task_events skill_usage_exposures skill_usage_sources
sqlite_sequence subagent_run_aliases subagent_runs subagent_transcript_entries task_tags
token_reporting_first_day token_reporting_window vec_table_meta wechat_file_attachments wechat_inbox
wechat_outbox wechat_sync_state
`

// Accept additive storage independently of the release label. Retain the
// complete schema digest and every extra row in the transaction witness.
func compatibleCindyTables(ctx context.Context, db controllerDB, s legacy.CindySchema) bool {
	core := map[string]bool{}
	for _, name := range strings.Fields(cindyCoreTables) {
		core[name] = true
	}
	var main legacy.CindySchema
	extra := map[string][][4]string{}
	for _, d := range s.Definitions {
		if core[d[2]] {
			main.Definitions = append(main.Definitions, d)
			continue
		}
		if !tableName.MatchString(d[2]) || strings.HasPrefix(strings.ToLower(d[2]), "messages_fts_") ||
			(d[0] != "table" && d[0] != "index") {
			return false
		}
		extra[d[2]] = append(extra[d[2]], d)
	}
	main.Digest, _ = cindyHash(main.Definitions)
	if !main.Packaged() || len(extra) == 0 {
		return false
	}
	for name, definitions := range extra {
		if name == "video_settlements" {
			// The session_id is a reference, not permission to erase billing.
			digest, err := cindyHash(definitions)
			if err != nil || digest != "bdcb63fc472dfd637dfe2a862c9dcd46df326e751f7dfc8e6200546e1d557873" {
				return false
			}
			continue
		}
		// An unrelated empty rowid table cannot contribute references.
		// Reject executable schema changes, generated columns, cascades
		// and expression/partial indexes even when their tables are empty.
		var plain, occupied bool
		err := db.QueryRowContext(ctx, `SELECT
			EXISTS(SELECT 1 FROM pragma_table_list WHERE schema='main' AND name=? AND type='table' AND wr=0)
			AND NOT EXISTS(SELECT 1 FROM pragma_table_xinfo(?) WHERE hidden<>0)
			AND NOT EXISTS(SELECT 1 FROM pragma_foreign_key_list(?))
			AND NOT EXISTS(SELECT 1 FROM pragma_index_list(?) i JOIN pragma_index_xinfo(i.name) x
				WHERE i.partial<>0 OR x.cid=-2)`, name, name, name, name).Scan(&plain)
		if err != nil || !plain || db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+quoteCol(name)+")").Scan(&occupied) != nil || occupied {
			return false
		}
	}
	return true
}
