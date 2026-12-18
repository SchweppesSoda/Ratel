package frontrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestWorkBuddyAttemptRemainsVisibleDuringNamespaceLease(t *testing.T) {
	checkout := filepath.Clean(t.TempDir())
	if err := os.WriteFile(filepath.Join(checkout, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RATEL_CHECKOUT", checkout)
	roots := []string{filepath.Clean(t.TempDir()), filepath.Clean(t.TempDir())}
	const sid = "00000000-0000-4000-8000-000000000001"
	s := &buddyScope{roots: roots, family: buddySession, ids: map[string][]string{roots[0]: {sid}, roots[1]: {sid}}, owners: map[string]string{sid: "00000000-0000-4000-8000-000000000010"}}
	d := buddyDraft{objects: doc{}}
	for _, root := range roots {
		item, _, err := offlineStat(root, true, true, 0)
		if err != nil {
			t.Fatal(err)
		}
		d.objects[root] = item
	}
	path, err := legacy.PlanLocation("lease", "")
	if err != nil {
		t.Fatal(err)
	}
	p := doc{"schema_version": buddyOfflineSchema, "operation_id": "lease", "plan_path": path, "scope": s.describe(),
		"child_batches": s.batches("lease"), "approved_directory_metadata": d.approvedDirectories(),
		"proof": doc{"launcher": doc{"active_roots": roots}}}
	hash, err := legacy.PlanHash(p)
	if err != nil {
		t.Fatal(err)
	}
	p["plan_sha256"] = hash
	children, err := buddyChildren(p, s)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.AcceptBatch(roots[1], children[1]); err != nil {
		t.Fatal(err)
	}
	if err := publishOfflinePlan(path, path, roots[0], p, children[0]); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPDATA", filepath.Clean(t.TempDir()))
	t.Run("unbound approval before dispatch", func(t *testing.T) { checkBuddyUnboundHistory(t, hash, false) })
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	action := buddyActionID(p)
	err = legacy.ExecuteWorkBuddyGroup(children, tx, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		if err := mark(action, "mutation_started", false); err != nil {
			t.Fatal(err)
		}
		for _, root := range roots {
			if err := buddyLease(tx, root, obj(d.objects[root])); err != nil {
				t.Fatal(err)
			}
		}
		for i, ch := range children {
			id := text(ch["operation_id"])
			m, b := legacy.WorkBuddyAttemptFacts(roots[i], id, text(ch["plan_sha256"]))
			if m || !b {
				t.Fatalf("lost dispatch under lease for %s, modified %v, started %v", id, m, b)
			}
			if m, b := legacy.WorkBuddyAttemptFacts(roots[i], id, strings.Repeat("0", 64)); m || b {
				t.Fatal("facts attributed to a different approval")
			}
		}
		receipt, body, err := offlineMarker(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := stageOfflineProof(tx, receipt, body); err != nil {
			t.Fatal(err)
		}
		if err := mark(action, "mutation_observed", true); err != nil {
			t.Fatal(err)
		}
		if err := mark(action, "verified", false); err != nil {
			t.Fatal(err)
		}
		return legacy.BatchResult{Goal: "complete", Modified: true, ScanComplete: true, Verified: []string{action}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, ch := range children {
		entry, err := legacy.LookupBatch(roots[i], text(ch["operation_id"]))
		if err != nil || entry.Locked || !entry.MutationObserved(action) || entry.Result["goal_status"] != "complete" {
			t.Fatal("joined observation unavailable", err)
		}
	}
	t.Run("unbound approval after both commits", func(t *testing.T) { checkBuddyUnboundHistory(t, hash, true) })
}

func checkBuddyUnboundHistory(t *testing.T, hash string, committed bool) {
	t.Helper()
	wantChildren := []string{}
	if committed {
		wantChildren = []string{"lease-1", "lease-2"}
	}
	for _, verb := range []string{"status", "verify", "apply"} {
		words := []string{"operation", verb}
		o := options{"operation_id": {"lease"}}
		if verb == "apply" {
			words = []string{"delete"}
			o["delete_action"] = []string{"apply"}
			o["authorized_plan_sha256"] = []string{hash}
			o["clients_closed"] = []string{"true"}
		}
		value, code, handled := boundOfflineWrite(words, o)
		got := obj(value)
		if !handled || got["modified"] != committed || got["mutation_started"] != committed || !sameJSON(got["completed_batch_ids"], wantChildren) {
			t.Fatalf("%s lost original batch facts: %v", verb, got)
		}
		if verb == "status" && committed {
			if code != 0 || got["goal_status"] != "complete" {
				t.Fatalf("historical status: %v", got)
			}
			continue
		}
		if code != 1 || got["goal_status"] != "unknown" || !strings.Contains(string(python(got["blockers"], false)), "workbuddy_original_legacy_history_location_unbound") {
			t.Fatalf("%s accepted an unbound launch location: %v", verb, got)
		}
	}
}

func TestWorkBuddyLauncherHashCollision(t *testing.T) {
	base := filepath.Clean(t.TempDir())
	t.Setenv("PROGRAMDATA", base)
	t.Setenv("WORKBUDDY_BRAND_NAME", "")
	t.Setenv("WORKBUDDY_FALLBACK_HOME", "")
	t.Setenv("WORKBUDDY_STALE_FALLBACK_CONFIG_DIR", "")
	// Construct candidate strings only. Never probe the system fallback.
	first := filepath.Join(base, "Aa")
	t.Setenv("WORKBUDDY_ORIGINAL_USERPROFILE", first)
	a, err := buddyCandidates()
	if err != nil {
		t.Fatal(err)
	}
	hash := buddyLauncherHash(first)
	want := []string{filepath.Join(base, "WorkBuddy", "users", hash, ".workbuddy"), filepath.Join("C:\\WorkBuddy-env", hash, ".workbuddy")}
	if !sameJSON(a["candidate_paths"], want) || a["account_sha256"] != sha([]byte(first)) {
		t.Fatal("unexpected launcher proof", a)
	}
	t.Setenv("WORKBUDDY_ORIGINAL_USERPROFILE", "")
	t.Setenv("USERPROFILE", filepath.Join(base, "BB"))
	b, err := buddyCandidates()
	if err != nil || !sameJSON(a["candidate_paths"], b["candidate_paths"]) || sameJSON(a, b) {
		t.Fatal("launcher collision lost account binding", a, b, err)
	}
}

func TestWorkBuddyLegacyHistoryNamespace(t *testing.T) {
	base := filepath.Clean(t.TempDir())
	roaming := filepath.Join(base, "roaming")
	if err := os.Mkdir(roaming, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPDATA", roaming)
	t.Setenv("WORKBUDDY_USER_DATA_DIR", filepath.Join(base, "desktop"))
	t.Setenv("WORKBUDDY_CONFIG_DIR", filepath.Join(base, "primary"))
	parent := filepath.Join(roaming, "WorkBuddy")
	path := filepath.Join(parent, "codebuddy-sessions.vscdb")
	for _, want := range []string{parent, path} {
		got, missing, err := buddyLegacyHistory()
		if err != nil || got != path || missing != want {
			t.Fatal(got, missing, err)
		}
		tx, err := hostfs.StartFileTransaction()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Close()
		if err := tx.ReserveDirectory(missing); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(missing, []byte("synthetic"), 0600); err == nil {
			t.Fatal("restore source could appear during the transaction")
		}
		tx.Close()
		if want == parent {
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := buddyLegacyHistory(); err == nil {
		t.Fatal("an existing migration source qualified for deletion")
	}
	t.Setenv("APPDATA", "")
	t.Setenv("USERPROFILE", base)
	got, _, err := buddyLegacyHistory()
	if err != nil || got != filepath.Join(base, "AppData", "Roaming", "WorkBuddy", filepath.Base(path)) {
		t.Fatal(got, err)
	}
}

func TestWorkBuddyStartupScope(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(t.TempDir(), ".workbuddy")
	hash := buddyLauncherHash(strings.ToLower(filepath.ToSlash(source)))
	marker := filepath.Join(root, ".fallback-merged-"+hash)
	raw := "source=" + source + "\ntarget=" + root + "\nmerged=1\nreason=marker-missing\nsourceSessionDataMtime=0\nsourceDbMtime=0\nsourceProjectsMtime=0\nby=win32-fallback-data-migration\n"
	if err := os.WriteFile(marker, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := buddyCheckMarker(marker, root, []string{root}); err == nil {
		t.Fatal("a marker authorized an unselected fallback")
	}
	if err := buddyCheckMarker(marker, root, []string{root, source}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("marker inspection followed a source path")
	}
	absent, err := buddyAbsent(filepath.Join(root, "absent", "nested", ".workbuddy"))
	if err != nil || absent != filepath.Join(root, "absent") {
		t.Fatal(absent, err)
	}
}

func TestWorkBuddyStorageKeysAndPinOwners(t *testing.T) {
	const a = "00000000-0000-4000-8000-000000000001"
	const user = "00000000-0000-4000-8000-000000000010"
	const other = "00000000-0000-4000-8000-000000000020"
	roots := []string{filepath.Join(t.TempDir(), "main"), filepath.Join(t.TempDir(), "external")}
	s := &buddyScope{roots: roots, ids: map[string][]string{roots[0]: {a}, roots[1]: {a}}, owners: map[string]string{a: user}, family: buddySession}
	var keys []string
	for _, root := range roots {
		keys = append(keys, target{root: root, id: a, kind: "workbuddy_session"}.key("workbuddy"))
	}
	if s.matchesRecords([]string{a}) || s.matchesRecords(keys[:1]) || !s.matchesRecords(keys) {
		t.Fatal("same UUID across stores requires both exact record keys")
	}
	batches := s.batches("one")
	if len(batches) != 2 || batches[0]["operation_id"] == batches[1]["operation_id"] {
		t.Fatal("each physical store requires an independent batch")
	}
	delete(s.ids, roots[1])
	if s.batches("one")[1]["mutation_family"] != "protect_workbuddy_restore_source" {
		t.Fatal("a restore-only store acquired a delete action")
	}
	ref := func(dir, locator string) doc {
		return doc{"source": filepath.Join(roots[0], "storage", "user-"+dir, "conversations.json"), "source_locator": locator}
	}
	pin := ref(user+"-personal/global", "pinned/1")
	layout := ref(user+"-personal/global", "pinnedLayout/1")
	if buddyPinAccount([]doc{pin, layout, ref(user, "pinned/0")}) != user {
		t.Fatal("current pin and migration source did not resolve")
	}
	for _, refs := range [][]doc{{layout}, {pin, ref(other, "pinned/2")}, {pin, ref(user+"-team/global", "pinned/2")}, {ref(user, "pinned/0")}} {
		if buddyPinAccount(refs) != "" {
			t.Fatal("unqualified pin was attributed", refs)
		}
	}
}

func TestWorkBuddyProjectSelectionMustStillBeDeleted(t *testing.T) {
	root := t.TempDir()
	const id = "00000000-0000-4000-8000-000000000001"
	const owner = "00000000-0000-4000-8000-000000000010"
	row := doc{"id": id, "user_id": owner, "cwd": root, "deleted_at": int64(3), "status": "completed", "transport": "local"}
	data := &buddyData{root: root, sessions: map[string]*buddyRecord{}}
	data.record(id).row = row
	key := target{root: root, id: id, kind: "workbuddy_session"}.key("workbuddy")
	s := &buddyScope{family: buddySession, ids: map[string][]string{root: {id}}, owners: map[string]string{id: owner}, selectedRows: map[string]string{key: buddyHash(row)}}
	if err := s.qualify(data); err != nil {
		t.Fatal(err)
	}
	row["deleted_at"] = int64(0)
	if err := s.qualify(data); err == nil {
		t.Fatal("project scope admitted a record restored before publication")
	}
}

func TestWorkBuddyNestedMembershipAndMissingSource(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "profile")
	history := filepath.Join(root, "space-history")
	dir := filepath.Join(history, "conversations")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var dirs = []string{root, history, dir}
	witness := map[string]doc{}
	names := map[string]string{}
	for _, path := range dirs {
		state, _, err := offlineStat(path, true, true, 0)
		if err != nil {
			t.Fatal(err)
		}
		witness[path] = state
		names[path], err = buddyNames(path, os.Open)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, commit := range []bool{false, true} {
		tx, err := hostfs.StartFileTransaction()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Close()
		missing := filepath.Join(base, "legacy")
		if err = tx.ReserveDirectory(missing); err != nil {
			t.Fatal(err)
		}
		for _, path := range dirs {
			if err = buddyLease(tx, path, witness[path]); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range dirs {
			got, err := buddyNames(path, tx.DirectoryReader)
			if err != nil || got != names[path] {
				t.Fatal("held directory changed", path, err)
			}
			if err = os.WriteFile(filepath.Join(path, "new.json"), nil, 0600); err == nil {
				t.Fatal("a new history path escaped the lease", path)
			}
		}
		if err = os.Mkdir(missing, 0700); err == nil {
			t.Fatal("a new startup source escaped the lease")
		}
		if commit {
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		tx.Close()
		if err = os.Mkdir(missing, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.Remove(missing); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkBuddyReplicaSelectionAndRetention(t *testing.T) {
	root := t.TempDir()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "workbuddy_562.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "workbuddy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("BEGIN;\n" + string(raw) + "\nCOMMIT;"); err != nil {
		t.Fatal(err)
	}
	const a = "00000000-0000-4000-8000-000000000001"
	const b = "00000000-0000-4000-8000-000000000002"
	const user = "00000000-0000-4000-8000-000000000010"
	for _, id := range []string{a, b} {
		if _, err = db.Exec("INSERT INTO sessions(id,user_id,cwd,title,status,created_at,updated_at,transport) VALUES(?,?,?,'private','Completed',1,2,'local')", id, user, root); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s, im, err := buddyReadStore(root, []string{a})
	if err != nil || obj(im.proof["affected_rows"])["sessions"] != int64(1) || len(im.data) == 0 {
		t.Fatal(im.proof, err)
	}
	if s.sessions[b] == nil || s.sessions[a] == nil {
		t.Fatal("before observation incomplete")
	}
	after := t.TempDir()
	if err = os.WriteFile(filepath.Join(after, "workbuddy.db"), im.data, 0600); err != nil {
		t.Fatal(err)
	}
	remain, kept, err := buddyReadStore(after, nil)
	if err != nil || remain.sessions[a] != nil || remain.sessions[b] == nil || kept.proof["retained_rows_sha256"] != im.proof["retained_rows_sha256"] {
		t.Fatal("after proof", err)
	}
	s.sessions[a].codes["workbuddy_model_switch_owner_unverified"] = true
	if _, err := buddyChanges(s, []string{a}); err == nil {
		t.Fatal("other owner's event would cascade")
	}
	before, _, err := buddyReadStore(root, nil)
	if err != nil || len(before.sessions) != 2 {
		t.Fatal("planning changed the original", err)
	}
}
