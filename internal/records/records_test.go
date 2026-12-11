package records

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const piFixtureID = "8d3be8a9-5658-485e-a572-6860d4f67a60"
const ccFixtureID = "026eef08-4733-4e05-b00d-6588396f486b"

func put(t *testing.T, path, text string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func isolate(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, k := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		v := filepath.Join(base, k)
		if e := os.Mkdir(v, 0700); e != nil {
			t.Fatal(e)
		}
		t.Setenv(k, v)
	}
	for _, k := range []string{"PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR", "CLAUDE_CONFIG_DIR", "PI_SESSION_FILE"} {
		t.Setenv(k, "")
	}
	return base
}
func TestPiBoundedSelectionAndExternalAlias(t *testing.T) {
	b := isolate(t)
	root := filepath.Join(b, "sessions")
	agent := filepath.Join(b, "independent")
	if e := os.Mkdir(agent, 0700); e != nil {
		t.Fatal(e)
	}
	leaf := filepath.Join(root, "one", "session.jsonl")
	put(t, leaf, "{\"type\":\"session\",\"id\":\""+piFixtureID+"\",\"version\":3}\n{\"type\":\"message\",\"message\":{\"role\":\"user\",\"content\":\"SYNTHETICBODY\"}}\n")
	put(t, filepath.Join(root, "two", "other.jsonl"), "{\"type\":\"session\",\"id\":\"other\"}\n")
	o := options{"pi_agent_dir": {agent}, "pi_session_dir": {root}, "platform": {"pi"}, "record_id": {piFixtureID[:6]}}
	got, code := Run([]string{"records"}, o)
	r := got.(doc)
	if code != 0 || r["pi_count"] != 1 {
		t.Fatal(r)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "SYNTHETICBODY") || strings.Contains(string(raw), "_file\"") {
		t.Fatal("content or private paths leaked")
	}
	t.Setenv("PI_SESSION_FILE", leaf)
	got, code = Run([]string{"records"}, o)
	row := got.(doc)["pi_sessions"].([]doc)[0]
	if code != 0 || row["deletable"] != false || row["active"] != true {
		t.Fatal(row)
	}
	t.Setenv("PI_SESSION_FILE", "")
	remote, e := Remote("pi", root, agent)
	if e != nil || len(remote) != 2 || remote[0]["path"] != leaf {
		t.Fatal(remote, e)
	}
	external := filepath.Join(b, "external-link.jsonl")
	if err := os.Link(leaf, external); err == nil {
		delete(o, "platform")
		o["client"] = []string{"pi"}
		got, code = Run([]string{"records"}, o)
		alias := got.(doc)["file_aliases"].(doc)["entries"].([]doc)[0]
		if code != 0 || alias["hardlink_count_matches"] != false || alias["alias_coverage_complete"] != false {
			t.Fatal(alias)
		}
	}
	put(t, filepath.Join(root, "one", "deep", "not-read.jsonl"), "{broken\n")
	if _, e = Remote("pi", root, agent); e == nil {
		t.Fatal("deep unqualified layout passed")
	}
}
func TestClaudeManifestOwnershipAndBadCopy(t *testing.T) {
	b := isolate(t)
	root := filepath.Join(b, "claude")
	p := filepath.Join(root, "projects", "one")
	put(t, filepath.Join(p, ccFixtureID+".jsonl"), "{\"sessionId\":\""+ccFixtureID+"\",\"content\":\"SYNTHETICBODY\"}\n")
	put(t, filepath.Join(root, "debug", ccFixtureID+".txt"), "owned")
	put(t, filepath.Join(root, "debug", ccFixtureID+".bak"), "neighbor")
	put(t, filepath.Join(root, "todos", ccFixtureID+"-agent-ok_1.json"), "owned")
	put(t, filepath.Join(root, "todos", ccFixtureID+"-agent-.json"), "neighbor")
	o := options{"platform": {"claude"}, "claude_config_dir": {root}}
	got, code := Run([]string{"records"}, o)
	rows := got.(doc)["claude_sessions"].([]doc)
	if code != 0 || len(rows) != 1 {
		t.Fatal(got)
	}
	m := rows[0]["manifest"].([]doc)
	if len(m) != 3 {
		t.Fatal(m)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "SYNTHETICBODY") || strings.Contains(string(raw), ".bak") {
		t.Fatal("neighbor or body entered the result")
	}
	remote, e := Remote("claude", root, "")
	if e != nil || len(remote) != 1 || len(remote[0]) != 1 || remote[0]["record_id"] != ccFixtureID {
		t.Fatal(remote, e)
	}
	put(t, filepath.Join(root, "projects", "bad", ccFixtureID+".jsonl"), "{\"sessionId\":\"unrelated\"}\n")
	got, code = Run([]string{"records"}, o)
	rows = got.(doc)["claude_sessions"].([]doc)
	if code == 0 || len(rows) != 1 || rows[0]["deletable"] != false || rows[0]["classification"] != "inventory_incomplete" {
		t.Fatal(got)
	}
	if _, e = Remote("claude", root, ""); e == nil {
		t.Fatal("incomplete store accepted remotely")
	}
}
func TestClientSelectionMustIdentifyOneQualifiedRecord(t *testing.T) {
	b := isolate(t)
	root := filepath.Join(b, "pi")
	agent := filepath.Join(b, "agent")
	for _, part := range []string{"ac", "ab"} {
		put(t, filepath.Join(root, part, "s.jsonl"), "{\"type\":\"session\",\"id\":\"shared-"+part+"\"}\n")
	}
	o := options{"client": {"pi"}, "pi_agent_dir": {agent}, "pi_session_dir": {root}, "record_id": {"shared-"}}
	got, code := Run([]string{"records"}, o)
	if code == 0 || got.(doc)["goal_satisfied"] != false {
		t.Fatal(got)
	}
	o["record_id"] = []string{"shared-ab"}
	got, code = Run([]string{"records"}, o)
	if code != 0 || got.(doc)["count"] != 1 || got.(doc)["targets"].([]doc)[0]["record_id"] != "shared-ab" {
		t.Fatal(got)
	}
	o["all_projects"] = []string{"true"}
	got, code = Run([]string{"records"}, o)
	if code == 0 {
		t.Fatal(got)
	}
	f := filepath.Join(os.Getenv("APPDATA"), "Cindy", "cindy-local-v1.db")
	put(t, f, "SYNTHETIC_DB_NEVER_READ")
	delete(o, "all_projects")
	got, code = Run([]string{"records"}, o)
	if code == 0 || got.(doc)["goal_status"] != "blocked" {
		t.Fatal(got)
	}
}
