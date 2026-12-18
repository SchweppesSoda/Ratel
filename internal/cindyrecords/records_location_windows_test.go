package cindyrecords

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func indexedTestRollout(t *testing.T, home, id string) string {
	t.Helper()
	path := filepath.Join(home, "sessions", "rollout-2026-12-09T08-45-00-"+id+".jsonl")
	writeCindyTestJSON(t, path, doc{"type": "session_meta", "payload": doc{"id": id, "cwd": home, "source": "cli"}})
	db, err := sql.Open("sqlite", filepath.Join(home, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS threads(id TEXT PRIMARY KEY,rollout_path TEXT,source TEXT,archived INTEGER,cwd TEXT);
		CREATE TABLE IF NOT EXISTS thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT);
		INSERT INTO threads VALUES(?,?,?,0,?)`, id, path, "cli", home)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCindyInventoryOrderAndScope(t *testing.T) {
	o, path := cindyFixture(t)
	delete(o, "record_id")
	delete(o, "cindy_codex_home")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`ALTER TABLE sessions ADD remote_host_id TEXT;
		UPDATE sessions SET remote_host_id='test-host',agent_kind=CASE id WHEN 'A' THEN 'cc' ELSE 'codex' END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ns := namespace{db: path, root: filepath.Dir(path)}
	before, err := inspectInventoryDatabase(ns)
	if err != nil {
		t.Fatal(err)
	}
	o["engine"] = []string{"codex", "claude", "codex"}
	read := func() doc {
		m, code := Records(o)
		if code != 0 {
			t.Fatal(m.(doc)["blockers"])
		}
		return m.(doc)
	}
	r := read()
	targets, sessions := r["records"].([]doc), r["frontend_sessions"].([]doc)
	if !slices.Equal(r["engines"].([]string), []string{"codex", "claude"}) ||
		len(targets) != 2 || targets[0]["record_id"] != "B" || targets[1]["record_id"] != "A" ||
		len(sessions) != 2 || sessions[0]["platform_session_id"] != "A" || sessions[1]["platform_session_id"] != "B" ||
		len(r["unmapped_frontend_sessions"].([]doc)) != 2 || len(r["frontend_snapshots"].([]doc)) != 1 {
		t.Fatal("backend order, database order or unfiltered coverage changed")
	}
	o["thread_id"] = targets[0]["frontend_binding_keys"].([]string)
	want := binding{database: path, id: "B", engine: "codex", host: "ssh:test-host", foreign: threadB}
	if !slices.Equal(o["thread_id"], []string{want.bindingKey()}) {
		t.Fatal("selector diverged from the plan binding")
	}
	r = read()
	sessions = r["frontend_sessions"].([]doc)
	if len(sessions) != 1 || sessions[0]["platform_session_id"] != "B" || len(r["frontend_snapshots"].([]doc)) != 0 ||
		len(r["unmapped_frontend_sessions"].([]doc)) != 0 || !sameCindy(r["records"], targets[:1]) {
		t.Fatal("binding selector changed target evidence or disclosed unrelated sessions")
	}
	delete(o, "thread_id")
	delete(o, "engine")
	r = read()
	if !slices.Equal(r["engines"].([]string), []string{"claude", "codex", "pi", "antigravity"}) ||
		r["frontend_snapshots"].([]doc)[0]["fingerprint"] == nil {
		t.Fatal("automatic engine selection lost ordering or snapshot")
	}
	// An unselected local store still precludes a frontend-only claim.
	o["record_id"] = []string{"A"}
	if err := os.Mkdir(filepath.Join(filepath.Dir(path), "codex-home"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, code := Records(o); code == 0 {
		t.Fatal("filtered inventory ignored a native store")
	}
	if after, err := inspectInventoryDatabase(ns); err != nil || before != after {
		t.Fatal("inventory changed its source database")
	}
	old := path + ".old"
	if err := os.Rename(path, old); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if replaced, err := inspectInventoryDatabase(ns); err != nil || replaced.db != before.db || replaced.identity == before.identity {
		t.Fatal("same-content database replacement was not distinguished")
	}
}

func BenchmarkCindySelectedInventory(b *testing.B) {
	root := b.TempDir()
	path := filepath.Join(root, "cindy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,sdk_session_id TEXT,status TEXT,agent_kind TEXT,remote_host_id TEXT);
		WITH RECURSIVE ids(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ids WHERE i<256)
		INSERT INTO sessions SELECT printf('ref-%03d',i),printf('external-%03d',i),'active','codex','test-host' FROM ids`); err != nil {
		b.Fatal(err)
	}
	if err = db.Close(); err != nil {
		b.Fatal(err)
	}
	o := options{"cindy_root": {root}, "cindy_db": {path}, "engine": {"codex"}}
	for i := 1; i <= 12; i++ {
		o["record_id"] = append(o["record_id"], fmt.Sprintf("ref-%03d", i))
	}
	b.ReportAllocs()
	for b.Loop() {
		m, exit := Records(o)
		if exit != 0 || m.(doc)["count"] != 12 || len(m.(doc)["frontend_snapshots"].([]doc)) != 0 {
			b.Fatal("unexpected scope", m.(doc)["blockers"])
		}
	}
}

func TestCindySessionHomeRequiresLocalCodexEvidence(t *testing.T) {
	home := t.TempDir()
	bound := doc{"historical_account_home": home}
	for _, tc := range []struct {
		engine, host, selected string
		proof                  doc
		publish, mapped        bool
	}{
		{"codex", "local", "codex", bound, true, true},
		{"codex", "local", "codex", nil, false, false},
		{"codex", "local", "codex", doc{"blocker_code": "cindy_native_record_unverified"}, false, true},
		{"codex", "ssh:example", "codex", bound, false, false},
		{"claude", "local", "claude", bound, false, true},
		{"pi", "local", "codex", bound, false, false},
		{"codex", "local", "claude", bound, false, false},
	} {
		b := binding{id: "A", host: tc.host, engine: tc.engine, home: home, handle: threadA}
		session := b.session(inventoryDatabase{})
		if _, ok := session["codex_home"]; ok {
			t.Fatal("frontend reference alone claimed a native home")
		}
		annotateCindySession(session, tc.selected, home, map[string]doc{threadA: tc.proof})
		path, ok := session["codex_home"]
		_, mapped := cindyObj(session["details"])["native_mapping"]
		if ok != tc.publish || ok && path != home || mapped != tc.mapped {
			t.Fatalf("%s/%s selected %s: published=%t mapped=%t", tc.engine, tc.host, tc.selected, ok, mapped)
		}
	}
}

func TestCindyRecordsHistoricalLocation(t *testing.T) {
	o, n, registry := ownerTestStore(t)
	o["record_id"] = []string{"A"}
	owner := cindyOwnerDigest(n)
	account := "cindy-" + owner[:12] + "-" + threadB
	other := filepath.Join(filepath.Dir(n.root), "other-account")
	here := indexedTestRollout(t, n.home, threadA)
	there := indexedTestRollout(t, other, threadA)
	scope := filepath.Join(n.root, "codex-accounts", owner, "thread-index", "locations", threadA+".json")
	validRegistry := func(home string) doc {
		return doc{"bindings": doc{"openai:native:" + threadA: doc{"providerId": "openai", "accountId": account}},
			"pools": doc{"openai": doc{"accounts": []doc{{"id": account, "linkedLogin": doc{"identity": "example", "directory": home, "accountKey": strings.Repeat("c", 64)}}}}}}
	}
	for _, test := range []struct {
		name, selectedHome, boundHome string
		location                      doc
		code                          string
	}{
		{"qualified", n.home, n.home, doc{"threadId": threadA, "path": here, "sqliteHome": n.home}, ""},
		{"same-id-other-account", other, n.home, doc{"threadId": threadA, "path": there}, "cindy_joint_historical_account_mismatch"},
		{"split-sqlite", n.home, n.home, doc{"threadId": threadA, "path": here, "sqliteHome": other}, "cindy_thread_location_outside_selected_store"},
		{"foreign-rollout", n.home, n.home, doc{"threadId": threadA, "path": there}, "cindy_thread_location_outside_selected_store"},
		{"wrong-native-file", n.home, n.home, doc{"threadId": threadA, "path": filepath.Join(n.home, "sessions", "another.jsonl")}, "cindy_thread_location_rollout_mismatch"},
		{"invalid-index", n.home, n.home, doc{"threadId": threadB, "path": here}, "cindy_thread_location_unqualified"},
		{"missing-native", filepath.Join(other, "missing"), filepath.Join(other, "missing"), nil, "cindy_native_store_missing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			o["cindy_codex_home"] = []string{test.selectedHome}
			writeCindyTestJSON(t, registry, validRegistry(test.boundHome))
			if test.location != nil {
				writeCindyTestJSON(t, scope, test.location)
			} else if err := os.Remove(scope); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			v, exit := Records(o)
			m := v.(doc)
			targets, _ := m["targets"].([]doc)
			if exit != 0 || len(targets) != 1 {
				t.Fatalf("missing frontend: %v", m["blockers"])
			}
			row := targets[0]
			unmapped := m["unmapped_frontend_sessions"].([]doc)
			meta := cindyObj(row["record_metadata"])
			if meta["historical_account_home"] != test.boundHome {
				t.Fatal(meta)
			}
			if test.code == "" {
				if m["frontend_sessions"].([]doc)[0]["codex_home"] != n.home || len(m["frontend_snapshots"].([]doc)) != 0 {
					t.Fatal("verified local home or selection scope lost")
				}
				if row["record_key"] == nil || len(unmapped) != 0 || row["classification"] != "healthy" {
					t.Fatal(row)
				}
			} else if len(unmapped) != 1 || unmapped[0]["platform_session_id"] != "A" || meta["blocker_code"] != test.code || row["classification"] != "unverified" || row["record_key"] != nil {
				t.Fatalf("unverified evidence: %v %v %v", row["classification"], row["blocker_codes"], len(unmapped))
			}
		})
	}
	t.Run("index-alone-is-not-ownership", func(t *testing.T) {
		writeCindyTestJSON(t, registry, doc{"pools": doc{}, "bindings": doc{}})
		writeCindyTestJSON(t, scope, doc{"threadId": threadA, "path": here})
		o["cindy_codex_home"] = []string{n.home}
		v, exit := Records(o)
		m := v.(doc)
		if exit != 0 || len(m["unmapped_frontend_sessions"].([]doc)) != 1 {
			t.Fatal(m["blockers"])
		}
		session := m["unmapped_frontend_sessions"].([]doc)[0]
		evidence := cindyObj(cindyObj(session["details"])["native_mapping"])
		if session["codex_home"] != nil || evidence["historical_account_home"] != nil || evidence["blocker_code"] != "cindy_joint_historical_account_mismatch" || evidence["thread_location"] == nil {
			t.Fatal(evidence)
		}
	})
	t.Run("unscoped-mixed-evidence", func(t *testing.T) {
		delete(o, "record_id")
		t.Cleanup(func() { o["record_id"] = []string{"A"} })
		o["cindy_codex_home"] = []string{n.home}
		writeCindyTestJSON(t, registry, validRegistry(n.home))
		writeCindyTestJSON(t, scope, doc{"threadId": threadA, "path": here})
		v, exit := Records(o)
		m := v.(doc)
		if exit != 0 || len(m["targets"].([]doc)) != 2 || len(m["unmapped_frontend_sessions"].([]doc)) != 1 {
			t.Fatal(m["blockers"])
		}
		left := m["unmapped_frontend_sessions"].([]doc)[0]
		if left["platform_session_id"] != "B" || left["codex_home"] != nil {
			t.Fatal(left)
		}
		for _, row := range m["frontend_snapshots"].([]doc)[0]["records"].([]doc) {
			if row["platform_session_id"] == "B" && row["codex_home"] != nil {
				t.Fatal("unconfirmed snapshot home")
			}
			if row["platform_session_id"] == "A" && row["codex_home"] != n.home {
				t.Fatal("confirmed snapshot home missing")
			}
		}
	})
	t.Run("replacement-between-location-reads", func(t *testing.T) {
		writeCindyTestJSON(t, registry, validRegistry(n.home))
		index := doc{"threadId": threadA, "path": here}
		writeCindyTestJSON(t, scope, index)
		reads := 0
		probe := func(r cindyLocationReader, store namespace, id string) (doc, error) {
			loc, err := r.read(store, id)
			reads++
			if reads == 1 {
				if err := os.Rename(scope, scope+".previous"); err != nil {
					t.Fatal(err)
				}
				writeCindyTestJSON(t, scope, index)
			}
			return loc, err
		}
		_, proofs := explicitCindyMappings(o, n, []binding{{host: "local", handle: threadA}}, probe)
		if reads != 2 || proofs[threadA]["blocker_code"] != "cindy_thread_location_changed" {
			t.Fatal(reads, proofs)
		}
	})
	t.Run("invalid-account-registry-preserves-frontend", func(t *testing.T) {
		writeCindyTestJSON(t, registry, []string{"invalid"})
		v, exit := Records(o)
		m := v.(doc)
		if exit != 0 || len(m["unmapped_frontend_sessions"].([]doc)) != 1 {
			t.Fatal(m["blockers"])
		}
		tg := m["targets"].([]doc)[0]
		if cindyObj(tg["record_metadata"])["blocker_code"] != "cindy_joint_account_registry_unqualified" || tg["record_key"] != nil {
			t.Fatal(tg)
		}
	})
	t.Run("remote-does-not-consume-local-index-or-registry", func(t *testing.T) {
		db, err := sql.Open("sqlite", n.db)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("ALTER TABLE sessions ADD COLUMN agent_device_id TEXT; UPDATE sessions SET agent_device_id='test-device' WHERE id='A'"); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		writeCindyTestJSON(t, scope, doc{"threadId": "invalid"})
		writeCindyTestJSON(t, registry, []string{"unreadable-registry"})
		o["cindy_codex_home"] = []string{n.home}
		v, exit := Records(o)
		m := v.(doc)
		rows, _ := m["targets"].([]doc)
		if exit != 0 || len(rows) != 1 {
			t.Fatal(m["blockers"])
		}
		row := rows[0]
		meta := cindyObj(row["record_metadata"])
		if meta["execution_host"] != "device:test-device" || meta["thread_location"] != nil || row["record_key"] != nil || len(m["unmapped_frontend_sessions"].([]doc)) != 1 {
			t.Fatal(row)
		}
	})
}
