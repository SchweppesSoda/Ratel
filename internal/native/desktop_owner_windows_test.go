package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestDesktopCreatorEvidence(t *testing.T) {
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("CREATE TABLE threads (id TEXT PRIMARY KEY, creator_user_id TEXT, creator_account_id TEXT); INSERT INTO threads VALUES (?, 'user', 'account'), (?, 'user', NULL)", desktopA, desktopB)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	owners, err := desktopCreators(root, []string{desktopA, desktopB})
	want := "electron-owner-atoms:" + sha([]byte(`["user","account"]`))
	if err != nil || len(owners.scopes) != 1 || owners.scopes[desktopA] != want {
		t.Fatal(owners, err)
	}
}

func TestDesktopScopedBindingImages(t *testing.T) {
	const scope = "electron-owner-atoms:verified"
	const alias = "client-new-thread:" + desktopB
	const reverse = "thread-client-id-v1:local%3A" + desktopA
	selected := map[string]bool{desktopA: true}
	owners := desktopOwnerEvidence{t.TempDir(), map[string]string{desktopA: scope}}
	for _, scenario := range []string{"matching", "missing-creator", "other-account", "foreign-global", "second-inverse", "second-forward", "unknown-policy"} {
		t.Run(scenario, func(t *testing.T) {
			policy := doc{"approvalPolicy": "on-request", "approvalsReviewer": "user", "sandboxPolicy": doc{"type": "workspaceWrite", "writableRoots": []any{filepath.Join(t.TempDir(), desktopB)}}}
			atoms := doc{reverse: alias, "client-thread-bindings-v1": doc{alias: desktopA}, "heartbeat-thread-permissions-by-id": doc{desktopA: policy}, "thread-descriptions-v1": doc{desktopA: "description"}, "thread-user-activity-times-v1": doc{canonical([]string{"local", desktopA}): json.Number("123")}, "thread-reference-capability:" + desktopA: true}
			root := doc{scope: atoms, "electron-owner-atoms:other": doc{"keep": desktopB}, "prompt-history": doc{desktopA: []any{doc{"markdown": desktopB, "document": doc{"text": desktopB}}}}, "thread-project-assignments": doc{desktopA: doc{"projectKind": "local", "projectId": desktopB}}}
			evidence := owners
			switch scenario {
			case "missing-creator":
				evidence = desktopOwnerEvidence{}
			case "other-account":
				root["electron-owner-atoms:other"].(doc)["ref"] = desktopA
			case "foreign-global":
				root["electron-owner-value:thread-writable-roots:other"] = doc{desktopA: []any{}}
			case "second-inverse":
				atoms["thread-client-id-v1:remote%3A"+desktopB] = alias
			case "second-forward":
				atoms["client-thread-bindings-v1"].(doc)["other"] = desktopA
			case "unknown-policy":
				policy["otherOwner"] = desktopB
			}
			b, n, err := ownerJSONImage([]byte(canonical(root)), selected, evidence)
			if scenario != "matching" {
				if err == nil {
					t.Fatal("unqualified ownership accepted", string(b))
				}
				return
			}
			var got doc
			if err != nil || n != 8 || json.Unmarshal(b, &got) != nil {
				t.Fatal(n, err, string(b))
			}
			if len(got[scope].(doc)["client-thread-bindings-v1"].(doc)) != 0 || got["electron-owner-atoms:other"].(doc)["keep"] != desktopB {
				t.Fatal(got)
			}
		})
	}
}

func TestDesktopSQLiteOwnerIsolation(t *testing.T) {
	const scope = "electron-owner-atoms:verified"
	const alias = "client-new-thread:" + desktopB
	const keeper = `{ "retained":9007199254740993 }`
	owners := desktopOwnerEvidence{t.TempDir(), map[string]string{desktopA: scope}}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(desktopSettingsDDL + "; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][3]string{{scope, "client-thread-bindings-v1", canonical(doc{alias: desktopA})}, {scope, "thread-client-id-v1:local%3A" + desktopA, canonical(alias)}, {"electron-owner-atoms:other", "keep", keeper}, {"electron-owner-atoms:other", "conflict", canonical(desktopA)}} {
		if _, err = db.Exec("INSERT INTO settings VALUES(?,?,?)", r[0], r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if _, err = desktopEditSettings(ctx, db, []string{desktopA}, owners); err == nil {
		t.Fatal("cross-account reference accepted")
	}
	if _, err = db.Exec("DELETE FROM settings WHERE key='conflict'"); err != nil {
		t.Fatal(err)
	}
	n, err := desktopEditSettings(ctx, db, []string{desktopA}, owners)
	if err != nil || n["references"] != 2 {
		t.Fatal(n, err)
	}
	var got string
	if err = db.QueryRow("SELECT value FROM settings WHERE key='keep'").Scan(&got); err != nil || got != keeper {
		t.Fatal(got, err)
	}
}

func TestDesktopOwnerValueHostIsolation(t *testing.T) {
	home := t.TempDir()
	ev := desktopOwnerEvidence{home, map[string]string{desktopA: "electron-owner-atoms:one"}}
	selected := map[string]bool{desktopA: true}
	key := "electron-owner-value:app-server-projects-migration-by-host:one"
	root := doc{key: doc{"local:" + home: doc{"pendingThreadAssignmentIds": []any{desktopA, desktopB}}}}
	image := func() ([]byte, int, error) { return ownerJSONImage([]byte(canonical(root)), selected, ev) }
	b, n, err := image()
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var changed doc
	if err = json.Unmarshal(b, &changed); err != nil {
		t.Fatal(err)
	}
	pending := changed[key].(doc)["local:"+home].(doc)["pendingThreadAssignmentIds"]
	if canonical(pending) != canonical([]string{desktopB}) {
		t.Fatal(pending)
	}
	root[key].(doc)["remote:another-host"] = doc{"pendingThreadAssignmentIds": []any{desktopA}}
	if _, _, err = image(); err == nil {
		t.Fatal("remote assignment changed")
	}
}
