package native

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func mixedProfiles(t *testing.T, files, ids []string) {
	t.Helper()
	mixedPaseoT3(t, files, ids)
	mixedCindy(t, filepath.Dir(files[2]), ids)
}

func mixedPaseoT3(t *testing.T, files, ids []string) {
	t.Helper()
	dir := filepath.Dir(workspaceIdentity(t, files[0]))
	const stamp = "2026-11-26T00:00:00.000Z"
	put(t, filepath.Join(dir, "projects", "projects.json"), []doc{{"projectId": "project", "rootPath": dir, "kind": "non_git", "displayName": ids[0], "createdAt": stamp, "updatedAt": stamp, "archivedAt": nil}})
	put(t, filepath.Join(dir, "projects", "workspaces.json"), []doc{{"workspaceId": "desk", "projectId": "project", "cwd": dir, "kind": "directory", "displayName": "fixture", "createdAt": stamp, "updatedAt": stamp, "archivedAt": nil}})
	put(t, filepath.Join(dir, "config.json"), doc{"version": 1, "pluginsEnabled": false})
	put(t, filepath.Join(dir, "daemon.log"), doc{"display": ids[0]})
	if err := os.MkdirAll(filepath.Join(dir, "runtime", "managed-processes"), 0700); err != nil {
		t.Fatal(err)
	}
	oldProjectService(t, filepath.Dir(files[1]), ids[0])
	for i, file := range files[3:5] {
		session := filepath.Dir(file)
		reopenedStorage(t, session)
		browserReplica(t, filepath.Dir(session), ids[0], i == 1)
	}
}

func oldProjectService(t *testing.T, dir, title string) string {
	t.Helper()
	path := projectHistory(t, dir, title)
	db := probeDB(t, path, "")
	rows, err := db.Query("SELECT name,sql FROM sqlite_schema WHERE type='trigger' AND sql LIKE '%json_valid%'")
	if err != nil {
		t.Fatal(err)
	}
	triggers := map[string]string{}
	for rows.Next() {
		var name, q string
		if err := rows.Scan(&name, &q); err != nil {
			t.Fatal(err)
		}
		lines := slices.DeleteFunc(strings.Split(q, "\n"), func(s string) bool { return strings.Contains(s, "json_valid") })
		triggers[name] = strings.Join(lines, "\n")
	}
	if rows.Err() != nil || len(triggers) != 2 {
		t.Fatal("unexpected trigger history", len(triggers), rows.Err())
	}
	for name, q := range triggers {
		execProbeSQL(t, db, "DROP TRIGGER "+name+";"+q)
	}
	execProbeSQL(t, db, "DELETE FROM effect_sql_migrations WHERE migration_id=120")
	execProbeSQL(t, db, "INSERT INTO orchestration_v2_projection_metadata VALUES('base',1,0,'2026-11-26')")
	execProbeSQL(t, db, "INSERT INTO auth_sessions(session_id,subject,scopes,method,issued_at,expires_at) VALUES('fixture','synthetic','[]','test','2026-11-26','2026-12-01')")
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(filepath.Dir(dir), "usage-host-id"), "fixture")
	put(t, filepath.Join(dir, "connection-catalog.json"), doc{"private": "opaque"})
	for _, d := range []string{"caches", "runtime", "tools", "bin", "userdata/themes", "userdata/logs"} {
		if err = os.MkdirAll(filepath.Join(filepath.Dir(dir), d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func mixedCindy(t *testing.T, dir string, ids []string) {
	t.Helper()
	home := filepath.Join(dir, "codex-home")
	locations := filepath.Join(dir, "codex-accounts", sha([]byte("one")), "thread-index", "locations")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	const schema = "CREATE TABLE threads(id TEXT PRIMARY KEY,rollout_path TEXT);CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)"
	db := probeDB(t, filepath.Join(home, "state_5.sqlite"), schema)
	previous := filepath.Join(dir, "codex-accounts", sha([]byte("one")), "previous")
	put(t, filepath.Join(previous, "auth.json"), doc{"synthetic": true})
	old := probeDB(t, filepath.Join(previous, "state_5.sqlite"), schema)
	var keys []string
	for i := range 184 {
		id := fmt.Sprintf("a0000000-1111-4444-8888-%012d", i+1)
		if i < len(ids) {
			id = ids[i]
		}
		keys = append(keys, id)
		target, store := home, db
		if i == 7 {
			target, store = previous, old
		}
		path := filepath.Join(target, "sessions", "rollout-2026-12-11T00-00-00-"+id+".jsonl")
		if i < 167 {
			put(t, path, doc{"type": "session_meta", "payload": doc{"id": id, "cwd": home, "source": "cli"}})
			execProbeSQL(t, store, "INSERT INTO threads VALUES(?,?)", id, path)
			if i > 0 && i <= 51 && i != 7 {
				execProbeSQL(t, db, "INSERT INTO thread_spawn_edges VALUES(?,?)", keys[0], id)
			}
		}
		if i < 8 || i >= 167 {
			put(t, filepath.Join(locations, id+".json"), doc{"threadId": id, "path": path, "sqliteHome": target})
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	for i, path := range projectCatalogs(t, dir, ids[0]) {
		db := probeDB(t, path, "")
		for j := range []int{7, 4, 4, 4}[i] {
			execProbeSQL(t, db, "INSERT INTO sessions(id,sdk_session_id,agent_kind,working_dir,created_at,updated_at) VALUES(?,?,'codex',?,1,2)", fmt.Sprintf("row-%d", j), keys[(i*2+j)%8], dir)
		}
		execProbeSQL(t, db, "UPDATE sessions SET provider_id='previous' WHERE sdk_session_id=?", keys[7])
		if i == 0 {
			execProbeSQL(t, db, "INSERT INTO messages(id,client_id,session_id,role,content,created_at) VALUES('handoff','client','row-0','agent_switch',?,1)", canonical(doc{"fromAgentKind": "codex", "fromSdkSessionId": keys[7]}))
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// One checksummed LevelDB generation. Values are Blink-framed V8 strings
// containing only synthetic workspace, display and authentication fixtures.
func browserReplica(t *testing.T, root, id string, t3 bool) {
	t.Helper()
	origin := "paseo_app_0"
	if t3 {
		origin = "t3code_app_0"
		if err := os.WriteFile(filepath.Join(root, "v1-local-storage-imported"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	web := filepath.Join(root, "WebStorage")
	if err := os.MkdirAll(web, 0700); err != nil {
		t.Fatal(err)
	}
	db := probeDB(t, filepath.Join(web, "QuotaManager"), "CREATE TABLE buckets(id INTEGER PRIMARY KEY,storage_key TEXT,name TEXT)")
	execProbeSQL(t, db, "INSERT INTO buckets VALUES(1,?,'_default')", strings.SplitN(origin, "_", 2)[0]+"://app/")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "Preferences"), doc{"zoom": 1})
	utf := func(s string) []byte {
		data := []byte{byte(len(s))}
		for _, b := range []byte(s) {
			data = append(data, 0, b)
		}
		return data
	}
	frame := func(s string) []byte {
		b := append([]byte{1, 255, 21, 254}, make([]byte, 12)...)
		return append(append(b, 255, 16, 34, byte(len(s))), s...)
	}
	record := func(b []byte) []byte {
		wire := append(make([]byte, 7), b...)
		wire[6] = 1
		binary.LittleEndian.PutUint32(wire, bits.RotateLeft32(crc32.Checksum(wire[6:], crc32.MakeTable(crc32.Castagnoli)), 17)+0xa282ead8)
		binary.LittleEndian.PutUint16(wire[4:], uint16(len(b)))
		return wire
	}
	for _, indexed := range []bool{true, false} {
		batch := make([]byte, 12)
		batch[0] = 1
		putRow := func(key, val []byte) {
			batch[8]++
			for i, x := range [][]byte{key, val} {
				if i == 0 {
					batch = append(batch, 1)
				}
				batch = append(binary.AppendUvarint(batch, uint64(len(x))), x...)
			}
		}
		dir := filepath.Join(root, "Local Storage", "leveldb")
		cmp := "leveldb.BytewiseComparator"
		if indexed {
			dir = filepath.Join(root, "IndexedDB", origin+".indexeddb.leveldb")
			cmp = "idb_cmp1"
			meta := func(n byte, name string, version byte, areas ...string) {
				putRow(append(append([]byte{0, 0, 0, 0, 201}, utf(origin+"@1")...), utf(name)...), []byte{n})
				putRow([]byte{0, n, 0, 0, 4}, []byte{version})
				for i, a := range areas {
					putRow([]byte{0, n, 0, 0, 50, byte(i + 1), 0}, utf(a)[1:])
				}
			}
			if t3 {
				meta(1, "t3code:connection-runtime", 5, "thread", "catalog")
				meta(2, "t3code:cloud-auth", 1, "keys")
				putRow(append([]byte{0, 1, 1, 1, 1}, utf(id)...), frame(canonical(doc{"threadId": id})))
				putRow(append([]byte{0, 1, 2, 1, 1}, utf("doc")...), frame("opaque"))
				putRow(append([]byte{0, 2, 1, 1, 1}, utf("relay-dpop-proof-key")...), []byte{1, 255, 21, 254, 0})
			} else {
				meta(1, "paseo-replica-row-store", 1, "rows")
				for _, kind := range []string{"checkpoint", "project", "workspace"} {
					key := []byte{0, 1, 1, 1, 4, 3}
					for _, k := range []string{"server", kind, "main"} {
						key = append(append(key, 1), utf(k)...)
					}
					putRow(key, frame(canonical(doc{"displayName": id})))
				}
			}
		} else {
			putRow([]byte("VERSION"), []byte("1"))
			putRow([]byte("_"+strings.Split(origin, "_")[0]+"://app\x00\x01layout"), []byte("\x01"+id))
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		manifest := append(record(append([]byte{1, byte(len(cmp))}, cmp...)), record([]byte{2, 3, 9, 0, 3, 4, 4, 0})...)
		for name, data := range map[string][]byte{"CURRENT": []byte("MANIFEST-000002\n"), "MANIFEST-000002": manifest, "LOCK": nil, "000003.log": record(batch)} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestMixedProfileColdApproval(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	files := independentProfiles(t)
	mixedProfiles(t, files, []string{id})
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	z, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hostfs.DecodeJSON([]byte(canonical(z.proof.wire())))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := frozenProof(raw.(doc))
	if err != nil || len(proof.vacant) != 5 {
		t.Fatal("cold approval", err)
	}
	proof.frontend = front
	release, _, err := guardJointTransaction(&proof, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := proof.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{files[1] + "-wal", filepath.Join(filepath.Dir(files[2]), "codex-accounts", sha([]byte("one")), "thread-index", "locations", id+".json"), filepath.Join(filepath.Dir(filepath.Dir(files[0])), "runtime", "managed-processes", "pending")} {
		if os.WriteFile(path, []byte("competing writer"), 0600) == nil {
			t.Fatal("lease missed", path)
		}
	}
}

func TestMixedReplicaReadback(t *testing.T) {
	node := os.Getenv("LARJ_NODE")
	if node == "" {
		t.Skip("optional private reader unavailable")
	}
	for _, t3 := range []bool{false, true} {
		root := t.TempDir()
		id := "00000000-1111-4444-8888-000000000001"
		browserReplica(t, root, id, t3)
		reader, err := chromium.OpenReferences(chromium.Endpoints{Node: node, Temporary: t.TempDir()}, root, []string{id})
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		matches, err := filepath.Glob(filepath.Join(root, "IndexedDB", "*.leveldb"))
		if err != nil || len(matches) != 1 {
			t.Fatal("replica", err)
		}
		ev, err := reader.IndexedDB(matches[0])
		if err != nil || ev.Records != 3 || t3 && (ev.Counts["connection_catalog"] != 1 || ev.Counts["connection_runtime"] != 2 || ev.Projected != 1) || !t3 && ev.Counts["replica_v1_workspace"] != 1 {
			t.Fatal(ev, err)
		}
		if _, err := reader.WebStorage(filepath.Join(root, "Local Storage", "leveldb"), false); err != nil {
			t.Fatal(err)
		}
	}
}
