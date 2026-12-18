package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestNativePlanProgress(t *testing.T) {
	var out, diag bytes.Buffer
	rc := Main([]string{"delete", "plan", "--client", "native", "--progress", "--json"}, strings.NewReader(""), &out, &diag)
	if rc != 3 || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "--progress") {
		t.Fatal(rc, out.String())
	}
	lines := strings.Split(strings.TrimSpace(diag.String()), "\n")
	if len(lines) != 2 || !json.Valid([]byte(lines[0])) || !json.Valid([]byte(lines[1])) || !strings.Contains(lines[1], `"blocker_count":1`) {
		t.Fatal(diag.String())
	}
}

func TestCindyOrphanScopeRefusal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RATEL_CHECKOUT", root)
	for _, args := range [][]string{
		{"records", "--client", "native", "--engine", "codex"},
		{"delete", "run", "--client", "cindy", "--engine", "codex", "--yes", "--clients-closed"},
		{"delete", "plan", "--client", "cindy", "--engine", "claude"},
		{"delete", "plan", "--client", "cindy", "--engine", "codex", "--cindy-remote-plan", filepath.Join(root, "remote.json")},
	} {
		var out, diag bytes.Buffer
		rc := Main(append(args, "--cindy-orphans", "--cindy-root", root, "--cindy-db", filepath.Join(root, "cindy-owner.db"), "--cindy-codex-home", filepath.Join(root, "home"), "--record-id", "a0000000-0000-4000-8000-000000000000", "--json"), strings.NewReader(""), &out, &diag)
		if rc == 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "--cindy-orphans requires") {
			t.Fatal(args, rc, out.String(), diag.String())
		}
	}
}

func TestNativeSelectionRefusal(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "RATEL_CHECKOUT"} {
		t.Setenv(key, root)
	}
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	t.Chdir(root)
	if err := os.WriteFile("go.mod", []byte("module github.com/SchweppesSoda/Ratel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(code int, blocker string, args ...string) map[string]any {
		t.Helper()
		var out, diag bytes.Buffer
		rc := Main(append(args, "--json"), strings.NewReader(""), &out, &diag)
		var body map[string]any
		if rc != code || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &body) != nil || body["goal_status"] != "blocked" ||
			body["modified"] == true || body["mutation_started"] == true {
			t.Fatalf("%v: %d %s %s", args, rc, out.String(), diag.String())
		}
		blocks := body["blockers"].([]any)
		if len(blocks) != 1 || blocks[0].(map[string]any)["blocker_code"] != blocker {
			t.Fatalf("wrong blocker: %s", out.String())
		}
		return body
	}
	agent := filepath.Join(root, "pi")
	args := []string{"--client", "pi", "--pi-agent-dir", agent, "--record-id", "sample"}
	check(3, "clients_closed_ack_required", append([]string{"delete", "run"}, args...)...)
	if _, err := os.Stat(".agent-manager-state"); !os.IsNotExist(err) {
		t.Fatal("unacknowledged run created state", err)
	}
	response := check(3, "record_not_found", append([]string{"delete", "plan"}, args...)...)
	id := response["operation_id"].(string)
	d, err := legacy.ReadPlan(response["plan_path"].(string))
	if err != nil || d["operation_id"] != id || d["plan_sha256"] != response["plan_sha256"] ||
		len(d["actions"].([]any)) != 0 || len(d["child_batches"].([]any)) != 0 {
		t.Fatal("unexpected refusal plan", d, err)
	}
	if err := os.MkdirAll(filepath.Join(agent, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(agent, "sessions", "sample.jsonl")
	data := []byte("{\"type\":\"session\",\"id\":\"sample\",\"version\":3}\n")
	if err := os.WriteFile(session, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"status", "verify"} {
		check(3, "record_not_found", "operation", verb, "--operation-id", id)
	}
	check(3, "record_not_found", "delete", "apply", "--operation-id", id, "--authorized-plan-sha256", d["plan_sha256"].(string), "--clients-closed")
	if got, err := os.ReadFile(session); err != nil || !bytes.Equal(got, data) {
		t.Fatal("refusal became executable", err)
	}
	check(2, "magpie_discovery_failed", "environment", "magpie-cleanup", "prepare",
		"--native-plan", filepath.Join(root, "missing.json"), "--runtime-binary", filepath.Join(root, "missing.exe"))
}
