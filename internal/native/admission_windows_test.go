package native

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectAdmissionBehindBlockedSource(t *testing.T) {
	root, _, id := jointNativeSample(t)
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	put(t, filepath.Join(home, ".paseo", "unknown.json"), doc{})
	db := probeDB(t, filepath.Join(root, "sqlite", "state_5.sqlite"), "CREATE TABLE threads(id TEXT, rollout_path TEXT)")
	inspect := func() doc {
		t.Helper()
		out, rc := Run([]string{"records"}, options{"client": {"native"}, "engine": {"codex"}, "codex_home": {root}, "record_id": {id}, "inspect_clients": {"true"}})
		if rc != 0 {
			t.Fatal(rc)
		}
		result := out.(doc)
		evidence := result["native_evidence"].(doc)
		if result["frontend_protection"].(doc)["status"] != "blocked" || evidence["authorizes_delete"] != false ||
			strings.Contains(canonical(evidence), otherThread) || result["plan_sha256"] != nil {
			t.Fatal("inventory leaked unselected data or produced authority")
		}
		return evidence
	}
	first := inspect()
	if first["families_verified"] != 1 || first["family_members_verified"] != 1 || first["schema_checked"] != true ||
		first["desktop_sql"].(doc)["protected_databases_checked"] != 1 {
		t.Fatal(first)
	}
	execProbeSQL(t, db, "INSERT INTO threads VALUES(?,?)", otherThread, "rollout-"+id+".jsonl")
	if inspect()["desktop_sql"].(doc)["issue"] != "protected_reference" {
		t.Fatal("missed a competing claim in the nested WAL")
	}
	native := probeDB(t, filepath.Join(root, "state_5.sqlite"), "CREATE TRIGGER extra AFTER DELETE ON threads BEGIN SELECT 1; END;")
	execProbeSQL(t, native, "INSERT INTO thread_spawn_edges VALUES(?,?)", id, otherThread)
	broken := inspect()
	if broken["schema_checked"] != false || broken["family_members_verified"] != 0 || broken["families_verified"] != 0 ||
		broken["family_issues"].(map[string]int)["selection_incomplete"] != 1 {
		t.Fatal(broken)
	}
}

func TestInspectHistoricalDesktopBindings(t *testing.T) {
	root, _, id := jointNativeSample(t)
	state := probeDB(t, filepath.Join(root, "state_5.sqlite"), "ALTER TABLE threads ADD COLUMN creator_user_id TEXT; ALTER TABLE threads ADD COLUMN creator_account_id TEXT")
	execProbeSQL(t, state, "UPDATE threads SET creator_user_id='u', creator_account_id='a'")
	scope := "electron-owner-atoms:" + hash([]string{"u", "a"})
	alias := "client-new-thread:" + desktopB
	reverse := "thread-client-id-v1:local%3A" + id
	atoms := doc{"client-thread-bindings-v1": doc{alias: id}, reverse: alias}
	put(t, filepath.Join(root, desktopStates[0]), doc{scope: atoms})
	settings := probeDB(t, filepath.Join(root, desktopSettings[0]), desktopSettingsDDL+"; PRAGMA user_version=1")
	for k, v := range atoms {
		execProbeSQL(t, settings, "INSERT INTO settings VALUES(?,?,?)", scope, k, canonical(v))
	}
	execProbeSQL(t, settings, "INSERT INTO settings VALUES('global','prompt-history',?)", canonical(doc{"private": id}))
	review := func() doc {
		t.Helper()
		v, rc := Run([]string{"records"}, options{"client": {"native"}, "codex_home": {root}, "record_id": {id}, "inspect_clients": {"true"}})
		if rc != 0 {
			t.Fatal(rc)
		}
		b, ok := v.(doc)["native_evidence"].(doc)["desktop_bindings"].(doc)
		if !ok || strings.Contains(canonical(b), scope) || strings.Contains(canonical(b), alias) || strings.Contains(canonical(b), "private") {
			t.Fatal("missing or unredacted binding report")
		}
		return b
	}
	if b := review(); b["verified_threads"] != 1 || b["reciprocal_pairs"] != 2 || b["conflicts"] != 0 || b["settings_sidecars"] == 0 {
		t.Fatal(b)
	}
	execProbeSQL(t, settings, "INSERT INTO settings VALUES(?,?,?)", scope, "thread-client-id-v1:remote%3A"+id, canonical(alias))
	if b := review(); b["verified_threads"] != 0 || b["conflicts"] != 1 {
		t.Fatal(b)
	}
	execProbeSQL(t, state, "UPDATE threads SET creator_user_id='moved'")
	if b := review(); b["reciprocal_pairs"] != 0 || b["conflicts"] != 2 {
		t.Fatal(b)
	}
}

func TestDesktopConflictingGenerationsStopPlanner(t *testing.T) {
	root, _, id := jointNativeSample(t)
	state := probeDB(t, filepath.Join(root, "state_5.sqlite"), "ALTER TABLE threads ADD COLUMN creator_user_id TEXT; ALTER TABLE threads ADD COLUMN creator_account_id TEXT")
	execProbeSQL(t, state, "UPDATE threads SET creator_user_id='u', creator_account_id='a'")
	scope := "electron-owner-atoms:" + hash([]string{"u", "a"})
	image := func(name, client string) {
		alias := "client-new-thread:" + client
		put(t, filepath.Join(root, name), doc{scope: doc{"client-thread-bindings-v1": doc{alias: id}, "thread-client-id-v1:local%3A" + id: alias}})
	}
	image(desktopStates[0], desktopA)
	image(desktopStates[1], desktopB)
	if _, err := desktopPrepare(root, []string{id}); err == nil {
		t.Fatal("conflicting historical client aliases accepted")
	}
	image(desktopStates[1], desktopA)
	if _, err := desktopPrepare(root, []string{id}); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, desktopStates[1]), doc{scope: doc{
		"thread-client-id-v1:local%3A" + otherThread: "client-new-thread:" + desktopA,
	}})
	if _, err := desktopPrepare(root, []string{id}); err == nil {
		t.Fatal("alias claimed by a different thread in an older generation")
	}
	reverse := "thread-client-id-v1:local%3A" + id
	alias := "client-new-thread:" + desktopA
	atoms := doc{"client-thread-bindings-v1": doc{alias: id}, reverse: alias,
		strings.Replace(reverse, "%3A", "%3a", 1): "client-new-thread:" + desktopB}
	if v, found := localClientBinding(atoms, id); !found || v != "" {
		t.Fatal("conflicting spellings for the same local key")
	}
}
