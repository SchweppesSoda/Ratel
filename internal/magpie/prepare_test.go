package magpie

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestPrepareKeepsUnselectedGatewayKeysAndExistingOutput(t *testing.T) {
	dir := t.TempDir()
	native, config, cache := filepath.Join(dir, "native"), filepath.Join(dir, "cfg"), filepath.Join(dir, "cache")
	for _, p := range []string{native, config, cache} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	file := func(p string, data []byte) {
		t.Helper()
		if e := os.WriteFile(p, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	binary := filepath.Join(dir, "magpie.exe")
	file(binary, []byte("synthetic runtime file"))
	keep := filepath.Join(native, "unselected.jsonl")
	file(keep, []byte("retain this record"))
	selected := filepath.Join(native, "one.jsonl")
	file(selected, []byte("selected fixture"))
	id := "284bf09e-1f8f-40bf-83b9-00416b83caed"
	action := doc{"kind": "delete_pi_session", "target": doc{"storage_id": "example", "thread_id": id}, "impact": doc{"external_action_payload": doc{"session_root": native, "path": selected}}}
	plan := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "operation_id": "test-magpie-prepare", "goal_status": "ready", "scope": doc{"client": "pi"}, "actions": []any{action}}
	hash, e := legacy.PlanHash(plan)
	if e != nil {
		t.Fatal(e)
	}
	plan["plan_sha256"] = hash
	raw, e := json.Marshal(plan)
	if e != nil {
		t.Fatal(e)
	}
	f := filepath.Join(dir, "plan.json")
	file(f, raw)
	usage := []byte("{\"agent\":\"pi\",\"session\":\"other\"}\n")
	file(filepath.Join(config, "usage.jsonl"), usage)
	out := filepath.Join(dir, "binding.json")
	o := options{"native_plan": {f}, "runtime_binary": {binary}, "config_root": {config}, "cache_root": {cache}, "out": {out}}
	first, rc := Run(o)
	if rc != 0 || object(first)["goal_status"] != "ready" {
		t.Fatal(rc, first)
	}
	b, e := os.ReadFile(out)
	if e != nil {
		t.Fatal(e)
	}
	second, rc := Run(o)
	if rc != 2 || object(second)["goal_status"] != "blocked" {
		t.Fatal(rc, second)
	}
	for p, expect := range map[string][]byte{out: b, keep: []byte("retain this record"), filepath.Join(config, "usage.jsonl"): usage} {
		got, e := os.ReadFile(p)
		if e != nil || !reflect.DeepEqual(got, expect) {
			t.Fatal(p, e)
		}
	}
	file(filepath.Join(dir, "magpie.com"), []byte("unfrozen launcher"))
	delete(o, "out")
	failed, rc := Run(o)
	if rc != 2 || object(failed)["blockers"].([]doc)[0]["blocker_code"] != "magpie_runtime_sibling_unbound" {
		t.Fatal(failed, rc)
	}
}
