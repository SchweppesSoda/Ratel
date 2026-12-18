package native

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

func qualifyFixture(t *testing.T, kind records.SourceKind, root string, allow bool) doc {
	t.Helper()
	got, err := qualifyDirectory(records.FrontendSource{Kind: kind, Path: root}, os.Getenv("USERPROFILE"), os.Getenv("APPDATA"), names)
	if allow != (err == nil) || allow && got["profile_v2"] == nil {
		t.Fatalf("unexpected admission %s, expected %v: %v", kind, allow, err)
	}
	return got
}

func TestHistoricalOwnersAndRepair(t *testing.T) {
	root, _, id := jointNativeSample(t)
	files := independentProfiles(t)
	dir := filepath.Dir(files[2])
	mixedCindy(t, dir, []string{id})
	data := filepath.Join(dir, "codex-home")
	location := filepath.Join(dir, "codex-accounts", sha([]byte("one")), "thread-index", "locations", id+".json")
	raw, err := os.ReadFile(location)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := hostfs.DecodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	loc := parsed.(doc)
	reject := func() { t.Helper(); qualifyFixture(t, records.Cindy, dir, false) }
	before := qualifyFixture(t, records.Cindy, dir, true)
	if err = os.Remove(location); err != nil {
		t.Fatal(err)
	}
	reject() // legacy lookup includes the native home
	put(t, location, doc{"broken": true})
	reject() // repair can search all sibling accounts
	loc["sqliteHome"] = root
	put(t, location, loc)
	reject()
	loc["sqliteHome"] = data
	path := str(loc["path"])
	loc["path"] = filepath.Join(root, "sessions", id+".jsonl")
	put(t, location, loc)
	reject()
	if err = os.WriteFile(location, raw, 0600); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(t.TempDir(), "rollout")
	if err = os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	reject()
	put(t, path, doc{"type": "session_meta", "payload": doc{"id": "mismatched"}})
	reject()
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(saved, path); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE sessions SET remote_host_id='remote'",
		"UPDATE sessions SET agent_device_id='other'",
		"UPDATE sessions SET active_turn_pid=1",
		"UPDATE sessions SET provider_id='not-the-indexed-home'",
		"UPDATE messages SET content='{}' WHERE role='agent_switch'",
		"UPDATE messages SET content=json_set(content,'$.fromSdkSessionId','30000000-1111-4444-8888-000000000001')",
	} {
		active := filepath.Join(dir, "cindy-one.db")
		generation, err := os.ReadFile(active)
		if err != nil {
			t.Fatal(err)
		}
		db := probeDB(t, active, q)
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		reject()
		if err = os.WriteFile(active, generation, 0600); err != nil {
			t.Fatal(err)
		}
	}
	after := qualifyFixture(t, records.Cindy, dir, true)
	if same(before, after) {
		t.Fatal("location replacement retained the old identity")
	}
	db := probeDB(t, filepath.Join(dir, "cindy-one.db.bak.3"), "UPDATE sessions SET agent_device_id='previous-device'")
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reject()
}

func TestIndependentServiceAndReplicaRisks(t *testing.T) {
	root, _, id := jointNativeSample(t)
	files := independentProfiles(t)
	mixedProfiles(t, files, []string{id})
	for _, s := range []struct {
		kind      records.SourceKind
		index     int
		additions []string
	}{
		{records.Paseo, 0, []string{"agents/restorable.json", "agent-requests/pending.json", "agent-timelines/pending.jsonl", "schedules/pending.json", "runtime/managed-processes/owner.json", "terminal-worker/owner.json", "projects/projects.json.tmp", "plugins", "paseo.db", "config.json.bak", "unknown"}},
		{records.T3, 1, []string{"userdata/statev2.sqlite-wal", "userdata/statev2.sqlite-shm", "userdata/statev2.sqlite-journal", "userdata/imports/incoming.json", "userdata/backups/statev2.sqlite", "runtime/owner", "workflows", "userdata/other"}},
		{records.PaseoBrowser, 3, []string{"IndexedDB/paseo_app_0.indexeddb.blob/part", "Session Storage/000004.log", "Local Storage/leveldb/000004.ldb", "Service Worker", "queue"}},
		{records.T3Browser, 4, []string{"IndexedDB/t3code_app_0.indexeddb.blob/part", "Session Storage/000004.log", "Local Storage/leveldb/000004.log", "Partitions", "outbox"}},
	} {
		dir := filepath.Dir(filepath.Dir(files[s.index]))
		proof := qualifyFixture(t, s.kind, dir, true)
		for _, name := range s.additions {
			path := filepath.Join(dir, name)
			_, e := os.Stat(filepath.Dir(path))
			put(t, path, doc{"resumeOnStartup": true, "nativeThreadId": id, "target": root})
			qualifyFixture(t, s.kind, dir, false)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if os.IsNotExist(e) {
				if err := os.Remove(filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !same(proof, qualifyFixture(t, s.kind, dir, true)) {
			t.Fatal("inspection modified independent data")
		}
		if s.index == 0 {
			config := filepath.Join(dir, "config.json")
			data, e := os.ReadFile(config)
			if e != nil {
				t.Fatal(e)
			}
			for _, unsafe := range []string{`{"version":1,"pluginsEnabled":true}`, `{"version":1,"pluginsEnabled":true,"pluginsEnabled":false}`, `{"version":1,"agents":{"resumeOnStartup":true}}`, `{"version":1,"plugins":{"local":{}}}`} {
				if err := os.WriteFile(config, []byte(unsafe), 0600); err != nil {
					t.Fatal(err)
				}
				qualifyFixture(t, s.kind, dir, false)
			}
			if err := os.WriteFile(config, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if s.index >= 3 {
			path := filepath.Join(dir, "Local Storage", "leveldb", "000003.log")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range [][]byte{nil, raw[:len(raw)-1], append(bytes.Clone(raw), raw...), bytes.Repeat([]byte{1}, len(raw))} {
				if err = os.WriteFile(path, bad, 0600); err != nil {
					t.Fatal(err)
				}
				qualifyFixture(t, s.kind, dir, false)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			quota := filepath.Join(dir, "WebStorage", "QuotaManager")
			original, e := os.ReadFile(quota)
			if e != nil {
				t.Fatal(e)
			}
			q := probeDB(t, quota, "UPDATE buckets SET storage_key='foreign'")
			if err = q.Close(); err != nil {
				t.Fatal(err)
			}
			qualifyFixture(t, s.kind, dir, false)
			if err = os.WriteFile(quota, original, 0600); err != nil {
				t.Fatal(err)
			}
			if !same(proof, qualifyFixture(t, s.kind, dir, true)) {
				t.Fatal("replica damaged")
			}
		}
	}
	// A native root below a cache must never disappear through an auxiliary role.
	t3 := filepath.Dir(filepath.Dir(files[1]))
	cache := filepath.Join(t3, "caches")
	hidden := filepath.Join(cache, "native")
	put(t, filepath.Join(hidden, "state_5.sqlite"), doc{"independent": false})
	if separateRoots(hidden, t3) || separateRoots(t3, hidden) || separateRoots(t3, strings.ToUpper(t3)) {
		t.Fatal("nested target or alias accepted")
	}
	if _, _, err := desktopProtection(nil, os.Getenv("USERPROFILE"), hidden, nil); err == nil {
		t.Fatal("cache hid a native store")
	}
	if _, _, err := desktopProtection(nil, os.Getenv("USERPROFILE"), root, nil); err != nil {
		t.Fatal("inert cache blocked", err)
	}
}

func TestPrivateWALMustCoverEntireFile(t *testing.T) {
	_, _, id := jointNativeSample(t)
	base := independentProfiles(t)
	dir := filepath.Dir(base[1])
	root := filepath.Dir(dir)
	target := oldProjectService(t, dir, id)
	src := filepath.Join(t.TempDir(), "statev2.sqlite")
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(src, b, 0600); err != nil {
		t.Fatal(err)
	}
	db := probeDB(t, src, "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; UPDATE orchestration_v2_projection_metadata SET updated_at='new generation'")
	copyFamily := func() {
		t.Helper()
		for _, suffix := range []string{"", "-wal", "-shm"} {
			b, e := os.ReadFile(src + suffix)
			if e != nil || len(b) == 0 {
				t.Fatal("missing WAL family", e)
			}
			if e = os.WriteFile(target+suffix, b, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	copyFamily()
	before, err := reviewedFiles([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	qualifyFixture(t, records.T3, root, true)
	after, err := reviewedFiles([]string{root})
	if err != nil || !same(before, after) {
		t.Fatal("checkpoint leaked to the source", err)
	}
	wal, err := os.ReadFile(target + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, wal[:len(wal)-1], append(bytes.Clone(wal), 0), append(bytes.Clone(wal), wal[32:]...)} {
		if err = os.WriteFile(target+"-wal", bad, 0600); err != nil {
			t.Fatal(err)
		}
		qualifyFixture(t, records.T3, root, false)
	}
	execProbeSQL(t, db, "UPDATE projection_projects SET scripts_json='[{}]'")
	copyFamily()
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	qualifyFixture(t, records.T3, root, false)
}

func TestIndependentOpaqueFileAliases(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	files := independentProfiles(t)
	mixedProfiles(t, files, []string{id})
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	plan, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(files[2])
	private := filepath.Join(dir, "codex-accounts", sha([]byte("one")), "thread-index", "locations", id+".json")
	if _, present := plan.proof.vacant[dir].(doc)["metadata_files"].(doc)[filepath.Join(dir, "codex-accounts", sha([]byte("one")), "previous", "auth.json")]; present {
		t.Fatal("unrelated credentials frozen")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err = os.Link(private, alias); err != nil {
		t.Fatal(err)
	}
	if plan.proof.validateSource(nil) == nil {
		t.Fatal("hardlink to independent state")
	}
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(private+":extra", []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if release, _, err := guardJointTransaction(plan.proof, nil); err == nil {
		release()
		t.Fatal("alternate stream admitted")
	}
}

func TestMixedApprovalIdentityAndWriters(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	files := independentProfiles(t)
	mixedProfiles(t, files, []string{id})
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	plan, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	z := plan.proof
	for dir, item := range z.vacant {
		entry := item.(doc)
		field := "profile_v2"
		if entry["consumer_v3"] != nil {
			field = "consumer_v3"
		}
		role := entry[field]
		delete(entry, field)
		if validDirectoryProof(dir, entry) {
			t.Fatal("new evidence reinterpreted as old approval")
		}
		entry[field] = "foreign"
		if validDirectoryProof(dir, entry) {
			t.Fatal("unknown proof role")
		}
		entry[field] = role
		meta := entry["metadata_files"].(doc)
		meta[exe] = doc{}
		if validDirectoryProof(dir, entry) {
			t.Fatal("arbitrary reader")
		}
		delete(meta, exe)
	}
	path := files[1]
	writer, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if release, _, err := guardJointTransaction(z, nil); err == nil {
		release()
		t.Fatal("concurrent writer")
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = z.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, filepath.Join(t.TempDir(), "old.log")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if z.validateSource(nil) == nil {
		t.Fatal("same bytes under a new identity")
	}
	if _, _, err := desktopProtection(nil, os.Getenv("USERPROFILE"), root, nil); err != nil {
		t.Fatal("fresh approval unavailable", err)
	}
}
