package connection

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The child represents a disposable product process, including its own SQLite
// commit. The manager sees only the product interface and its cold readback.
const sampleNative = "671b5ce4-4805-4365-b760-3f1ab8681841"
const sampleAgent = "aa5314c8-de6c-4e63-aeac-d05184ffe645"

func TestMain(m *testing.M) {
	if os.Getenv("RATEL_TEST_IMPORT_PROCESS") == "synthetic" {
		os.Exit(fixtureProduct(os.Args[1:]))
	}
	os.Exit(m.Run())
}
func fixtureProduct(args []string) int {
	if len(args) == 0 {
		return 2
	}
	switch args[0] {
	case "--version":
		fmt.Println("0.20.0")
		return 0
	case "import":
		if len(args) == 2 && args[1] == "--help" {
			fmt.Println("--provider --cwd --home --json")
			return 0
		}
		if len(args) != 9 || args[2] != "--provider" || args[4] != "--cwd" || args[6] != "--home" {
			return 2
		}
		row := doc{"id": sampleAgent, "provider": args[3], "cwd": args[5], "createdAt": "t0", "updatedAt": "t1", "persistence": doc{"provider": args[3], "sessionId": args[1]}}
		raw, _ := json.Marshal(row)
		if os.WriteFile(filepath.Join(args[7], "agents", sampleAgent+".json"), raw, 0600) != nil {
			return 1
		}
		if os.Getenv("RATEL_TEST_DROP_REPLY") != "" {
			return 1
		}
		json.NewEncoder(os.Stdout).Encode(doc{"agentId": sampleAgent, "provider": args[3], "cwd": args[5], "title": "PRIVATE_BODY"})
		return 0
	}
	if strings.HasSuffix(args[0], "bin.mjs") {
		switch args[3] {
		case "issue":
			fmt.Println(`{"sessionId":"synthetic","token":"PRIVATE_TOKEN"}`)
			return 0
		case "revoke":
			if os.WriteFile(filepath.Join(os.Getenv("T3CODE_HOME"), "revoked"), []byte("synthetic"), 0600) != nil {
				return 1
			}
			return 0
		}
	}
	if filepath.Ext(args[0]) == ".cjs" {
		var q doc
		if e := json.NewDecoder(os.Stdin).Decode(&q); e != nil || q["token"] != "PRIVATE_TOKEN" {
			return 1
		}
		project := os.Getenv("RATEL_TEST_IMPORT_CWD")
		switch q["tag"] {
		case "agentSessions.scan":
			json.NewEncoder(os.Stdout).Encode(doc{"candidates": []doc{{"projectId": "project-1", "path": project, "threadCount": 1, "sources": []string{"claudeAgent"}}}})
			return 0
		case "agentSessions.import":
			if obj(q["payload"])["expectedWorkspaceRoot"] != project {
				return 1
			}
			db, e := sql.Open("sqlite", filepath.Join(os.Getenv("T3CODE_HOME"), "userdata", "statev2.sqlite"))
			if e != nil {
				return 1
			}
			defer db.Close()
			_, e = db.Exec(`INSERT INTO orchestration_v2_projection_threads VALUES ('import:1','project-1',NULL);
INSERT INTO orchestration_v2_projection_provider_threads VALUES ('import:1','1','claudeAgent','claudeAgent','{"nativeThreadRef":{"strength":"strong","driver":"claudeAgent","nativeId":"synthetic"}}')`)
			if e != nil {
				return 1
			}
			fmt.Println(`{"importedCount":1,"skippedCount":0}`)
			return 0
		}
	}
	return 2
}
func TestImportProductRoundtrip(t *testing.T) {
	for _, target := range []string{"paseo", "t3code"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			home := filepath.Join(dir, "native")
			project := filepath.Join(dir, "project")
			profile := filepath.Join(dir, "profile")
			for _, p := range []string{home, project, filepath.Join(profile, "agents"), filepath.Join(profile, "userdata")} {
				if e := os.MkdirAll(p, 0700); e != nil {
					t.Fatal(e)
				}
			}
			write := func(p string, b []byte) {
				t.Helper()
				if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(p, b, 0600); e != nil {
					t.Fatal(e)
				}
			}
			save := func(p string, v doc) {
				t.Helper()
				b, e := json.Marshal(v)
				if e != nil {
					t.Fatal(e)
				}
				write(p, b)
			}
			name := "paseo-cli.exe"
			if target == "t3code" {
				name = "T3 Code (Nightly).exe"
			}
			exe := filepath.Join(dir, name)
			self, e := os.Executable()
			if e != nil {
				t.Fatal(e)
			}
			src, e := os.Open(self)
			if e != nil {
				t.Fatal(e)
			}
			dest, e := os.OpenFile(exe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
			if e != nil {
				t.Fatal(e)
			}
			_, e = io.Copy(dest, src)
			src.Close()
			ce := dest.Close()
			if e != nil || ce != nil {
				t.Fatal(e, ce)
			}
			claude := filepath.Join(dir, "claude.exe")
			write(claude, []byte("inert"))
			t.Setenv("RATEL_TEST_IMPORT_PROCESS", "synthetic")
			t.Setenv("RATEL_TEST_IMPORT_CWD", project)
			opts := map[string][]string{"target": {target}, "profile": {profile}, "executable": {exe}, "project": {project}, "out": {filepath.Join(dir, "plan.json")}}
			if target == "paseo" {
				write(filepath.Join(profile, "server-id"), []byte("srv_fixture"))
				save(filepath.Join(profile, "paseo.pid"), doc{"serverId": "srv_fixture", "pid": 9, "startedAt": "fixture", "listen": "127.0.0.1:6767"})
				save(filepath.Join(profile, "config.json"), doc{"version": 1, "agents": doc{"providers": doc{"claude-cindy": doc{"extends": "claude", "command": []string{claude}, "env": doc{"CLAUDE_CONFIG_DIR": home}}}}})
				canonical, _ := filepath.EvalSymlinks(project)
				encoded := strings.Map(func(r rune) rune {
					if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
						return r
					}
					return '-'
				}, canonical)
				path := filepath.Join(home, "projects", encoded, sampleNative+".jsonl")
				save(path, doc{"type": "user", "sessionId": sampleNative, "cwd": project, "message": doc{"content": "PRIVATE_BODY"}})
				opts["native_id"], opts["native_transcript"] = []string{sampleNative}, []string{path}
			} else {
				opts["project_id"] = []string{"project-1"}
				write(filepath.Join(dir, "resources", "server.asar"), []byte("fixture"))
				write(filepath.Join(profile, "userdata", "environment-id"), []byte("env_fixture"))
				save(filepath.Join(profile, "userdata", "server-runtime.json"), doc{"version": 1, "pid": 9, "origin": "http://127.0.0.1:7733", "port": 7733, "serverVersion": "0.2.0", "startedAt": "fixture", "ownerId": "test"})
				save(filepath.Join(profile, "userdata", "settings.json"), doc{"providerInstances": doc{"claudeAgent": doc{"driver": "claudeAgent", "config": doc{"binaryPath": claude, "homePath": home}}}})
				db, e := sql.Open("sqlite", filepath.Join(profile, "userdata", "statev2.sqlite"))
				if e != nil {
					t.Fatal(e)
				}
				_, e = db.Exec(`CREATE TABLE projection_projects(project_id,workspace_root,deleted_at);
CREATE TABLE orchestration_v2_projection_threads(thread_id,project_id,deleted_at);
CREATE TABLE orchestration_v2_projection_provider_threads(thread_id,provider_thread_id,driver,provider_instance_id,payload_json)`)
				if e == nil {
					_, e = db.Exec("INSERT INTO projection_projects VALUES(?,?,NULL)", "project-1", project)
				}
				db.Close()
				if e != nil {
					t.Fatal(e)
				}
			}
			keeper := filepath.Join(profile, "keeper")
			write(keeper, []byte("neighbor"))
			p, rc := Import("prepare", opts)
			if rc != 0 {
				t.Fatal(p)
			}
			apply := map[string][]string{"plan": opts["out"], "approve": {"wrong"}}
			r, rc := Import("apply", apply)
			if rc != 1 || r["code"] != "import_plan_approval_required" {
				t.Fatal(r)
			}
			r, rc = Import("verify", apply)
			if rc != 1 || r["status"] != "not_observed" {
				t.Fatal(r)
			}
			apply["approve"] = []string{str(p["plan_sha256"])}
			if target == "t3code" {
				r, rc = Import("apply", apply)
				if rc != 1 || r["code"] != "t3code_import_project_history_approval_required" {
					t.Fatal(r)
				}
				apply["accept_project_history"] = []string{"true"}
			}
			if target == "paseo" {
				t.Setenv("RATEL_TEST_DROP_REPLY", "1")
			}
			r, rc = Import("apply", apply)
			if target == "paseo" {
				if rc != 1 || r["status"] != "unknown" {
					t.Fatal(r)
				}
			} else if rc != 0 || r["status"] != "imported" {
				t.Fatal(r)
			}
			r, rc = Import("verify", apply)
			if rc != 0 || r["status"] != "observed" {
				t.Fatal(r)
			}
			if target == "paseo" {
				r, rc = Import("apply", apply)
				if rc != 0 || r["status"] != "already_imported" {
					t.Fatal(r)
				}
			} else if b, e := os.ReadFile(filepath.Join(profile, "revoked")); e != nil || string(b) != "synthetic" {
				t.Fatal("session revoke was not observed", e)
			}
			b, e := os.ReadFile(keeper)
			if e != nil || !bytes.Equal(b, []byte("neighbor")) {
				t.Fatal("neighbor changed", e)
			}
			raw, _ := json.Marshal(r)
			if bytes.Contains(raw, []byte("PRIVATE")) {
				t.Fatal("private data in receipt")
			}
		})
	}
}
