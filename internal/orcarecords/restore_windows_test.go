package orcarecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreIndexMergesLocalSources(t *testing.T) {
	root, profile, _ := jointFixture(t)
	path := filepath.Join(profile, "orca-data.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".bak.0", ".sqlite-export.15.json"} {
		if err = os.WriteFile(path+suffix, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	state, err := jointObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	state["workspaceSessionsByHostId"] = doc{"local": state["workspaceSession"], "runtime:remote": state["workspaceSession"]}
	if err = os.WriteFile(path, []byte(compact(state)), 0600); err != nil {
		t.Fatal(err)
	}
	s := newSnapshot(root)
	s.readOnly = true
	var j journal
	if err = s.readRestore(&j); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{selectedSession, preservedSession} {
		if got := len(s.restore.sources[id]); got != 4 {
			t.Fatal(id, got)
		}
	}
	if err = jointAfter(s.proof(nil)); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = jointAfter(s.proof(nil)); err == nil {
		t.Fatal("mixed generations")
	}
}

func TestRestoreIndexRejectsUnattributedJournalThread(t *testing.T) {
	root, _, _ := jointFixture(t)
	db, err := sql.Open("sqlite", filepath.Join(root, journalV2))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO journal_items(session_id,epoch,item_id,ordinal,revision,sequence,sequence_index,owner_fence,codex_thread_id,payload_json)
        VALUES(?,'epoch','turn',1,1,1,0,1,?,'{}')`, preservedSession, selectedThread)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := newSnapshot(root)
	s.readOnly = true
	if err = s.readRestore(&journal{}); err == nil || err.Error() != "orca_journal_thread_unverified" {
		t.Fatal(err)
	}
}

func TestRestoreIndexRejectsIncompleteInventory(t *testing.T) {
	for _, name := range []string{"peer-tab", "lost-head", "lost-tab", "journal-marker", "parallel", "unknown-export", "profile-index", "no-current", "malformed-backup", "foreign-host", "unregistered", "wrong-agent", "unknown-session", "native-missing"} {
		t.Run(name, func(t *testing.T) {
			root, profile, _ := jointFixture(t)
			path := filepath.Join(profile, "orca-data.json")
			raw, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			switch name {
			case "lost-head", "lost-tab", "journal-marker":
				db, err := sql.Open("sqlite", filepath.Join(root, journalV2))
				if err != nil {
					t.Fatal(err)
				}
				query := map[string]string{
					"lost-head":      "DELETE FROM journal_chat_state",
					"lost-tab":       "DELETE FROM agent_session_tabs",
					"journal-marker": "UPDATE agent_session_store_meta SET value='0'",
				}[name]
				_, e = db.Exec(query)
				db.Close()
			case "parallel":
				e = os.WriteFile(filepath.Join(root, journalV4), nil, 0600)
			case "unknown-export":
				e = os.WriteFile(path+".sqlite-export.bad.json", raw, 0600)
			case "unregistered":
				e = os.Mkdir(filepath.Join(root, "profiles", "extra"), 0700)
			case "profile-index":
				e = os.Remove(filepath.Join(root, profileIndex))
			case "no-current":
				e = os.Rename(path, path+".bak.0")
			case "malformed-backup":
				e = os.WriteFile(path+".bak.1", []byte("{"), 0600)
			case "native-missing": // The journal and workspace alone do not prove the native record.
			default:
				old, next := "tab-2", "conflict"
				switch name {
				case "wrong-agent":
					old, next = "codex", "claude"
				case "unknown-session":
					old, next = selectedSession, "unknown_id"
				case "foreign-host":
					old, next = `"groupId"`, `"executionHostId":"invalid","groupId"`
				}
				e = os.WriteFile(path+".bak.2", []byte(strings.Replace(string(raw), old, next, 1)), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			result, code := Run(map[string][]string{"orca_root": {root}, "record_id": {"orca:" + selectedSession}})
			if code != 1 || result.(doc)["goal_satisfied"] != false || len(result.(doc)["errors"].([]doc)) == 0 {
				t.Fatal(name, code, result)
			}
			if name != "native-missing" {
				if _, e = jointBefore(root, []string{selectedSession}, 123); e == nil {
					t.Fatal("plan admitted conflict", name)
				}
			}
		})
	}
}

func TestRestorePairingIdentityOnly(t *testing.T) {
	root, _, _ := jointFixture(t)
	key := filepath.Join(root, "orca-e2ee-keypair.json")
	raw := []byte(`{"publicKeyB64":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","privateKey":"SYNTHETIC"}`)
	if err := os.WriteFile(key, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s := newSnapshot(root)
	s.readOnly = true
	if err := s.readRestore(&journal{}); err != nil {
		t.Fatal(err)
	}
	if s.pairingFileID == nil || s.files[key] != nil || strings.Contains(compact(s.proof(nil)), hashController(raw)) {
		t.Fatal("key material entered inventory")
	}
	if err := checkGeneration(s.proof(nil), s.pairingFileID); err != nil {
		t.Fatal(err)
	}
	plan, err := jointBefore(root, []string{selectedSession}, 123)
	if err != nil {
		t.Fatal(err)
	}
	if plan.files[key] == nil || plan.files[key].before["sha256"] != hashController(raw) {
		t.Fatal("missing executor authority")
	}
	if err = os.Rename(key, filepath.Join(t.TempDir(), "old")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(key, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = checkGeneration(s.proof(nil), s.pairingFileID); err == nil {
		t.Fatal("replaced pairing file accepted")
	}
}
