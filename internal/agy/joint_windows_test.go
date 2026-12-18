package agy

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Parent reconstruction must not inspect a live account, runtime or DB.
func TestAntigravityJointColdBinding(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "account", ".gemini", "antigravity-cli")
	bin := filepath.Join(base, "bin", "agy.exe")
	id := "joint-paseo-" + strings.Repeat("a", 24)
	path := filepath.Join(base, "parent.json")
	digest := strings.Repeat("b", 64)
	sid := "10000000-0000-4000-8000-000000000001"
	o := map[string][]string{"engine": {"antigravity"}, "client": {"paseo"}}
	f := object{"engine": "antigravity", "profile": filepath.Join(base, "front"), "native_root": root, "antigravity_bin": bin, "native_ids": []any{sid}}
	b, err := providerBinding(o, f, id, path, digest)
	if err != nil {
		t.Fatal(err)
	}
	dirs := []object{}
	for _, name := range groupNames {
		dirs = append(dirs, object{"path": name})
	}
	ev := object{
		"schema_version": "lam.antigravity-cli-files.v1", "root": root, "root_identity": []any{1, 2}, "root_entries": []string{"conversations", "conversation_summaries.db"},
		"requested_ids": []string{sid}, "ids": []string{sid}, "parents": object{sid: ""},
		"runtime":       object{"root": filepath.Dir(bin), "file": object{"path": "agy.exe"}},
		"summary_files": []object{{"path": "conversation_summaries.db"}}, "summary_before": "before", "summary_after": "after",
		"summary_schema_sha256": "schema", "summary_raw_hashes": object{}, "rewrites": []any{}, "log_link": nil, "cache": nil, "directories": dirs,
		"changes": []object{{"kind": "remove", "path": "conversations/" + sid + ".db", "files": []object{}, "directories": []object{}}}, "preserved": []object{},
	}
	p, err := b.child(ev, []object{})
	if err != nil {
		t.Fatal(err)
	}
	check := func() error { return AntigravityJointValidate(p, f, o, id, path, digest) }
	if err = check(); err != nil {
		t.Fatal(err)
	}
	for key, bad := range map[string]string{"antigravity_root": filepath.Join(base, "other"), "antigravity_bin": filepath.Join(base, "agy.exe"), "paseo_root": root, "cindy_codex_home": root} {
		o[key] = []string{bad}
		if check() == nil {
			t.Errorf("accepted conflicting %s", key)
		}
		delete(o, key)
	}
	for _, key := range []string{"operation_id", "parent_operation_id", "frontend_sha256", "engine", "plan_path", "native_ids", "actions", "native_root"} {
		original := p[key]
		p[key] = "changed"
		if check() == nil {
			t.Errorf("accepted changed %s", key)
		}
		p[key] = original
	}
	ev["ids"] = []string{sid, "20000000-0000-4000-8000-000000000002"}
	if _, err = b.child(ev, []object{}); err == nil {
		t.Fatal("accepted implicit native expansion")
	}
}

func TestAntigravityJointCompletionHistory(t *testing.T) {
	a := approved{id: "joint-paseo-1", hash: "approved", plan: object{"operation_id": "joint-paseo-1"}}
	event := object{"operation_id": a.id, "plan_sha256": a.hash, "event": "operation_finished", "goal_status": "complete"}
	j := legacy.BatchJournal{Plan: a.plan, Events: []object{event, {"event": "verification_finished", "goal_status": "unknown"}}}
	if !a.jointCompleted(j) {
		t.Fatal("lost earlier completed dispatch after failed verification")
	}
	for _, key := range []string{"operation_id", "plan_sha256", "event", "goal_status"} {
		original := event[key]
		event[key] = "other"
		if a.jointCompleted(j) {
			t.Fatalf("accepted unbound completion %s", key)
		}
		event[key] = original
	}
	j.Plan = object{"operation_id": "unrelated"}
	if a.jointCompleted(j) {
		t.Fatal("accepted another plan")
	}
	j.Receipt = object{"plan_sha256": a.hash, "goal_status": "complete"}
	if !a.jointCompleted(j) {
		t.Fatal("lost compacted completion")
	}
	j.Receipt = object{"plan_sha256": a.hash, "goal_status": "completed_with_residuals", "previously_completed": true, "modified": true, "mutation_started": true}
	if !a.jointCompleted(j) {
		t.Fatal("lost completion after residual compaction")
	}
	j.Receipt["plan_sha256"] = "unrelated"
	if a.jointCompleted(j) {
		t.Fatal("accepted history from another plan")
	}
}
