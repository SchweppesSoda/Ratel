package frontrecords

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
)

// Database-only manifests have no native stores. Resolve exact thread IDs
// against their own persisted instance before considering any external files.
func retiredT3Block(m *explicitManifest, opts options) doc {
	ids := opts["record_id"]
	if len(ids) == 0 {
		ids = opts["thread_id"]
	}
	if len(ids) == 0 || len(ids) > 20000 || len(opts["project"]) != 0 || last(opts, "all_projects") == "true" ||
		len(opts["engine"]) != 0 && !slices.Equal(opts["engine"], []string{"antigravity"}) ||
		len(opts["thread_id"]) != 0 && !slices.Equal(ids, opts["thread_id"]) {
		return previewBlock("t3code_database_only_scope_invalid", "Select the exact retired Antigravity thread IDs.")
	}
	for _, id := range ids {
		if !validID.MatchString(id) {
			return previewBlock("t3code_database_only_scope_invalid", "Select the exact retired Antigravity thread IDs.")
		}
	}
	dir := filepath.Join(m.root, "userdata")
	instance := m.retiredInstance
	before := retiredT3Instance(m.root, instance)
	if before == nil {
		return previewBlock("t3code_antigravity_retired_instance_unverified", "Check the disabled instance, its configured binary and its managed runtime and provider directories.")
	}
	var block doc
	err := native.ReadOnlySQLite(m.root, filepath.Join(dir, "statev2.sqlite"), func(ctx context.Context, tx *sql.Tx) error {
		if err := t3binding.QualifyInventory(ctx, tx); err != nil {
			return err
		}
		var e error
		block, e = retiredT3History(ctx, tx, ids, instance)
		return e
	})
	if err != nil || !sameJSON(before, retiredT3Instance(m.root, instance)) || m.check() != nil {
		return previewBlock("t3code_retired_evidence_unverified", "The retired instance and database history could not be verified together.")
	}
	return block
}

func retiredT3Instance(root, instance string) doc {
	dir := filepath.Join(root, "userdata")
	settings := filepath.Join(dir, "settings.json")
	id, ok := fileIdentity(settings, "file")
	raw, err := ordinaryBytes(settings, 256<<10)
	config, decodeErr := hostfs.DecodeJSON(raw)
	entry := obj(obj(obj(config)["providerInstances"])[instance])
	value, configured := entry["config"]
	provider := obj(value)
	probe := hostfs.NewProbe()
	if !ok || err != nil || decodeErr != nil || entry["driver"] != "antigravity" || entry["enabled"] != false ||
		configured && provider == nil || provider["binaryPath"] != nil && provider["binaryPath"] != "" ||
		probe.Entry(filepath.Join(dir, "providers", "antigravity", sha([]byte(instance)))).Status != "missing" ||
		probe.Entry(filepath.Join(root, "tools", "antigravity-acp")).Status != "missing" {
		return nil
	}
	end, ok := fileIdentity(settings, "file")
	if !ok || !slicesEqualID(id, end) {
		return nil
	}
	return doc{"identity": id, "settings_sha256": sha(raw)}
}

// Only inspect ownership fields from events attributed to the selected
// thread. A provider name in a message or a child event is not owner evidence.
func retiredT3History(ctx context.Context, tx *sql.Tx, ids []string, instance string) (doc, error) {
	const sqlText = `
		WITH selected(id) AS (SELECT value FROM json_each(?1)),
		threads AS (
			SELECT default_provider, provider_instance_id, deleted_at, payload_json
			FROM orchestration_v2_projection_threads WHERE thread_id IN selected
		),
		sessions AS (
			SELECT provider_session_id FROM orchestration_v2_projection_provider_sessions WHERE thread_id IN selected
			UNION SELECT provider_session_id FROM orchestration_v2_projection_provider_session_bindings WHERE thread_id IN selected
		),
		providers(source, driver, instance, payload) AS (
			SELECT 'provider session', coalesce(nullif(driver,''),provider), provider_instance_id, payload_json
				FROM orchestration_v2_projection_provider_sessions WHERE provider_session_id IN sessions
			UNION ALL SELECT 'provider thread', coalesce(nullif(driver,''),provider), provider_instance_id, payload_json
				FROM orchestration_v2_projection_provider_threads WHERE thread_id IN selected
			UNION ALL SELECT 'run', provider, provider_instance_id, payload_json FROM orchestration_v2_projection_runs WHERE thread_id IN selected
			UNION ALL SELECT 'run attempt', provider, provider_instance_id, payload_json FROM orchestration_v2_projection_run_attempts WHERE thread_id IN selected
		),
		owners(source, driver, instance) AS (
			SELECT 'projection', NULL, json_extract(payload_json,'$.modelSelection.instanceId') FROM threads
			UNION ALL SELECT 'runtime', provider_name, provider_instance_id FROM provider_session_runtime WHERE thread_id IN selected
			UNION ALL SELECT 'imported transcript', json_extract(item.value,'$.provider'), json_extract(item.value,'$.providerInstanceId')
				FROM provider_session_runtime AS r, json_each(r.runtime_payload_json,'$.importedTranscripts') AS item
				WHERE r.thread_id IN selected
			UNION ALL SELECT 'legacy session', provider_name, provider_instance_id FROM projection_thread_sessions WHERE thread_id IN selected
			UNION ALL SELECT source, driver, instance FROM providers
			UNION ALL SELECT source, json_extract(payload,'$.driver'), json_extract(payload,'$.providerInstanceId') FROM providers
			UNION ALL SELECT source, json_extract(payload,'$.nativeThreadRef.driver'), json_extract(payload,'$.modelSelection.instanceId') FROM providers
		),
		events(id, kind, payload, driver, instance) AS (
			SELECT stream_id, event_type, payload_json, NULL, NULL FROM orchestration_events
				WHERE aggregate_kind='thread' AND stream_id IN selected
			UNION ALL SELECT thread_id, event_type, payload_json, driver, provider_instance_id
				FROM orchestration_v2_events WHERE thread_id IN selected
		),
		history AS (
			SELECT * FROM events WHERE kind IN ('thread.created','thread.deleted','thread.metadata-updated',
				'thread.model-selection-updated','thread.visited','provider-session.attached','provider-session.updated',
				'provider-thread.updated','run.created','run.updated','run-attempt.created','run-attempt.updated')
		)
		SELECT (SELECT count(*) FROM threads WHERE default_provider='antigravity' AND provider_instance_id=?2
				AND deleted_at<>'' AND json_extract(payload_json,'$.deletedAt')=deleted_at
				AND json_extract(payload_json,'$.providerInstanceId')=?2
				AND json_extract(payload_json,'$.worktreePath') IS NULL),
			(SELECT group_concat(DISTINCT source ORDER BY source) FROM owners WHERE driver NOT IN ('antigravity',?2) OR instance<>?2),
			EXISTS(SELECT 1 FROM history WHERE driver<>'antigravity' OR instance<>?2 OR json_extract(payload,'$.providerInstanceId')<>?2
				OR json_extract(payload,'$.modelSelection.instanceId')<>?2
				OR json_extract(payload,'$.driver')<>'antigravity'
				OR json_extract(payload,'$.nativeThreadRef.driver')<>'antigravity'),
			(SELECT count(DISTINCT id) FROM history WHERE kind='thread.created'
				AND json_extract(payload,'$.id')=id AND json_extract(payload,'$.providerInstanceId')=?2),
			EXISTS(SELECT 1 FROM provider_session_runtime WHERE thread_id IN selected AND (status IS NULL OR status NOT IN ('stopped','error'))
				UNION ALL SELECT 1 FROM projection_thread_sessions WHERE thread_id IN selected AND (status IS NULL OR status NOT IN ('stopped','error'))
				UNION ALL SELECT 1 FROM orchestration_v2_projection_provider_sessions WHERE provider_session_id IN sessions AND (status IS NULL OR status NOT IN ('stopped','error'))
				UNION ALL SELECT 1 FROM orchestration_v2_projection_runs WHERE thread_id IN selected AND (status IS NULL OR status NOT IN ('completed','interrupted','failed','cancelled','rolled_back'))
				UNION ALL SELECT 1 FROM orchestration_v2_effect_outbox WHERE thread_id IN selected AND (status IS NULL OR status NOT IN ('succeeded','cancelled')))`
	var projections, creations int
	var sources sql.NullString
	var conflict, runtimeActive bool
	if err := tx.QueryRowContext(ctx, sqlText, string(python(ids, false)), instance).Scan(&projections, &sources, &conflict, &creations, &runtimeActive); err != nil {
		return nil, err
	}
	if projections != len(ids) {
		return previewBlock("t3code_database_only_thread_unqualified", "Each selected ID must identify a distinct soft-deleted thread in the retired instance without a worktree."), nil
	}
	if conflict || sources.Valid {
		var origins []string
		if sources.Valid {
			origins = strings.Split(sources.String, ",")
		}
		if conflict {
			origins = append(origins, "event history")
		}
		return previewBlock("t3code_retired_owner_conflict", "Stored provider ownership differs from the selected retired instance in "+strings.Join(origins, ", ")+"."), nil
	}
	if runtimeActive {
		return previewBlock("t3code_retired_runtime_not_quiescent", "A selected runtime, session, run or pending effect has an active or unknown status."), nil
	}
	if creations != len(ids) {
		return previewBlock("t3code_retired_history_unverified", "The creation history does not establish the selected instance for every thread."), nil
	}
	return previewBlock("t3code_retired_closure_unverified", "Partial cleanup requires independent verification of terminal logs, attachments and restoration sources."), nil
}
