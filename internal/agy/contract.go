package agy

// Declarations frozen from the Python candidate's SQLite schema contract.
var requiredSchema = []schemaObject{
	{"index", "idx_conversation_summaries_last_modified_time", "conversation_summaries", "CREATE INDEX `idx_conversation_summaries_last_modified_time` ON `conversation_summaries`(`last_modified_time`)"},
	{"index", "idx_conversation_summaries_last_user_input_time", "conversation_summaries", "CREATE INDEX `idx_conversation_summaries_last_user_input_time` ON `conversation_summaries`(`last_user_input_time`)"},
	{"table", "conversation_summaries", "conversation_summaries", "CREATE TABLE `conversation_summaries` (`conversation_id` text,`title` text NOT NULL DEFAULT \"\",`preview` text NOT NULL DEFAULT \"\",`step_count` integer NOT NULL DEFAULT 0,`last_modified_time` datetime NOT NULL,`workspace_uris` text NOT NULL,`status` text NOT NULL DEFAULT \"\",`source` text NOT NULL DEFAULT \"\",`project_id` text NOT NULL DEFAULT \"\",`agent_name` text NOT NULL DEFAULT \"\",`parent_conversation_id` text NOT NULL DEFAULT \"\",`nesting_depth` integer NOT NULL DEFAULT 0,`battle_id` text NOT NULL DEFAULT \"\",`winning_conversation_id` text NOT NULL DEFAULT \"\",`not_fully_idle` numeric NOT NULL DEFAULT false,`killed` numeric NOT NULL DEFAULT false,`last_user_input_time` datetime NOT NULL,`last_user_input_step_index` integer NOT NULL DEFAULT -1,`app_data_dir` text NOT NULL DEFAULT \"\",`raw_summary` blob,`group_id` text NOT NULL DEFAULT \"\",PRIMARY KEY (`conversation_id`))"},
}

const searchVersionSQL = "CREATE TABLE search_schema_version (version INTEGER PRIMARY KEY)"
const parentSQL = "CREATE TABLE conversation_parents (conversation_id TEXT PRIMARY KEY, parent_id TEXT NOT NULL) WITHOUT ROWID"
const searchSQL = "CREATE VIRTUAL TABLE conversations_fts USING fts5(\n    conversation_id UNINDEXED,\n    chunk_index UNINDEXED,\n    chunk_first_step UNINDEXED,\n    chunk_last_step UNINDEXED,\n    last_modified_time UNINDEXED,\n    step_count UNINDEXED,\n    last_step_created_at UNINDEXED,\n    archived UNINDEXED,\n    user_step_byte_offsets UNINDEXED,\n    agent_step_byte_offsets UNINDEXED,\n    title,\n    workspace,\n    project,\n    user_body,\n    agent_body,\n    tokenize = 'unicode61 remove_diacritics 2',\n    prefix = '1 2 3'\n)"
