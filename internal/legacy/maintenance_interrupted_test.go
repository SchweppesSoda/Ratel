package legacy

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestLockedMaintenanceCheckpointOneEventAhead(t *testing.T) {
	root, _ := freshWriterRoot(t)
	root, err := physicalRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	id := "reviewed-runners"
	action := "cleanup_client_artifacts:" + id
	plan := bind(t, doc{"operation_id": id, "schema_version": "larj.child-operation-plan.v1", "writer": "client-artifact-maintenance", "mutation_family": "cleanup_client_artifacts",
		"target": doc{"codex_home": root}, "scope": doc{"root": root, "client": "codex"}, "artifact_evidence": doc{"root": root, "client": "codex"},
		"actions": []any{doc{"kind": "cleanup_client_artifacts", "action_id": action}}}, "plan_sha256")
	if err = AcceptBatch(root, plan); err != nil {
		t.Fatal(err)
	}
	path, err := BatchPlanLocation(root, id)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	statePath := filepath.Join(dir, "state.json")
	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(dir, "events.jsonl")
	prefix, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	tail := doc{"sequence": 2, "event": "mutation_started", "action_id": action, "operation_id": id, "plan_sha256": plan["plan_sha256"], "modified": false, "recorded_at": "2026-12-10T01:02:03Z"}
	put := func() {
		t.Helper()
		line, e := CanonicalJSON(tail)
		if e != nil {
			t.Fatal(e)
		}
		writeBytes(t, eventsPath, append(append(bytes.Clone(prefix), line...), '\n'))
	}
	put()
	lock := filepath.Join(dir, "apply.lock")
	writeBytes(t, lock, []byte("{\"pid\":1}\n"))
	j, err := LookupMaintenanceBatch(root, id)
	if err != nil || !j.Locked || j.State["goal_status"] != "unknown" || j.State["mutation_started"] != true || j.State["modified"] != false {
		t.Fatal(j.State, err)
	}
	after, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(state, after) {
		t.Fatal("read changed checkpoint", err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("read changed existing apply lock", err)
	}
	tail["action_id"] = "other"
	put()
	if _, err := LookupMaintenanceBatch(root, id); err == nil {
		t.Fatal("event for an unrelated action accepted")
	}

	tail["action_id"] = action
	for _, tc := range []struct {
		key string
		bad any
	}{
		{"sequence", 3}, {"event", "mutation_observed"}, {"modified", true},
		{"operation_id", "different"}, {"plan_sha256", "different"}, {"recorded_at", "unrecorded"},
	} {
		saved := tail[tc.key]
		tail[tc.key] = tc.bad
		put()
		if _, err := LookupMaintenanceBatch(root, id); err == nil {
			t.Fatalf("unbound tail field %s accepted", tc.key)
		}
		tail[tc.key] = saved
	}
	put()
	valid := readBytes(t, eventsPath)
	writeBytes(t, eventsPath, bytes.TrimSuffix(valid, []byte{'\n'}))
	if _, err := LookupMaintenanceBatch(root, id); err == nil {
		t.Fatal("unterminated event admitted")
	}
	writeBytes(t, eventsPath, valid)
	writeBytes(t, filepath.Join(dir, ".ratel-transaction-00000000000000000000000000000000"), []byte("unpublished temporary contents"))
	observed, err := LookupMaintenanceBatch(root, id)
	if err != nil || !observed.Locked || observed.State["mutation_started"] != true || observed.State["modified"] != false {
		t.Fatal("orphan temporary file hid the proven start", err)
	}
	if _, err = ExecuteBatch(root, plan, func(Checkpoint) (BatchResult, error) {
		t.Fatal("interrupted writer redispatched")
		return BatchResult{}, nil
	}); err == nil {
		t.Fatal("interrupted operation admitted")
	}
	if !bytes.Equal(readBytes(t, statePath), state) || !bytes.Equal(readBytes(t, eventsPath), valid) {
		t.Fatal("a recovery observation changed the durable record")
	}
}
