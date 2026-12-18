package native

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProviderFamily(t *testing.T) {
	for _, scenario := range []string{"complete", "interrupted", "index_replaced_before_root"} {
		t.Run(scenario, func(t *testing.T) { providerFamily(t, scenario) })
	}
}

func isolatedProviderHome(t *testing.T) string {
	t.Helper()
	root := isolatedOperationHome(t)
	// No inherited provider credentials, managed proxies, IPC addresses,
	// Git configuration, client session IDs or desktop launcher overrides.
	allowed := strings.Fields(`SYSTEMROOT WINDIR COMSPEC SYSTEMDRIVE PATHEXT PROCESSOR_ARCHITECTURE NUMBER_OF_PROCESSORS
		HOME USERPROFILE APPDATA LOCALAPPDATA PROGRAMDATA RATEL_CHECKOUT LOCAL_AGENT_MANAGER_LOCK_DIR
		XDG_CONFIG_HOME CODEX_HOME TMP TEMP TMPDIR RATEL_TEST_CODEX_BIN`)
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		if name != "" && !slices.Contains(allowed, strings.ToUpper(name)) {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(name, "http://127.0.0.1:0")
	}
	const config = `cli_auth_credentials_store = "file"
check_for_update_on_startup = false
[analytics]
enabled = false
[features]
plugins = false
apps = false
`
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	// The provider may start a marketplace clone that outlives stdio.
	// The fixture needs only the explicit binary and Windows system tools.
	t.Setenv("PATH", filepath.Join(os.Getenv("SystemRoot"), "System32"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	// Windows helpers may briefly retain their working directory after the
	// stdio server exits. Wait for release of this fixture only, before the
	// testing package removes its private temporary tree.
	t.Cleanup(func() {
		deadline := time.Now().Add(12 * time.Second)
		for {
			err := os.Rename(root, root+".closed")
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Error(err)
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	})
	return root
}

func providerStore(t *testing.T) (root, binary string, db *sql.DB) {
	t.Helper()
	binary = os.Getenv("RATEL_TEST_CODEX_BIN")
	if binary == "" {
		t.Skip("optional Codex executable")
	}
	root = isolatedProviderHome(t)
	return root, binary, startProviderFixture(t, root, binary)
}

func startProviderFixture(t *testing.T, root, binary string) *sql.DB {
	t.Helper()
	image, err := observeRuntime(binary)
	if err != nil {
		t.Fatal(err)
	}
	start := func() *server {
		s, e := openServer(root, binary, image.digest, 30*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	start().close()
	db, err := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxIdleConns(0)
	return db
}

func providerThread(t *testing.T, db *sql.DB, root, id, parent, role string) string {
	t.Helper()
	return providerProjectThread(t, db, root, root, id, parent, role)
}

func providerProjectThread(t *testing.T, db *sql.DB, root, project, id, parent, role string) string {
	t.Helper()
	path := filepath.Join(root, "sessions", "2026", "12", "11", "rollout-2026-12-11T00-00-00-"+id+".jsonl")
	meta := doc{"id": id, "timestamp": "2026-12-11T00:00:00Z", "cwd": project, "originator": "codex_cli_rs", "cli_version": "0.174.0", "source": "cli"}
	source := "cli"
	switch role {
	case "spawn":
		meta["source"] = doc{"subagent": doc{"thread_spawn": doc{"parent_thread_id": parent, "depth": 1}}}
		source = canonical(meta["source"])
	case "guardian", "index-only":
		meta["source"] = doc{"subagent": doc{"other": "guardian"}}
		source = canonical(meta["source"])
		meta["parent_thread_id"] = parent
		meta["thread_source"] = "guardian_review"
	case "cli":
	default:
		t.Fatal("unknown fixture role", role)
	}
	if role != "index-only" {
		put(t, path, doc{"timestamp": "2026-12-11T00:00:00Z", "type": "session_meta", "payload": meta})
	}
	if _, err := db.Exec(`insert into threads(id,rollout_path,created_at,updated_at,source,model_provider,cwd,title,sandbox_policy,approval_mode) values(?,?,1,1,?,'openai',?,'fixture','"read-only"','never')`, id, path, source, project); err != nil {
		t.Fatal(err)
	}
	return canonical(doc{"id": id, "thread_name": "fixture", "updated_at": "2026-12-11T00:00:00Z"}) + "\n"
}

func seedProviderFamily(t *testing.T, standalone ...string) (root, binary string, ids []string, keeper string) {
	t.Helper()
	root, binary, db := providerStore(t)
	const parent = "74cc5d50-93b2-4c7e-8f4a-0cf170812655"
	const child = "204778ce-6c6a-42cb-a6f1-4bab32cae1dd"
	const review = "100078ce-6c6a-42cb-a6f1-4bab32cae1dd"
	const second = "110078ce-6c6a-42cb-a6f1-4bab32cae1dd"
	keeper = "77290ec9-5e82-468d-9c96-91674a7c3208"
	index := providerThread(t, db, root, parent, "", "cli")
	index += providerThread(t, db, root, child, parent, "spawn")
	index += providerThread(t, db, root, review, child, "guardian")
	index += providerThread(t, db, root, keeper, "", "cli")
	index += providerThread(t, db, root, second, child, "guardian")
	for _, id := range standalone {
		index += providerThread(t, db, root, id, "", "index-only")
	}
	if _, err := db.Exec("INSERT INTO thread_spawn_edges(parent_thread_id,child_thread_id,status) VALUES(?,?,'open')", parent, child); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, aggregateName), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	return root, binary, []string{review, second, child, parent}, keeper
}

func providerFamily(t *testing.T, scenario string) {
	root, binary, ids, keeper := seedProviderFamily(t)
	review, second, child, parent := ids[0], ids[1], ids[2], ids[3]
	plan, p, err := buildTopDelete(root, binary, ids, "fixture-family", filepath.Join(root, "unused"), nil)
	if err != nil || canonical(p.requests) != canonical([]string{review, second, parent}) || canonical(plan["native_parent_writer"].(doc)["thread_delete_requests"]) != canonical(p.requests) {
		t.Fatal(err, p.requests)
	}
	d, err := frozenDocument(p)
	if err != nil {
		t.Fatal(err)
	}
	o := options{"codex_home": {root}, "codex_bin": {binary}, "thread_id": {parent}}
	calls := 0
	run := func() (doc, error) {
		return executeNativeBatch(o, p, 30*time.Second, d, func(*server) error {
			calls++
			if scenario == "interrupted" && calls == 2 {
				return errors.New("fixture interrupted")
			}
			if scenario == "index_replaced_before_root" && calls == 3 {
				path := filepath.Join(root, aggregateName)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".previous"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		})
	}
	result, err := run()
	if scenario != "complete" {
		wantCalls, retained := 2, []string{second, child, parent, keeper}
		if scenario == "index_replaced_before_root" {
			wantCalls, retained = 3, []string{child, parent, keeper}
		}
		if err != nil || result["goal_status"] != "unknown" || result["modified"] != true || result["mutation_started"] != true || calls != wantCalls {
			t.Fatal(err, result, calls)
		}
		if _, err := run(); err != nil || calls != wantCalls {
			t.Fatal("replayed family", err, calls)
		}
		now := preparedSnapshot(root)
		if canonical(now.ids()) != canonical(retained) {
			t.Fatal(now.ids())
		}
		if fact, err := p.proof.verifyEnd(true, p.proof.keepers()); err == nil || !fact.Modified {
			t.Fatal("lost partial mutation", fact, err)
		}
		return
	}
	if err != nil || result["goal_status"] != "complete" || calls != 3 {
		t.Fatal(err, result, calls)
	}
	if _, err = p.proof.verifyEnd(true, p.proof.keepers()); err != nil {
		t.Fatal(err)
	}
}
