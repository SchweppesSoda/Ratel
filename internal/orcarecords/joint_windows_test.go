package orcarecords

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const selectedSession = "orca_fixture_01"
const preservedSession = "orca_fixture_02"
const selectedThread = "22222222-2222-4222-8222-222222222222"
const preservedThread = "33333333-3333-4333-8333-333333333333"

func jointTestRow(home, sid, tid string) doc {
	return doc{"schemaVersion": 2, "sessionId": sid, "conversationName": "same", "provider": "codex",
		"location":            doc{"executionHostId": "local", "wslDistro": nil, "workspaceId": "same", "workspaceKind": "folder"},
		"accountHome":         doc{"variable": "CODEX_HOME", "path": home},
		"providerHandleChain": []doc{{"linkId": "link", "handle": doc{"provider": "codex", "threadId": tid}, "origin": "created", "mintedAtFence": 1, "observedAt": 1}},
		"lease": doc{"sessionId": sid, "runtimeKind": "native", "runtimeFence": 1, "handoffStage": nil, "provenHandleLinkId": nil,
			"ownerProcess": nil, "reservedSpawnToken": nil, "leaseDeadlineAt": 1, "lastRenewedAt": 1, "handoffOperationId": nil,
			"journalCheckpoint": nil, "claimKeyId": "key", "claimStatus": "released", "unreconciled": false, "deathEvidence": nil},
		"createdAt": 1, "updatedAt": 1, "options": doc{"model": "synthetic-private"}}
}

func jointFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "orca")
	profile := filepath.Join(root, "profiles", "local-default")
	home := filepath.Join(root, "codex-accounts", "account", "home")
	for _, dir := range []string{profile, filepath.Join(home, "sessions")} {
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	files := map[string]string{
		filepath.Join(home, ".orca-managed-home"): "account\n",
		filepath.Join(root, profileIndex):         `{"schemaVersion":1,"activeProfileId":"local-default","profiles":[{"kind":"local","id":"local-default"}]}`,
		filepath.Join(profile, "orca-data.json"):  `{"schemaVersion":1,"workspaceSession":{"activeTabId":"tab-1","unifiedTabs":{"same":[{"id":"tab-1","entityId":"orca_fixture_01","contentType":"agent-session","worktreeId":"same","groupId":"group","agentSessionAgent":"codex"},{"id":"tab-2","entityId":"orca_fixture_02","contentType":"agent-session","worktreeId":"same","groupId":"group","agentSessionAgent":"codex"}]}}}`,
	}
	for path, raw := range files {
		if e := os.WriteFile(path, []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(root, journalV2))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ddl, e := os.ReadFile("../../tests/fixtures/orca-domain-v2.sql")
	if e != nil {
		t.Fatal(e)
	}
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if _, e = tx.Exec(string(ddl)); e != nil {
		t.Fatal(e)
	}
	for i, sid := range []string{selectedSession, preservedSession} {
		thread := []string{selectedThread, preservedThread}[i]
		if _, e = tx.Exec("INSERT INTO agent_session_records(session_id,record_json) VALUES(?,?)", sid, compact(jointTestRow(home, sid, thread))); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec("INSERT INTO agent_session_tabs VALUES(?,?,?)", []string{"tab-1", "tab-2"}[i], sid, i); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec("INSERT INTO journal_chat_state(session_id,workspace_id,epoch) VALUES(?,'same','epoch')", sid); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = tx.Exec("INSERT INTO agent_session_store_meta VALUES('session_tabs_recorded','1')"); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	return root, profile, home
}

func TestOrcaJointHeldNamespaceAndAtomicCommit(t *testing.T) {
	for _, outcome := range []string{"success", "lost", "interrupted"} {
		t.Run(outcome, func(t *testing.T) {
			root, profile, home := jointFixture(t)
			ids := []string{selectedSession, selectedThread}
			s, e := jointBefore(root, ids, 123)
			if e != nil {
				t.Fatal(e)
			}
			proof, e := jointObject([]byte(compact(s.proof(ids))))
			if e != nil || strings.Contains(compact(proof), "synthetic-private") {
				t.Fatal("invalid or content-bearing approval", e)
			}
			tx, e := hostfs.StartFileTransaction()
			if e != nil {
				t.Fatal(e)
			}
			defer tx.Close()
			calls := 0
			var stages []string
			r, e := s.transact(tx, proof, func(id, stage string, modified bool) error {
				stages = append(stages, stage)
				if stage == "mutation_observed" {
					if calls != 1 || !modified {
						t.Fatal("commit without native confirmation")
					}
					if outcome == "interrupted" {
						return errors.New("stop before commit")
					}
					return tx.Commit()
				}
				return nil
			}, func() error {
				calls++
				for _, path := range []string{s.journal, s.journal + "-wal", filepath.Join(profile, "orca-data.json"), filepath.Join(profile, "orca-data.json.sqlite-export.9.json"), filepath.Join(root, "orca-data.json"), filepath.Join(root, journalV4), filepath.Join(home, ".orca-managed-home")} {
					if e := os.WriteFile(path, []byte("racing writer"), 0600); e == nil {
						t.Fatalf("unprotected during dispatch: %s", path)
					}
				}
				if e := os.Mkdir(filepath.Join(root, "profiles", "unexpected"), 0700); e == nil {
					t.Fatal("profile creation was allowed")
				}
				if e := os.WriteFile(filepath.Join(home, "sessions", "sentinel"), []byte("native"), 0600); e != nil {
					t.Fatal("native store locked", e)
				}
				if outcome == "lost" {
					return errors.New("lost native reply")
				}
				return nil
			})
			tx.Close()
			if calls != 1 {
				t.Fatal("dispatch count", calls, e)
			}
			if outcome == "success" {
				if e != nil || r.Goal != "complete" || !slices.Equal(stages, []string{"mutation_started", "mutation_observed", "verified"}) {
					t.Fatal(r, e, stages)
				}
				if e = jointAfter(proof); e != nil {
					t.Fatal(e)
				}
			} else if e == nil || r.Modified {
				t.Fatal("unexpected commit", r, e)
			}
			for path, f := range s.files {
				raw, e := os.ReadFile(path)
				expected := f.before["sha256"]
				if outcome == "success" {
					expected = f.before["expected_sha256"]
				}
				if e != nil || hashController(raw) != expected {
					t.Fatal("partial or incorrect frontend", path, e)
				}
			}
		})
	}
}

func TestOrcaJointInvalidatesUnselectedChanges(t *testing.T) {
	for _, name := range []string{"new-reference", "shared-thread", "lease", "schema", "copy", "same-path", "workspace"} {
		t.Run(name, func(t *testing.T) {
			root, profile, home := jointFixture(t)
			ids := []string{selectedSession, selectedThread}
			before, e := jointBefore(root, ids, 123)
			if e != nil {
				t.Fatal(e)
			}
			dbPath := filepath.Join(root, journalV2)
			file := filepath.Join(profile, "orca-data.json")
			raw, e := os.ReadFile(file)
			if e != nil {
				t.Fatal(e)
			}
			switch name {
			case "copy":
				e = os.WriteFile(file+".bak.1", raw, 0600)
			case "same-path":
				if e = os.Rename(file, filepath.Join(t.TempDir(), "old")); e == nil {
					e = os.WriteFile(file, raw, 0600)
				}
			case "workspace":
				e = os.WriteFile(file, []byte(strings.Replace(string(raw), "tab-1", "tab-2", 1)), 0600)
			default:
				db, err := sql.Open("sqlite", dbPath)
				if err != nil {
					t.Fatal(err)
				}
				switch name {
				case "new-reference":
					_, e = db.Exec("INSERT INTO agent_session_records(session_id,record_json) VALUES(?,?)", "new_session", compact(jointTestRow(home, "new_session", selectedThread)))
				case "shared-thread":
					_, e = db.Exec("UPDATE agent_session_records SET record_json=? WHERE session_id=?", compact(jointTestRow(home, preservedSession, selectedThread)), preservedSession)
				case "lease":
					_, e = db.Exec("UPDATE agent_session_records SET record_json=json_set(record_json,'$.lease.unreconciled',json('true')) WHERE session_id=?", selectedSession)
				case "schema":
					_, e = db.Exec("CREATE TRIGGER sqliteXsurprise AFTER DELETE ON agent_session_records BEGIN DELETE FROM agent_session_tabs; END")
				}
				db.Close()
			}
			if e != nil {
				t.Fatal(e)
			}
			after, e := jointBefore(root, ids, 123)
			if e == nil && compact(before.proof(ids)) == compact(after.proof(ids)) {
				t.Fatal("approval survived", name)
			}
			if e == nil && name != "copy" && name != "same-path" && name != "workspace" {
				t.Fatal("unqualified reference accepted", name)
			}
		})
	}
}

func TestOrcaJointProtectsSecondaryReferences(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	s := jointSnapshot{sid: selectedSession, ids: []string{selectedThread}}
	if _, err = tx.Exec(`CREATE TABLE journal_items(session_id TEXT, codex_thread_id TEXT);
        CREATE TABLE journal_submission_attempts(session_id TEXT, codex_thread_id TEXT);
        CREATE TABLE profile_state_automation_runs_meta(domain, presence, domain_version, revision, updated_at, content_hash);
        CREATE TABLE profile_state_automation_runs(run_id, ordinal, payload, content_hash, revision, updated_at)`); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"journal_items", "journal_submission_attempts"} {
		if _, err = tx.Exec("INSERT INTO "+table+" VALUES(?,?)", preservedSession, selectedThread); err != nil {
			t.Fatal(err)
		}
		if err = s.domainGuard(t.Context(), tx, orcaDomain304); err == nil || err.Error() != "orca_joint_protective_journal_reference" {
			t.Fatal(table, err)
		}
		if _, err = tx.Exec("DELETE FROM " + table); err != nil {
			t.Fatal(err)
		}
	}
	for _, sid := range []string{preservedSession, selectedSession} {
		if _, err = tx.Exec("DELETE FROM profile_state_automation_runs; DELETE FROM profile_state_automation_runs_meta"); err != nil {
			t.Fatal(err)
		}
		payload := compact(doc{"id": "keeper", "sessionId": sid})
		if _, err = tx.Exec("INSERT INTO profile_state_automation_runs VALUES('keeper',0,?,?,1,123)", payload, hashController([]byte(payload))); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO profile_state_automation_runs_meta VALUES('automationRuns','array',1,1,123,?)", hashController([]byte("["+payload+"]"))); err != nil {
			t.Fatal(err)
		}
		err = s.checkAutomation(t.Context(), tx, 1)
		if sid == preservedSession && err != nil || sid == selectedSession && (err == nil || err.Error() != "orca_joint_protected_automation_run") {
			t.Fatal(sid, err)
		}
	}
}
