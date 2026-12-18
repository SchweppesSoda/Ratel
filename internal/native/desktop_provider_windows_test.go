package native

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// All five roots contain data. None is a session store with a zero-match
// query. Every byte is either a workspace receipt, a lock or schema metadata.
func independentProfiles(t *testing.T) []string {
	t.Helper()
	home, app := os.Getenv("USERPROFILE"), os.Getenv("APPDATA")
	for _, dir := range independentEmptyStores() {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	receipt, _, _ := workspaceReceipt(t, filepath.Join(home, ".paseo", "creations"), "alpha")
	workspaceReceipt(t, filepath.Dir(receipt), "beta")
	workspaceReceipt(t, filepath.Dir(receipt), "gamma")
	manifest := filepath.Join(app, "CindyGlobal", "cindy.db"+migrationSuffix)
	put(t, manifest, doc{"version": 1, "legacyBaselineVersion": 1, "migrations": []doc{{"fileName": "0001_init.sql", "seq": 1, "sqlHash": sha(nil), "scriptHash": nil}}})
	owner := filepath.Join(home, ".t3", "userdata", "server-owner.sqlite")
	if err := os.MkdirAll(filepath.Dir(owner), 0700); err != nil {
		t.Fatal(err)
	}
	sector := make([]byte, 512)
	sector[22] = 2
	for path, b := range map[string][]byte{owner: nil, owner + "-journal": sector} {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{receipt, owner, manifest, filepath.Join(seedSessionMetadata(t, filepath.Join(app, "Paseo")), "000003.log"), filepath.Join(seedSessionMetadata(t, filepath.Join(app, "t3code-v2")), "MANIFEST-000002")}
}

func independentEmptyStores() []string {
	app := os.Getenv("APPDATA")
	return []string{
		filepath.Join(os.Getenv("USERPROFILE"), ".paseo", "agents"),
		filepath.Join(app, "CindyGlobal", "codex-accounts"),
		filepath.Join(app, "Paseo", "IndexedDB"),
		filepath.Join(app, "Paseo", "Local Storage"),
		filepath.Join(app, "t3code-v2", "IndexedDB"),
		filepath.Join(app, "t3code-v2", "Local Storage"),
	}
}

func desktopPair(t *testing.T, root, keeper string, targets ...string) {
	t.Helper()
	db := probeDB(t, filepath.Join(root, "state_5.sqlite"), "")
	for _, id := range targets {
		execProbeSQL(t, db, "UPDATE threads SET creator_user_id='fixture',creator_account_id='owner' WHERE id=?", id)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for i, base := range []string{"codex.db", "codex-dev.db"} {
		catalog := probeDB(t, filepath.Join(root, "sqlite", base), "CREATE TABLE local_thread_catalog(host_id TEXT,thread_id TEXT,display_title TEXT,UNIQUE(host_id,thread_id));CREATE TABLE local_thread_catalog_metadata(id INTEGER PRIMARY KEY,catalog_revision INTEGER);INSERT INTO local_thread_catalog_metadata VALUES(1,10);")
		execProbeSQL(t, catalog, "INSERT INTO local_thread_catalog VALUES ('local',?,'keep'),('remote',?,'remote')", keeper, targets[0])
		for j, id := range targets {
			if len(targets) <= 2 || i == j%2 {
				execProbeSQL(t, catalog, "INSERT INTO local_thread_catalog VALUES ('local',?,'demo')", id)
			}
		}
		if err := catalog.Close(); err != nil {
			t.Fatal(err)
		}
	}
	scope := "electron-owner-atoms:" + hash([]string{"fixture", "owner"})
	for i, base := range desktopStates {
		forward := doc{}
		atoms := doc{"client-thread-bindings-v1": forward}
		for j, id := range targets {
			if i > 0 && j >= 2 {
				break
			}
			alias := fmt.Sprintf("client-new-thread:01234567-1111-4444-8888-%012d", j+1)
			forward[alias] = id
			atoms["thread-client-id-v1:local%3A"+id] = alias
		}
		put(t, filepath.Join(root, base), doc{scope: atoms, "ids": []string{keeper}})
	}
}

func TestDesktopProviderWithIndependentData(t *testing.T) {
	const guardian = "401078ce-6c6a-42cb-a6f1-4bab32cae1dd"
	for _, scenario := range []string{"complete", "index-only", "partial", "reopened"} {
		t.Run(scenario, func(t *testing.T) {
			root, binary, ids, keeper := seedProviderFamily(t, guardian)
			want := []string{keeper, guardian}
			other := []string{guardian}
			requests := 3
			if scenario == "index-only" {
				want = append([]string{keeper}, ids...)
				other = ids
				ids = []string{guardian}
				requests = 1
			}
			complete := scenario == "complete" || scenario == "index-only"
			files := independentProfiles(t)
			files = append(files, projectCatalogs(t, filepath.Dir(files[2]), ids[0])...)
			parent := ids[len(ids)-1]
			desktopPair(t, root, keeper, parent, other[len(other)-1])
			initial := preparedSnapshot(root)
			if !initial.missingGuardian(guardian) || len(initial.ids()) != 6 {
				t.Fatal("incomplete synthetic family or index-only record")
			}
			o := options{"client": {"native"}, "engine": {"codex"}, "delete_action": {"plan"}, "record_id": ids, "codex_home": {root}, "codex_bin": {binary}}
			adapters := map[string]JointAdapter{"native": {Plan: DesktopJointPlan, Front: DesktopJointFront}}
			got, rc, ok := JointOperation([]string{"delete"}, o, adapters)
			if !ok || rc != 0 {
				t.Fatal("plan", rc, got)
			}
			plan := got.(doc)
			id := str(plan["operation_id"])
			p, n, err := readJoint(id, "native", "", nil)
			if err != nil || p["plan_sha256"] != plan["plan_sha256"] || len(n.proof.vacant) != 5 || !slices.Equal(n.members, ids) || len(p["actions"].([]any)) != 2 || len(p["child_batches"].([]any)) != 2 {
				t.Fatal("wrong scope", err)
			}
			check := func(verb string) doc {
				got, _, ok := JointOperation([]string{"operation", verb}, options{"operation_id": {id}}, adapters)
				if !ok || got.(doc)["plan_sha256"] != p["plan_sha256"] {
					t.Fatal("cold query", got)
				}
				return got.(doc)
			}
			if status := check("status"); status["goal_status"] != "ready" {
				t.Fatal(status)
			}
			o["record_id"] = other
			peer, rc, ok := JointOperation([]string{"delete"}, o, adapters)
			if !ok || rc != 0 || peer.(doc)["goal_status"] != "ready" {
				t.Fatal("could not freeze independent selection", rc, peer)
			}
			peerStatus := func(ready bool) {
				t.Helper()
				v, code, handled := JointOperation([]string{"operation", "status"}, options{"operation_id": {str(peer.(doc)["operation_id"])}}, adapters)
				if !handled || (code == 0) != ready || (v.(doc)["goal_status"] == "ready") != ready || v.(doc)["plan_sha256"] != peer.(doc)["plan_sha256"] || v.(doc)["mutation_started"] != false || v.(doc)["modified"] != false {
					t.Fatal("incorrect unused approval after a change to its keeper set", code, v)
				}
			}
			peerStatus(true)
			calls, front, err := runDesktopProvider(t, p, n, files, scenario)
			if calls == 0 {
				t.Fatal("not dispatched", err, front)
			}
			final := check("verify")
			status := check("status")
			peerStatus(false)
			if final["modified"] != true || final["mutation_started"] != true || status["modified"] != true {
				t.Fatal("lost mutation", final, status)
			}
			current := preparedSnapshot(root)
			left := current.ids()
			if scenario == "partial" {
				want = append(want, ids[1:]...)
			}
			slices.Sort(want)
			if !slices.Equal(left, want) || current.missingGuardian(guardian) != (scenario != "index-only") {
				t.Fatal("wrong surviving set", left, want)
			}
			if complete {
				if err != nil || calls != requests || final["goal_status"] != "complete" || status["goal_status"] != "complete" {
					t.Fatal(err, front, final, status)
				}
			} else if final["goal_status"] == "complete" || status["goal_status"] == "complete" {
				t.Fatal("false completion", final, status)
			}
			if scenario == "reopened" && final["batches"].([]doc)[0]["status"] != "complete" {
				t.Fatal("lost completed batch", final)
			}
			for _, base := range desktopStates {
				b, e := os.ReadFile(filepath.Join(root, base))
				if e != nil || !strings.Contains(string(b), keeper) || strings.Contains(string(b), parent) != !complete {
					t.Fatal("incorrect desktop state", e)
				}
			}
			after, _, _, e := desktopSnapshot(root)
			image := "before"
			if complete {
				image = "after"
			}
			if e != nil || canonical(after) != canonical(p["frontend"].(doc)[image]) {
				t.Fatal("desktop image mismatch", e)
			}
			if err := n.proof.validateSource(nil); err != nil {
				t.Fatal(err)
			}
			if scenario == "complete" {
				put(t, files[2], doc{"unexpected": true})
				put(t, filepath.Join(root, desktopStates[0]), doc{"changed": true})
				for _, verb := range []string{"status", "verify"} {
					stale := check(verb)
					if stale["goal_status"] != "unknown" || stale["modified"] != true || stale["mutation_started"] != true {
						t.Fatal(stale)
					}
					for _, b := range stale["batches"].([]doc) {
						if b["previously_completed"] != true || b["status"] == "complete" {
							t.Fatal("lost historical completion on drift", b)
						}
					}
				}
			}
		})
	}
}

func runDesktopProvider(t *testing.T, p doc, n nativeParent, files []string, scenario string) (int, doc, error) {
	t.Helper()
	root, binary, id := n.proof.root, str(n.runtime["path"]), str(p["operation_id"])
	ids, parent := n.members, n.record
	// These clients exist only in the fixture. Exercise the actual outer TxF,
	// inner journal, signed provider and original child verification.
	calls := 0
	held := func() {
		for _, dir := range independentEmptyStores() {
			if entry, ok := n.proof.vacant[filepath.Dir(dir)].(doc); ok && entry["consumer_v3"] != nil {
				if os.Rename(filepath.Dir(dir), filepath.Dir(dir)+".old") == nil {
					t.Fatal("consumer root replaced", dir)
				}
				continue
			}
			if os.WriteFile(filepath.Join(dir, "recovery"), nil, 0600) == nil || os.Rename(dir, dir+".old") == nil {
				t.Fatal("sibling namespace not held", dir)
			}
		}
		for _, path := range files {
			if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
				f.Close()
				t.Fatal("write lease missing", path)
			}
			if filepath.Base(filepath.Dir(path)) != "locations" && os.WriteFile(filepath.Join(filepath.Dir(path), "recovery"), nil, 0600) == nil {
				t.Fatal("namespace lease missing", path)
			}
		}
	}
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	run := func() error {
		var e error
		release, _, e = guardJointTransaction(&n.proof, nil)
		if e != nil {
			return e
		}
		rebuilt, manual, e := buildBoundDelete(root, binary, ids, id, str(p["plan_path"]), n.engines, n.proof.frontend)
		if e != nil || rebuilt["plan_sha256"] != n.doc["plan_sha256"] {
			t.Fatal("changed approval", e)
		}
		opts := options{"codex_home": {root}, "codex_bin": {binary}, "thread_id": {parent}}
		result, e := executeNativeBatch(opts, manual, 30*time.Second, n.child, func(s *server) error {
			calls++
			held()
			if s.home != root {
				t.Fatal("wrong provider home")
			}
			if scenario == "partial" && calls == 2 {
				return errors.New("interrupted after first guardian")
			}
			return nil
		})
		if e != nil || result["goal_status"] != "complete" {
			if scenario != "partial" || result["modified"] != true || result["mutation_started"] != true {
				t.Fatal("native", result, e)
			}
			return errors.New("partial")
		}
		confirmed, _, _ := n.command("operation", "verify", options{"operation_id": {id}})
		if confirmed.(doc)["goal_status"] != "complete" {
			t.Fatal("native verification", confirmed)
		}
		return nil
	}
	front, err := desktopJointFront("apply", p, run, func() error {
		if calls > 0 {
			held()
			if scenario == "reopened" {
				return errors.New("fixture restarted")
			}
		}
		return nil
	})
	if release != nil {
		release()
		release = nil
	}
	return calls, front, err
}
