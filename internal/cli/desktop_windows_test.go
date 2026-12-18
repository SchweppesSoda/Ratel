package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise routing, durable plan publication and cold status through the
// non-interactive surface. Never launch a provider or acknowledge closure.
func TestDesktopScopeRoundTrip(t *testing.T) {
	base := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "RATEL_CHECKOUT", "CODEX_HOME", "TEMP", "TMP", "TMPDIR"} {
		dir := filepath.Join(base, key)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
	}
	root, app, home := filepath.Join(base, "official"), filepath.Join(base, "APPDATA"), filepath.Join(base, "USERPROFILE")
	t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
	t.Setenv("T3CODE_HOME", filepath.Join(home, ".t3"))
	dirs := []string{filepath.Join(home, ".paseo", "agents"), filepath.Join(home, ".t3", "userdata"), filepath.Join(app, "CindyGlobal", "codex-accounts"), filepath.Join(app, "Paseo", "IndexedDB"), filepath.Join(app, "t3code-v2", "Session Storage")}
	for _, dir := range append(dirs, filepath.Join(root, "sqlite"), filepath.Join(root, "sessions")) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(base, "RATEL_CHECKOUT", "go.mod"), "module github.com/SchweppesSoda/Ratel\n")
	exe := filepath.Join(base, "fixture.exe")
	write(exe, "fixture")
	const id = "76afd414-ea70-4c38-8f6c-a5f877346435"
	path := filepath.Join(root, "sessions", id+".jsonl")
	data, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": root, "source": "cli"}})
	write(path, string(data))
	for _, dir := range []string{root, filepath.Join(root, "sqlite")} {
		db, err := sql.Open("sqlite", filepath.Join(dir, "state_5.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,rollout_path TEXT,source TEXT,archived INTEGER,cwd TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)")
		if err == nil && dir == root {
			_, err = db.Exec("INSERT INTO threads VALUES(?,?,?,0,?)", id, path, "cli", root)
		}
		if e := db.Close(); e != nil || err != nil {
			t.Fatal(e, err)
		}
	}
	call := func(args ...string) map[string]any {
		t.Helper()
		var out, diag bytes.Buffer
		rc := Main(append(args, "--progress", "--json"), strings.NewReader(""), &out, &diag)
		var result map[string]any
		if json.Unmarshal(out.Bytes(), &result) != nil || diag.Len() == 0 || result["modified"] == true || result["mutation_started"] == true || (rc == 0) != (result["goal_status"] == "complete" || result["goal_status"] == "ready") {
			t.Fatal(rc, out.String(), diag.String())
		}
		return result
	}
	common := []string{"--client", "native", "--engine", "codex", "--codex-home", root, "--record-id", id}
	inventory := call(append([]string{"records", "--inspect-clients"}, common...)...)
	if inventory["count"] != float64(1) || inventory["frontend_protection"].(map[string]any)["guardable_count"] != float64(5) {
		t.Fatal(inventory)
	}
	args := append([]string{"delete", "plan", "--codex-bin", exe}, common...)
	approved := call(args...)
	if approved["goal_status"] != "ready" || len(approved["plan_sha256"].(string)) != 64 {
		t.Fatal(approved)
	}
	status := []string{"operation", "status", "--operation-id", approved["operation_id"].(string)}
	if got := call(status...); got["goal_status"] != "ready" || got["plan_sha256"] != approved["plan_sha256"] {
		t.Fatal(got)
	}
	// An unstarted plan cannot stay ready after either kind of drift.
	write(exe, "changed")
	if got := call(status...); got["goal_status"] == "ready" {
		t.Error("modified binary still ready")
	}
	write(exe, "fixture")
	if err := os.Rename(exe, exe+".saved"); err != nil {
		t.Fatal(err)
	}
	write(exe, "fixture")
	if got := call(status...); got["goal_status"] == "ready" {
		t.Error("same bytes at a replaced executable accepted")
	}
	if err := os.Rename(exe+".saved", exe); err != nil {
		t.Fatal(err)
	}
	if got := call(status...); got["goal_status"] != "ready" {
		t.Fatal("original binary unavailable", got)
	}
	for _, dir := range dirs {
		write(filepath.Join(dir, "unrecognized"), "opaque")
	}
	if got := call(status...); got["goal_status"] == "ready" {
		t.Fatal("stale plan remained ready")
	}
	if got := call(args...); got["goal_status"] != "blocked" || len(got["blockers"].([]any)) != 5 || got["preflight_stage"] != "frontend_protection" {
		t.Fatal(got)
	}
}
