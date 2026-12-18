package t3binding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBindingPolicyAndSettings(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "userdata")
	if e := os.Mkdir(data, 0700); e != nil {
		t.Fatal(e)
	}
	config := filepath.Join(data, "settings.json")
	if e := os.WriteFile(config, []byte(`{"providerInstances":{"codex":{"driver":"codex","config":{"homePath":"chosen"}}},"providers":{"codex":{"homePath":"old"},"pi":{"enabled":false,"launchArgs":"--custom"}}}`), 0600); e != nil {
		t.Fatal(e)
	}
	opts := map[string][]string{"t3code_root": {dir}}
	_, e := prepare(opts, func() bool { return false })
	result, code := outcome(e)
	d := result.(map[string]any)
	if code != 1 || d["blockers"].(blockList)[0]["blocker_code"] != "t3code_managed_provider_requires_explicit_bindings" {
		t.Fatal(result)
	}
	m, _, e := settings(config)
	if e != nil {
		t.Fatal(e)
	}
	codex := m["codex"].(map[string]any)["config"].(map[string]any)
	pi := m["pi"].(map[string]any)["config"].(map[string]any)
	if codex["homePath"] != "chosen" || has(pi, "enabled") || pi["launchArgs"] != "--custom" {
		t.Fatal(m)
	}
	if e = os.WriteFile(config, []byte(`{"providerInstances":{},"providerInstances":{}}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = settings(config); e == nil {
		t.Fatal("duplicate provider configuration accepted")
	}
}
func TestT3JointEnvironmentSpelling(t *testing.T) {
	if filepath.Separator != '\\' {
		t.Skip("Windows environment name comparison")
	}
	for _, env := range []any{
		object{"codex_home": "first", "CODEX_HOME": "second"},
		[]any{object{"name": "CODEX_HOME", "value": "first"}, object{"name": "Codex_Home", "value": "second"}},
	} {
		if _, err := envValue(object{"environment": env}, "CODEX_HOME"); err == nil {
			t.Fatal("accepted ambiguous home")
		}
	}
	if got, err := envValue(object{"environment": object{"codex_home": "other"}}, "CODEX_HOME"); err != nil || got != "other" {
		t.Fatalf("missed override: %q %v", got, err)
	}
}

func TestExactASCIIManifest(t *testing.T) {
	m := object{"schema_version": "one", "profile_root": "根😀", "environment_id": "id", "runtime_binaries": []string{"<ui>"}, "native_stores": []object{{"thread_id": "t", "engine": "pi", "root": "r", "agent_dir": "a"}}, "desktop_profiles": []object{}}
	raw, e := exportManifest(m)
	if e != nil {
		t.Fatal(e)
	}
	want := "{\n  \"schema_version\": \"one\",\n  \"profile_root\": \"\\u6839\\ud83d\\ude00\",\n  \"environment_id\": \"id\",\n  \"runtime_binaries\": [\n    \"<ui>\"\n  ],\n  \"native_stores\": [\n    {\n      \"thread_id\": \"t\",\n      \"engine\": \"pi\",\n      \"root\": \"r\",\n      \"agent_dir\": \"a\"\n    }\n  ],\n  \"desktop_profiles\": []\n}\n"
	if string(raw) != want {
		t.Fatalf("serialized manifest %s", raw)
	}
}

func TestPiJointNightlyEnvironment(t *testing.T) {
	base := t.TempDir()
	bin := filepath.Join(base, "pi.exe")
	p := JointProvider{Engine: "pi", AgentDir: filepath.Join(base, "agent"), Root: filepath.Join(base, "records"), Runtimes: []string{bin}}
	instance := object{"driver": "pi", "config": object{"binaryPath": bin},
		"environment": object{"PI_CODING_AGENT_DIR": p.AgentDir, "PI_CODING_AGENT_SESSION_DIR": p.Root}}
	if p.matches(instance) {
		t.Fatal("accepted settings that Nightly discards")
	}
	instance["environment"] = []any{object{"name": "PI_CODING_AGENT_DIR", "value": p.AgentDir}, object{"name": "PI_CODING_AGENT_SESSION_DIR", "value": p.Root}}
	if !p.matches(instance) {
		t.Fatal("independent roots not recognized")
	}
	agy := JointProvider{Engine: "antigravity", Antigravity: map[string]map[string]any{"instance": {}}}
	instance["driver"] = "antigravity"
	instance["environment"] = object{"USERPROFILE": base}
	if agy.matches(instance) {
		t.Fatal("ignored Antigravity override accepted")
	}
	instance["environment"] = []any{object{"name": "USERPROFILE", "value": base}}
	if !agy.matches(instance) {
		t.Fatal("qualified Antigravity environment rejected")
	}
}
func TestManagedReleaseEvidence(t *testing.T) {
	root := t.TempDir()
	id := "af7804393ae80a4f956c6b3b324b53b0b4423101342d9ab6ac4ea2a054197e86"
	base := filepath.Join(root, "tools", "antigravity-acp", "win32-x64")
	dir := filepath.Join(base, "versions", id)
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	put := func(path string, v any) {
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	put(filepath.Join(base, "active.json"), object{"releaseId": id})
	m := object{"releaseId": id, "version": "1.4.5"}
	for key, name := range map[string]string{"executable": "agy_acp_server.exe", "harness": "localharness_external.exe"} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
		m[key] = object{"name": name, "bytes": 7}
	}
	path := filepath.Join(dir, ".install-complete.json")
	put(path, m)
	s := selection{root: root, metadata: map[string]resource{}}
	if bin, e := s.managedBinary(); e != nil || bin != filepath.Join(dir, "agy_acp_server.exe") || len(s.metadata) != 2 {
		t.Fatal(bin, e)
	}
	m["harness"].(map[string]any)["bytes"] = 8
	put(path, m)
	if _, e := s.managedBinary(); e == nil {
		t.Fatal("mismatched helper size accepted")
	}
}
