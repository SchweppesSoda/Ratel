package native

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Use the built CLI to exercise cold plan loading across the native/Cindy
// package boundary. Both providers and the manager use temporary data.
func TestCindyProviderFamily(t *testing.T) {
	cli, bin := os.Getenv("RATEL_TEST_RATEL_BIN"), os.Getenv("RATEL_TEST_CODEX_BIN")
	if !filepath.IsAbs(cli) || !filepath.IsAbs(bin) {
		t.Skip("optional Ratel and Codex executables")
	}
	for _, layout := range []string{"embedded", "external", "orphan"} {
		t.Run(layout, func(t *testing.T) {
			root := isolatedProviderHome(t)
			profile := filepath.Join(os.Getenv("APPDATA"), "CindyGlobal")
			profiles := independentProfiles(t)
			if err := os.Mkdir(filepath.Join(os.Getenv("APPDATA"), "Cindy"), 0700); err != nil {
				t.Fatal(err)
			}
			if layout != "external" {
				embedded := filepath.Join(profile, "codex-home")
				if err := os.Mkdir(embedded, 0700); err != nil {
					t.Fatal(err)
				}
				// Keep the isolated provider's disabled background services
				// when rebinding the fixture to Cindy's embedded Home.
				config, err := os.ReadFile(filepath.Join(root, "config.toml"))
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(embedded, "config.toml"), config, 0600); err != nil {
					t.Fatal(err)
				}
				root = embedded
				t.Setenv("CODEX_HOME", root)
			}
			// A closed app-server can still trigger a delayed directory
			// notification under tmp/arg0-windows. Bootstrap elsewhere so
			// the location-only phase really has a quiescent native Home.
			bootstrap := t.TempDir()
			config, err := os.ReadFile(filepath.Join(root, "config.toml"))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(bootstrap, "config.toml"), config, 0600); err != nil {
				t.Fatal(err)
			}
			seed := startProviderFixture(t, bootstrap, bin)
			nativeDB := filepath.Join(root, "state_5.sqlite")
			if _, err = seed.Exec("VACUUM INTO ?", nativeDB); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", nativeDB)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxIdleConns(0)
			ids := []string{"74cc5d50-93b2-4c7e-8f4a-0cf170812655", "100078ce-6c6a-42cb-a6f1-4bab32cae1dd", "110078ce-6c6a-42cb-a6f1-4bab32cae1dd"}
			const keeper = "77290ec9-5e82-468d-9c96-91674a7c3208"
			mixedPaseoT3(t, profiles, ids)
			index := providerThread(t, db, root, ids[0], "", "cli") + providerThread(t, db, root, keeper, "", "cli")
			for _, id := range ids[1:] {
				index += providerThread(t, db, root, id, ids[0], "guardian")
			}
			if err := os.WriteFile(filepath.Join(root, aggregateName), []byte(index), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(profile, "cindy-owner.db")
			owner := legacy.CindyOwnerDigest(path)
			account := "cindy-" + owner[:12] + "-" + keeper
			bindings := doc{}
			const missing = "aa12ae4a-cd90-4010-a099-0cf170812655"
			if layout == "external" {
				bindings["openai:native:"+ids[0]] = doc{"providerId": "openai", "accountId": account}
				bindings["openai:native:"+missing] = doc{"providerId": "openai", "accountId": account}
			}
			put(t, filepath.Join(profile, "owners", owner[:20], "subscription-accounts.json"), doc{
				"bindings": bindings, "pools": doc{"openai": doc{"accounts": []doc{{"id": account, "linkedLogin": doc{"directory": root, "identity": "fixture", "accountKey": owner}}}}}})
			location := filepath.Join(profile, "codex-accounts", owner, "thread-index", "locations", ids[0]+".json")
			var rollout string
			if err := db.QueryRow("SELECT rollout_path FROM threads WHERE id=?", ids[0]).Scan(&rollout); err != nil {
				t.Fatal(err)
			}
			put(t, location, doc{"threadId": ids[0], "path": rollout, "sqliteHome": root})
			fixture, err := os.ReadFile(filepath.Join("..", "cindyrecords", "testdata", "cindy_0176_empty.db.gz"))
			if err != nil {
				t.Fatal(err)
			}
			gz, err := gzip.NewReader(bytes.NewReader(fixture))
			if err != nil {
				t.Fatal(err)
			}
			image, err := io.ReadAll(gz)
			if err != nil {
				t.Fatal(err)
			}
			gz.Close()
			if err = os.WriteFile(path, image, 0600); err != nil {
				t.Fatal(err)
			}
			untouched := path + ".bak.2026-12-07T12-00-00-001Z"
			if err = os.WriteFile(untouched, image, 0600); err != nil {
				t.Fatal(err)
			}
			original := sha(image)
			front, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer front.Close()
			if _, err = front.Exec(`INSERT INTO sessions(id,sdk_session_id,agent_kind,working_dir,created_at,updated_at)
   VALUES('A',?,'codex','same',1,1),('B',?,'codex','same',1,1);
   INSERT INTO messages(id,client_id,session_id,role,content,created_at) VALUES('ma','ca','A','user','alpha',1),('mb','cb','B','user','bravo',1)`, ids[0], keeper); err != nil {
				t.Fatal(err)
			}
			if err = front.Close(); err != nil {
				t.Fatal(err)
			}
			image, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			backup := path + ".bak.2026-12-14T12-00-00-001Z"
			if err = os.WriteFile(backup, image, 0600); err != nil {
				t.Fatal(err)
			}
			if layout == "orphan" {
				live, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = live.Exec("PRAGMA foreign_keys=ON;DELETE FROM sessions WHERE id='A'"); err != nil {
					t.Fatal(err)
				}
				if err = live.Close(); err != nil {
					t.Fatal(err)
				}
				image, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				// Recreate the earlier recovery DDL on synthetic data only.
				older, err := sql.Open("sqlite", backup)
				if err != nil {
					t.Fatal(err)
				}
				defer older.Close()
				// ALTER otherwise tries to load the unavailable vec0 module.
				if _, err = older.Exec(`PRAGMA writable_schema=ON;
					ALTER TABLE orca_teams DROP COLUMN worker_permission_mode;
					ALTER TABLE schedules DROP COLUMN group_delivery;
					ALTER TABLE session_goals DROP COLUMN network_first_failed_at;
					ALTER TABLE session_goals DROP COLUMN network_online_attempts;
					ALTER TABLE sessions DROP COLUMN im_channel;
					ALTER TABLE sessions DROP COLUMN inbox_handled_at;
					PRAGMA writable_schema=OFF;`); err != nil {
					t.Fatal(err)
				}
				if err = older.Close(); err != nil {
					t.Fatal(err)
				}
			}
			backupBefore, err := os.ReadFile(backup)
			if err != nil {
				t.Fatal(err)
			}
			call := func(want string, args ...string) doc {
				t.Helper()
				cmd := exec.Command(cli, append(args, "--json")...)
				cmd.Dir = os.Getenv("RATEL_CHECKOUT")
				out, err := cmd.Output()
				var got doc
				if json.Unmarshal(out, &got) != nil || err != nil || got["goal_status"] != want || want == "complete" && got["goal_satisfied"] != true {
					t.Fatalf("%s: %v %s %v", args[1], err, got["goal_status"], got["blockers"])
				}
				return got
			}
			args := []string{"delete", "plan", "--client", "cindy", "--engine", "codex", "--cindy-root", profile, "--cindy-db", path, "--cindy-codex-home", root, "--codex-bin", bin, "--cindy-migration-backups", "--record-id", "A"}
			lost := filepath.Join(filepath.Dir(location), missing+".json")
			put(t, lost, doc{"threadId": missing, "path": filepath.Join(root, "sessions", "rollout-2026-12-10T00-00-00-"+missing+".jsonl"), "sqliteHome": root})
			stale := append(slices.Clone(args[:12]), "--cindy-orphans", "--record-id", missing)
			scan := call("complete", append([]string{"records"}, stale[2:]...)...)
			if rows := scan["records"].([]any); len(rows) != 1 || rows[0].(doc)["classification"] != "stale_index" {
				t.Fatal("missing negative proof")
			}
			indexPlan := call("ready", stale...)
			indexOp := str(indexPlan["operation_id"])
			call("ready", "operation", "status", "--operation-id", indexOp)
			call("complete", "delete", "apply", "--operation-id", indexOp, "--authorized-plan-sha256", str(indexPlan["plan_sha256"]), "--clients-closed")
			call("complete", "operation", "verify", "--operation-id", indexOp)
			if _, err := os.Stat(lost); !os.IsNotExist(err) {
				t.Fatal("stale location still present", err)
			}
			for p, want := range map[string][]byte{path: image, backup: backupBefore} {
				if b, err := os.ReadFile(p); err != nil || !bytes.Equal(want, b) {
					t.Fatal("stale cleanup changed database", err)
				}
			}
			if layout == "orphan" {
				args[len(args)-1] = "cindy:A"
				args = append(args, "--cindy-orphans")
			}
			for _, id := range ids {
				args = append(args, "--record-id", id)
			}
			plan := call("ready", args...)
			id := str(plan["operation_id"])
			call("ready", "operation", "status", "--operation-id", id)
			call("complete", "delete", "apply", "--operation-id", id, "--authorized-plan-sha256", str(plan["plan_sha256"]), "--clients-closed")
			call("complete", "operation", "verify", "--operation-id", id)
			if layout == "orphan" {
				if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, image) {
					t.Fatal("live image changed", err)
				}
			}
			if _, err := os.Stat(location); !os.IsNotExist(err) {
				t.Fatal("location not removed", err)
			}
			if !slices.Equal(preparedSnapshot(root).ids(), []string{keeper}) {
				t.Fatal("native scope changed")
			}
			if data, err := os.ReadFile(untouched); err != nil || sha(data) != original {
				t.Fatal("unrelated backup changed", err)
			}
			for _, p := range []string{path, backup} {
				d, err := sql.Open("sqlite", p)
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				var left string
				if err = d.QueryRow("SELECT group_concat(id) FROM sessions").Scan(&left); err != nil || left != "B" {
					t.Fatal("unexpected frontend survivors", left, err)
				}
			}
		})
	}
}
