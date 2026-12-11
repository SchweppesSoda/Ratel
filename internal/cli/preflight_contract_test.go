package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingOperationAndConnectionPlan(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RATEL_CHECKOUT", root)
	path := filepath.Join(root, "missing.json")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	args := []string{"delete", "apply", "--client", "pi", "--pi-agent-dir", root, "--record-id", "sample", "--json"}
	rc := Main(args, strings.NewReader(""), &out, &diag)
	var result struct {
		Schema   string           `json:"schema_version"`
		Goal     string           `json:"goal_status"`
		Blockers []map[string]any `json:"blockers"`
	}
	if rc != 3 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &result) != nil ||
		result.Schema != "larj.operation-result.v1" || result.Goal != "blocked" ||
		len(result.Blockers) != 1 || result.Blockers[0]["blocker_code"] != "invalid_operation_scope" {
		t.Fatalf("delete apply: %d %s %s", rc, out.String(), diag.String())
	}
	for _, action := range []string{"claude-connect apply", "claude-import apply", "claude-import verify"} {
		args := append(strings.Fields("environment "+action), "--plan", path, "--json")
		if strings.HasSuffix(action, "apply") {
			args = append(args, "--approve", strings.Repeat("0", 64))
		}
		out.Reset()
		diag.Reset()
		rc := Main(args, strings.NewReader(""), &out, &diag)
		var body map[string]any
		if rc != 1 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &body) != nil ||
			body["status"] != "blocked" || body["code"] != "connection_io_or_plan_invalid" {
			t.Errorf("%s: %d %s %s", action, rc, out.String(), diag.String())
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != "go.mod" {
		t.Fatalf("unexpected preflight writes: %v, %v", entries, err)
	}
}
