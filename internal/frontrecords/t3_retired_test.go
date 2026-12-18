package frontrecords

import (
	"database/sql"
	"strings"
	"testing"
)

func TestRetiredT3History(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
		CREATE TABLE orchestration_v2_projection_threads(thread_id,default_provider,provider_instance_id,deleted_at,payload_json);
		CREATE TABLE provider_session_runtime(thread_id,provider_name,provider_instance_id,status,runtime_payload_json);
		CREATE TABLE projection_thread_sessions(thread_id,provider_name,provider_instance_id,status);
		CREATE TABLE orchestration_v2_projection_provider_sessions(thread_id,driver,provider,provider_instance_id,payload_json,provider_session_id,status);
		CREATE TABLE orchestration_v2_projection_provider_session_bindings(thread_id,provider_session_id);
		CREATE TABLE orchestration_v2_effect_outbox(thread_id,status);
		CREATE TABLE orchestration_v2_projection_provider_threads(thread_id,driver,provider,provider_instance_id,payload_json);
		CREATE TABLE orchestration_v2_projection_runs(thread_id,provider,provider_instance_id,payload_json,status);
		CREATE TABLE orchestration_v2_projection_run_attempts(thread_id,provider,provider_instance_id,payload_json);
		CREATE TABLE orchestration_events(aggregate_kind,stream_id,event_type,payload_json);
		CREATE TABLE orchestration_v2_events(thread_id,event_type,payload_json,driver,provider_instance_id);
		INSERT INTO orchestration_v2_projection_threads VALUES ('selected','antigravity','retired','date','{"deletedAt":"date","providerInstanceId":"retired"}');
		INSERT INTO orchestration_events VALUES ('thread','selected','thread.created','{"id":"selected","providerInstanceId":"retired"}');
		INSERT INTO orchestration_events VALUES ('thread','selected','message.updated','{"driver":"private","text":"private"}');
		INSERT INTO orchestration_events VALUES ('thread','other','thread.created','{"id":"other","providerInstanceId":"other"}');
		INSERT INTO provider_session_runtime VALUES ('other','claudeAgent','other','stopped',NULL);
	`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, setup, want string }{
		{"matching history", "", "retired_closure_unverified"},
		{"missing creation", "DELETE FROM orchestration_events WHERE stream_id='selected'", "retired_history_unverified"},
		{"wrong instance", "UPDATE orchestration_v2_projection_threads SET provider_instance_id='other'", "database_only_thread_unqualified"},
		{"active", "UPDATE orchestration_v2_projection_threads SET deleted_at=NULL", "database_only_thread_unqualified"},
		{"stopped runtime", "INSERT INTO provider_session_runtime VALUES ('selected','claudeAgent','other','stopped',NULL)", "retired_owner_conflict"},
		{"imported transcript", `INSERT INTO provider_session_runtime VALUES ('selected','antigravity','retired','stopped','{"importedTranscripts":[{"providerInstanceId":"other"}]}')`, "retired_owner_conflict"},
		{"provider thread", "INSERT INTO orchestration_v2_projection_provider_threads VALUES ('selected','antigravity','antigravity','other',NULL)", "retired_owner_conflict"},
		{"run attempt", `INSERT INTO orchestration_v2_projection_run_attempts VALUES ('selected','antigravity','retired','{"modelSelection":{"instanceId":"other"}}')`, "retired_owner_conflict"},
		{"creation", `UPDATE orchestration_events SET payload_json='{"id":"selected","providerInstanceId":"other"}' WHERE event_type='thread.created'`, "retired_owner_conflict"},
		{"v2 event", `INSERT INTO orchestration_v2_events VALUES ('selected','provider-thread.updated','{"nativeThreadRef":{"driver":"private"}}',NULL,NULL)`, "retired_owner_conflict"},
		{"v2 envelope", `INSERT INTO orchestration_v2_events VALUES ('selected','provider-thread.updated','{}',NULL,'other')`, "retired_owner_conflict"},
		{"active runtime", "INSERT INTO provider_session_runtime VALUES ('selected','antigravity','retired','running',NULL)", "retired_runtime_not_quiescent"},
		{"active run", "INSERT INTO orchestration_v2_projection_runs VALUES ('selected','antigravity','retired',NULL,'running')", "retired_runtime_not_quiescent"},
		{"pending effect", "INSERT INTO orchestration_v2_effect_outbox VALUES ('selected','pending')", "retired_runtime_not_quiescent"},
		{"bound session", `INSERT INTO orchestration_v2_projection_provider_session_bindings VALUES ('selected','shared');
			INSERT INTO orchestration_v2_projection_provider_sessions VALUES ('other','antigravity','antigravity','retired',NULL,'shared','ready')`, "retired_runtime_not_quiescent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if tc.setup != "" {
				if _, err = tx.Exec(tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			block, err := retiredT3History(t.Context(), tx, []string{"selected"}, "retired")
			if err != nil || block["blocker_code"] != "t3code_"+tc.want || strings.Contains(text(block["message"]), "private") {
				t.Fatalf("unexpected diagnostic %v %v", block, err)
			}
		})
	}
}
