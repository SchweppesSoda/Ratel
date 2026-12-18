package native

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func workspaceReceipt(t *testing.T, dir, key string) (string, string, doc) {
	t.Helper()
	id := "workspace-" + key
	name := hash([]string{"workspace", key})
	path := filepath.Join(dir, name+".json")
	reply := doc{"fingerprint": sha([]byte(key)), "inFlight": nil, "snapshot": doc{
		"kind": "workspace", "phase": "completed", "revision": 2, "idempotencyKey": key, "workspaceId": id, "agentId": nil, "error": nil,
		"workspace": doc{"id": id, "projectId": "fixture", "projectDisplayName": "demo", "projectRootPath": filepath.Dir(dir),
			"projectKind": "directory", "workspaceKind": "directory", "name": "demo", "status": "done", "activityAt": nil, "scripts": []any{}},
	}}
	put(t, path, reply)
	claim := filepath.Join(dir, hash([]string{"workspace", id})+".claim")
	if err := os.WriteFile(claim, []byte(name), 0600); err != nil {
		t.Fatal(err)
	}
	return path, claim, reply
}

func TestWorkspaceReceiptsWithoutAgent(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	home := os.Getenv("USERPROFILE")
	dir := filepath.Join(home, ".paseo", "creations")
	for _, key := range []string{"first", "second"} {
		workspaceReceipt(t, dir, key)
	}
	path, claim, entry := workspaceReceipt(t, dir, "third")
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	o := options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}
	p, err := approveBoundManual(preparedSnapshot(root), o, front)
	if err != nil {
		t.Fatal(err)
	}
	z := p.proof
	raw, err := hostfs.DecodeJSON([]byte(canonical(z.wire())))
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := frozenProof(raw.(doc))
	if err != nil {
		t.Fatal(err)
	}
	reloaded.frontend = front
	z = &reloaded
	frozen := z.vacant[filepath.Dir(dir)].(doc)
	frozen["layout_v1"] = "unverified"
	if _, err := frozenProof(raw.(doc)); err == nil {
		t.Fatal("unknown layout admitted")
	}
	frozen["layout_v1"] = workspaceReceipts
	files := frozen["metadata_files"].(doc)
	files[exe] = files[claim]
	if _, err := frozenProof(raw.(doc)); err == nil {
		t.Fatal("out of scope reader admitted")
	}
	delete(files, exe)
	for _, versioned := range []bool{true, false} {
		if !versioned {
			delete(frozen, "layout_v1")
			frozen["metadata_files"] = doc{}
		}
		// A file in the right directory is still outside the approved role.
		extra := filepath.Join(dir, "recovery.json")
		current := frozen["metadata_files"].(doc)
		current[extra] = files[claim]
		if versioned {
			delete(files, claim)
		}
		if _, err := frozenProof(raw.(doc)); err == nil {
			t.Fatal("foreign file admitted for lease")
		}
		if versioned {
			files[claim] = files[extra]
			delete(files, extra)
		}
		frozen["metadata_files"] = files
	}
	frozen["layout_v1"] = workspaceReceipts
	release, _, err := guardJointTransaction(z, nil)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer release()
		for _, file := range []string{path, claim, filepath.Join(dir, "extra"), filepath.Join(filepath.Dir(dir), "paseo.db")} {
			if os.WriteFile(file, []byte("conflict"), 0600) == nil {
				t.Fatal("write admitted", file)
			}
		}
		if err := z.validateSource(nil); err != nil {
			t.Fatal(err)
		}
	}()
	snapshot := entry["snapshot"].(doc)
	workspace := snapshot["workspace"].(doc)
	reject := func() {
		t.Helper()
		if _, _, e := desktopProtection(nil, home, os.Getenv("CODEX_HOME"), nil); e == nil {
			t.Fatal("unsafe creation admitted")
		}
	}
	for _, tc := range []struct {
		object doc
		key    string
		value  any
	}{
		{entry, "inFlight", "agent"}, {entry, "fingerprint", "broken"}, {snapshot, "phase", "accepted"}, {snapshot, "agentId", "agent"}, {snapshot, "agent", doc{"id": "agent", "persistence": doc{"sessionId": id}}},
		{snapshot, "outcomeUnknown", true}, {snapshot, "idempotencyKey", "another"}, {workspace, "id", "another"}, {workspace, "scripts", []any{"opaque"}}, {workspace, "restore", doc{"threadId": id}},
	} {
		old, present := tc.object[tc.key]
		tc.object[tc.key] = tc.value
		put(t, path, entry)
		reject()
		if present {
			tc.object[tc.key] = old
		} else {
			delete(tc.object, tc.key)
		}
	}
	put(t, path, entry)
	if err := z.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	workspace["name"] = "different"
	put(t, path, entry)
	if z.validateSource(nil) == nil {
		t.Fatal("unbound display metadata")
	}
	if err := os.WriteFile(claim, []byte(sha(nil)), 0600); err != nil {
		t.Fatal(err)
	}
	reject()
}

// LevelDB snapshot record, initial log-number edit and first sequence.
// The optional independent Chromium reader must also recover just one key.
func seedSessionMetadata(t *testing.T, profile string) string {
	t.Helper()
	dir := filepath.Join(profile, "Session Storage")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, encoded := range map[string]string{"CURRENT": "4d414e49464553542d3030303030320a", "MANIFEST-000002": "56f9b8f81c0001011a6c6576656c64622e4279746577697365436f6d70617261746f72a49c8bbe0800010203090003040400", "000003.log": "f9be6a2b170001010000000000000001000000010776657273696f6e0131", "LOCK": ""} {
		b, err := hex.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSessionMetadataScope(t *testing.T) {
	root, _, id := jointNativeSample(t)
	home := os.Getenv("USERPROFILE")
	dir := seedSessionMetadata(t, filepath.Join(os.Getenv("APPDATA"), "Paseo"))
	if node := os.Getenv("LARJ_NODE"); node != "" {
		reader, err := chromium.OpenReferences(chromium.Endpoints{Node: node, Temporary: t.TempDir()}, dir, []string{id})
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		r, err := reader.WebStorage(dir, true)
		if err != nil || r.Counts["entries"] != 1 || r.Counts["metadata"] != 1 || r.Counts["unresolved"] != 0 {
			t.Fatal(r, err)
		}
	}
	if _, _, e := desktopProtection(nil, home, os.Getenv("CODEX_HOME"), nil); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"CURRENT", "MANIFEST-000002", "000003.log", "LOCK", "000004.ldb", "LOG"} {
		path := filepath.Join(dir, name)
		original, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if e := os.WriteFile(path, append(original, 1), 0600); e != nil {
			t.Fatal(e)
		}
		report := inspectProtection(nil, []doc{{"native_thread_id": id}}, root)
		if report["status"] != "blocked" || report["authorizes_delete"] != false {
			t.Fatal(name, report)
		}
		if err == nil {
			err = os.WriteFile(path, original, 0600)
		} else {
			err = os.Remove(path)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(dir, "CURRENT")); err != nil {
		t.Fatal(err)
	}
	if _, _, e := desktopProtection(nil, home, os.Getenv("CODEX_HOME"), nil); e == nil {
		t.Fatal("unselected manifest admitted")
	}
}

func TestT3InertJournalBoundToOwner(t *testing.T) {
	dir := t.TempDir()
	owner := filepath.Join(dir, "server-owner.sqlite")
	if err := os.WriteFile(owner, nil, 0600); err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 512)
	raw[12], raw[22], raw[26] = 9, 2, 16
	for _, padding := range []byte{0, 1} {
		raw[511] = padding
		if err := os.WriteFile(owner+"-journal", raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := idleOwner(dir); (err == nil) != (padding == 0) {
			t.Fatalf("unexpected owner qualification with padding %d: %v", padding, err)
		}
	}
}

func TestEverySiblingNamespaceMustQualify(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	independentProfiles(t)
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	plan, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hostfs.DecodeJSON([]byte(canonical(plan.proof.wire())))
	if err != nil {
		t.Fatal(err)
	}
	view := raw.(doc)
	const field = "guarded_frontend_directories"
	profile := filepath.Dir(independentEmptyStores()[0])
	entry := view[field].(doc)[profile].(doc)
	role := entry["siblings_v1"]
	reject := func() {
		t.Helper()
		if _, err := frozenProof(view); err == nil {
			t.Fatal("inconsistent sibling evidence admitted")
		}
	}
	delete(entry, "siblings_v1")
	reject()
	entry["siblings_v1"] = "cindy"
	reject()
	entry["siblings_v1"] = role
	dirs := entry["approved_directory_metadata"].([]any)
	saved := dirs[3]
	dirs[3] = dirs[2]
	reject()
	dirs[3] = doc{"path": t.TempDir()}
	reject()
	dirs[3] = saved
	if _, err := frozenProof(view); err != nil {
		t.Fatal(err)
	}
	for _, dir := range independentEmptyStores() {
		path := filepath.Join(dir, "restore.json")
		put(t, path, doc{"threadId": id})
		if plan.proof.validateSource(nil) == nil {
			t.Fatal("new recovery data admitted", dir)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := plan.proof.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	dir := independentEmptyStores()[0]
	if err := os.Rename(dir, filepath.Join(t.TempDir(), "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if plan.proof.validateSource(nil) == nil {
		t.Fatal("replaced empty sibling admitted")
	}
}

func TestSingletonProtectsPhysicalEdgesBetweenKeepers(t *testing.T) {
	root, exe, selected := jointNativeSample(t)
	db := probeDB(t, filepath.Join(root, "state_5.sqlite"), "ALTER TABLE thread_spawn_edges ADD COLUMN status TEXT")
	for _, id := range []string{desktopA, otherThread} {
		file := filepath.Join(root, "sessions", id+".jsonl")
		put(t, file, doc{"type": "session_meta", "payload": doc{"id": id, "cwd": root, "source": "cli"}})
		execProbeSQL(t, db, "INSERT INTO threads VALUES(?,?,?,0,?)", id, file, "cli", root)
	}
	execProbeSQL(t, db, "INSERT INTO thread_spawn_edges VALUES(?,?,'open')", desktopA, otherThread)
	path := filepath.Join(t.TempDir(), "plan.json")
	o := options{"delete_action": {"plan"}, "client": {"native"}, "record_id": {selected}, "codex_home": {root}, "codex_bin": {exe}, "out": {path}}
	r, code, ok := Operation([]string{"delete"}, o)
	if !ok || code != 0 {
		t.Fatal("cannot approve unrelated singleton", code, r)
	}
	status := func(ready bool) {
		t.Helper()
		v, rc, handled := Operation([]string{"operation", "status"}, options{"operation_id": {str(r.(doc)["operation_id"])}, "plan": {path}})
		if !handled || (rc == 0) != ready || (v.(doc)["goal_status"] == "ready") != ready || v.(doc)["modified"] != false || v.(doc)["mutation_started"] != false {
			t.Fatal("unselected physical edge status was not bound", rc, v.(doc)["goal_status"])
		}
	}
	status(true)
	execProbeSQL(t, db, "UPDATE thread_spawn_edges SET status='completed'")
	status(false)
	frozen, err := legacy.ReadPlan(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := parentOf(frozen)
	if err != nil {
		t.Fatal(err)
	}
	// Model the provider removing only the approved record. A successful
	// response cannot certify the modified relationship between survivors.
	execProbeSQL(t, db, "DELETE FROM threads WHERE id=?", selected)
	if err := os.Remove(filepath.Join(root, "sessions", selected+".jsonl")); err != nil {
		t.Fatal(err)
	}
	verify := func(complete bool) {
		t.Helper()
		result, e := n.proof.verifyEnd(true, str(n.scope["keeper_digest"]))
		if (e == nil) != complete || (result.Goal == "complete") != complete || !result.Modified {
			t.Fatal("unexpected keeper verification", result, e)
		}
	}
	verify(false)
	execProbeSQL(t, db, "UPDATE thread_spawn_edges SET status='open'")
	verify(true)
}

func TestIndependentPlanLosesReadiness(t *testing.T) {
	for _, drift := range []string{"desktop", "native", "title", "replacement", "sidecar", "alias", "directory", "backup", "restore", "browser", "shared-home"} {
		t.Run(drift, func(t *testing.T) {
			root, exe, id := jointNativeSample(t)
			files := independentProfiles(t)
			title := filepath.Join(root, aggregateName)
			if drift == "title" {
				put(t, title, doc{"id": id, "thread_name": "fixture"})
			}
			desktopDB := filepath.Join(root, "sqlite", "state_5.sqlite")
			db := probeDB(t, desktopDB, "CREATE TABLE threads(id TEXT,rollout_path TEXT)")
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			o := options{"client": {"native"}, "engine": {"codex"}, "delete_action": {"plan"}, "record_id": {id}, "codex_home": {root}, "codex_bin": {exe}}
			adapters := map[string]JointAdapter{"native": {Plan: DesktopJointPlan, Front: DesktopJointFront}}
			got, rc, handled := JointOperation([]string{"delete"}, o, adapters)
			if rc != 0 || !handled {
				t.Fatal(got)
			}
			plan := got.(doc)
			status := func() doc {
				r, _, ok := JointOperation([]string{"operation", "status"}, options{"operation_id": {str(plan["operation_id"])}}, adapters)
				if !ok || r.(doc)["plan_sha256"] != plan["plan_sha256"] {
					t.Fatal("lost approval", r)
				}
				return r.(doc)
			}
			if r := status(); r["goal_status"] != "ready" {
				t.Fatal(r)
			}
			switch drift {
			case "desktop":
				db = probeDB(t, desktopDB, "")
				execProbeSQL(t, db, "INSERT INTO threads VALUES(?,?)", id, "rollout-"+id+".jsonl")
			case "native":
				db = probeDB(t, filepath.Join(root, "state_5.sqlite"), "")
				execProbeSQL(t, db, "UPDATE threads SET cwd='changed' WHERE id=?", id)
			case "replacement", "title":
				path := files[4]
				if drift == "title" {
					path = title
				}
				b, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if err := os.Rename(path, filepath.Join(t.TempDir(), "prior")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, b, 0600); err != nil {
					t.Fatal(err)
				}
			case "sidecar":
				put(t, files[1]+"-wal", doc{})
			case "alias":
				if err := os.Link(files[2], filepath.Join(t.TempDir(), "alias")); err != nil {
					t.Fatal(err)
				}
			case "directory":
				dir := filepath.Dir(files[3])
				if err := os.Rename(dir, filepath.Join(t.TempDir(), "old")); err != nil {
					t.Fatal(err)
				}
				seedSessionMetadata(t, filepath.Dir(dir))
			case "backup":
				path := filepath.Join(filepath.Dir(files[2]), "cindy.db.bak.1")
				db = probeDB(t, path, "CREATE TABLE sessions(sdk_session_id TEXT);CREATE TABLE messages(role TEXT,content TEXT)")
				execProbeSQL(t, db, "INSERT INTO sessions VALUES(?)", id)
			case "restore":
				put(t, files[0], doc{"snapshot": doc{"kind": "agent", "agent": doc{"id": "agent", "persistence": doc{"sessionId": id}}}})
			case "browser":
				put(t, filepath.Join(filepath.Dir(files[3]), "000004.log"), doc{"threadId": id})
			case "shared-home":
				t.Setenv("PASEO_HOME", root)
			}
			r := status()
			if r["goal_status"] == "ready" || r["mutation_started"] != false || r["modified"] != false || len(r["blockers"].([]any)) == 0 {
				t.Fatal("unverified plan remains ready", r["goal_status"], r["blockers"])
			}
			if !same(preparedSnapshot(root).ids(), []string{id}) {
				t.Fatal("query modified native records")
			}
			if drift == "native" || drift == "title" {
				return
			}
			next, code, _ := JointOperation([]string{"delete"}, o, adapters)
			if drift == "replacement" || drift == "directory" {
				fresh := next.(doc)
				if code != 0 || fresh["goal_status"] != "ready" || fresh["plan_sha256"] == plan["plan_sha256"] {
					t.Fatal("replacement requires fresh approval", code, fresh["goal_status"])
				}
				_, prev, e1 := readJoint(str(plan["operation_id"]), "native", "", nil)
				_, now, e2 := readJoint(str(fresh["operation_id"]), "native", "", nil)
				if e1 != nil || e2 != nil || canonical(prev.proof.vacant) == canonical(now.proof.vacant) {
					t.Fatal("replacement not bound to a new physical identity", e1, e2)
				}
				return
			}
			if code == 0 || next.(doc)["goal_status"] != "blocked" || next.(doc)["operation_id"] != "" || next.(doc)["mutation_started"] != false {
				t.Fatal("conflict admitted", code, next.(doc)["goal_status"], next.(doc)["blockers"])
			}
		})
	}
}

func reopenedStorage(t *testing.T, dir string) []string {
	t.Helper()
	const head = "2026/12/12-01:02:03.000004 1234 "
	log := head + "Reusing MANIFEST " + dir + "/MANIFEST-000002\n" + head + "Recovering log #3\n" + head + "Reusing old log " + dir + "/000003.log \n"
	paths := []string{filepath.Join(dir, "LOG"), filepath.Join(dir, "LOG.old")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte(log), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func workspaceIdentity(t *testing.T, receipt string) string {
	t.Helper()
	dir := filepath.Dir(filepath.Dir(receipt))
	for _, name := range []string{"agent-timelines", "agent-requests", "schedules"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "server-id")
	if err := os.WriteFile(file, []byte("srv_A12b34cDEf-_\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestReopenedProfiles(t *testing.T) {
	for _, name := range []string{"workspace", "Paseo", "T3"} {
		t.Run(name, func(t *testing.T) {
			root, exe, id := jointNativeSample(t)
			files := independentProfiles(t)
			var watched []string
			if name == "workspace" {
				watched = []string{workspaceIdentity(t, files[0])}
			} else {
				index := 3
				if name == "T3" {
					index = 4
				}
				watched = reopenedStorage(t, filepath.Dir(files[index]))
			}
			front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
			p, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := hostfs.DecodeJSON([]byte(canonical(p.proof.wire())))
			if err != nil {
				t.Fatal(err)
			}
			z, err := frozenProof(raw.(doc))
			if err != nil {
				t.Fatal(err)
			}
			z.frontend = front
			release, _, err := guardJointTransaction(&z, nil)
			if err != nil {
				t.Fatal(err)
			}
			func() {
				defer release()
				for _, path := range watched {
					if os.WriteFile(path, nil, 0600) == nil {
						t.Fatal("metadata overwritten")
					}
				}
				if err := z.validateSource(nil); err != nil {
					t.Fatal(err)
				}
			}()
			reject := func() {
				t.Helper()
				if _, _, err := desktopProtection(nil, os.Getenv("USERPROFILE"), os.Getenv("CODEX_HOME"), nil); err == nil || z.validateSource(nil) == nil {
					t.Fatal("unknown data admitted")
				}
			}
			for _, path := range watched {
				original, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, append(original, id...), 0600); err != nil {
					t.Fatal(err)
				}
				reject()
				if err = os.WriteFile(path, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.validateSource(nil); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(watched[0])
			if name == "workspace" {
				for _, place := range []string{"schedules", "agent-requests", "agent-timelines", "agents", "."} {
					path := filepath.Join(dir, place, "pending.json")
					put(t, path, doc{"resumeCursor": id})
					reject()
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(watched[0], []byte("srv_x12b34cDEf-_\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if z.validateSource(nil) == nil {
					t.Fatal("server change ignored")
				}
			} else {
				for _, n := range []string{"MANIFEST-000002", "000003.log", "LOG.old"} {
					path := filepath.Join(dir, n)
					b, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(path, append(b, 0), 0600); err != nil {
						t.Fatal(err)
					}
					reject()
					if err = os.WriteFile(path, b, 0600); err != nil {
						t.Fatal(err)
					}
				}
				put(t, filepath.Join(dir, "000004.log"), doc{"threadId": id})
				reject()
			}
			if !same(preparedSnapshot(root).ids(), []string{id}) {
				t.Fatal("native changed")
			}
		})
	}
}
