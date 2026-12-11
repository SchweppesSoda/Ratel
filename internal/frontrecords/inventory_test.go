package frontrecords

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPartialPaseoRegistryKeepsIndependentOpaqueRows(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "agents", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	private := "fixture-do-not-emit"
	row := doc{
		"id": "isolated-child", "provider": "custom", "cwd": root, "createdAt": "2026-10-21", "updatedAt": "2026-10-21",
		"title": private, "config": doc{"prompt": private}, "launchEnv": doc{"TOKEN": private},
		"persistence": doc{"provider": "custom", "sessionId": "{\"private\":\"" + private + "\"}", "nativeHandle": doc{"body": private}},
		"labels":      doc{"paseo.parent-agent-id": "unread-parent"},
	}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "row.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{\"id\":1,\"id\":2}"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := options{"client": {"paseo"}, "paseo_root": {root}, "platform": {"all"}, "inspect_clients": {"true"}}
	v, rc := Run([]string{"records"}, opts)
	m := v.(doc)
	if rc != 1 || m["count"] != 1 || m["goal_satisfied"] != false {
		t.Fatalf("partial inventory status/count: %d / %v", rc, m["count"])
	}
	target := m["records"].([]doc)[0]
	if target["record_id"] != "isolated-child" || target["is_subagent"] != true || len(target["references"].([]doc)) != 0 {
		t.Fatalf("unexpected opaque target: %v", target["record_id"])
	}
	errs := m["errors"].([]doc)
	if len(errs) != 4 || errs[0]["message"] != "paseo_json_duplicate_key" || errs[0]["source"] != filepath.Join(dir, "bad.json") {
		t.Fatalf("issues: %v", errs)
	}
	b, err := json.Marshal(v)
	if err != nil || strings.Contains(string(b), private) {
		t.Fatal("unsanitized inventory")
	}
}

func TestUnknownT3DatabasePreventsReadWithoutChangingSource(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "userdata")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "statev2.sqlite")
	if err := os.WriteFile(src, []byte("malformed synthetic SQLite"), 0600); err != nil {
		t.Fatal(err)
	}
	v, rc := Run([]string{"records"}, options{"client": {"t3code"}, "t3code_root": {root}, "include_titles": {"true"}})
	if rc != 1 || v.(doc)["count"] != 0 || v.(doc)["goal_satisfied"] != false {
		t.Fatal("unreadable database accepted")
	}
	children, err := os.ReadDir(dir)
	if err != nil || len(children) != 1 || children[0].Name() != "statev2.sqlite" {
		t.Fatal("reader created a sidecar in source")
	}
	r, err := os.ReadFile(src)
	if err != nil || string(r) != "malformed synthetic SQLite" {
		t.Fatal("changed source file")
	}
}

func TestOfficeSDKDetectsOnlyTheSelectedLocalNames(t *testing.T) {
	root := t.TempDir()
	const picked = "91ad5fab-3456-4b81-abe4-01234567890a"
	const neighbor = "819d5fab-3456-4b81-abe4-01234567890a"
	dir := filepath.Join(root, "projects", "encoded-worktree")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	bytes := []byte{0xff, 0x00, 0xfa}
	for _, id := range []string{picked, neighbor} {
		if e := os.WriteFile(filepath.Join(dir, id+".jsonl"), bytes, 0600); e != nil {
			t.Fatal(e)
		}
	}
	files, e := officeSDK(root, map[string]bool{picked: true})
	if e != nil || len(files) != 1 || len(files[picked]) != 1 || files[picked][0]["path"] != filepath.Join(dir, picked+".jsonl") {
		t.Fatalf("typed SDK observations: %v, %v", files, e)
	}
	if _, e = officeSDK(root, map[string]bool{"opaque-foreign-id": true}); e == nil || e.Error() != "office_sdk_identity_unverified" {
		t.Fatal("accepted an opaque SDK id")
	}
}
