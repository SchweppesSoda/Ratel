package native

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

const otherThread = "2acefe7c-9c69-4a1e-a67a-fc1de1bd34bc"

func probeDB(t *testing.T, path, schema string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	execProbeSQL(t, db, "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; "+schema)
	return db
}
func execProbeSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestInspectIndependentSourcesNeverApproves(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	t.Setenv("LARJ_NODE", "")
	home, roaming := os.Getenv("USERPROFILE"), os.Getenv("APPDATA")
	t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
	t.Setenv("T3CODE_HOME", filepath.Join(home, ".t3"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	for _, dir := range []string{filepath.Join(home, ".paseo", "agents"), filepath.Join(roaming, "Paseo", "IndexedDB"), filepath.Join(roaming, "t3code-v2", "IndexedDB")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Keep these profiles populated. A sole empty storage directory can
	// now be leased by a Desktop plan.
	for _, profile := range []string{filepath.Join(home, ".paseo"), filepath.Join(roaming, "Paseo"), filepath.Join(roaming, "t3code-v2")} {
		put(t, filepath.Join(profile, "unknown.json"), doc{"opaque": true})
	}
	t3 := probeDB(t, filepath.Join(home, ".t3", "userdata", "statev2.sqlite"), `
 CREATE TABLE orchestration_v2_projection_provider_threads(payload_json TEXT);
 CREATE TABLE provider_session_runtime(resume_cursor_json TEXT);
 CREATE TABLE orchestration_v2_events(payload_json TEXT);`)
	cindy := filepath.Join(roaming, "CindyGlobal")
	const schema = "CREATE TABLE sessions(sdk_session_id TEXT); CREATE TABLE messages(role TEXT,content TEXT);"
	db := probeDB(t, filepath.Join(cindy, "cindy.db"), schema)
	backup := probeDB(t, filepath.Join(cindy, "cindy.db.bak.20260101"), schema)
	execProbeSQL(t, db, "INSERT INTO sessions VALUES(?)", otherThread)
	execProbeSQL(t, db, "INSERT INTO messages VALUES('user',?)", "private-test-message "+id)
	execProbeSQL(t, t3, "INSERT INTO orchestration_v2_events VALUES(?)", canonical(doc{"note": id}))
	opts := options{"client": {"native"}, "engine": {"codex"}, "codex_home": {root}, "record_id": {id}}
	read := func() doc {
		t.Helper()
		got, rc := Run([]string{"records"}, opts)
		if rc != 0 {
			t.Fatal(rc, got)
		}
		return got.(doc)
	}
	before := read()
	if _, ok := before["frontend_protection"]; ok {
		t.Fatal("opt-in evidence on ordinary inventory")
	}
	opts["inspect_clients"] = []string{"true"}
	inspect := func() map[string]doc {
		t.Helper()
		got := read()
		if got["snapshot_id"] != before["snapshot_id"] || !same(got["targets"], before["targets"]) {
			t.Fatal("inventory changed")
		}
		report := got["frontend_protection"].(doc)
		if report["status"] != "blocked" || report["authorizes_delete"] != false || report["writer_exclusion"] != false || report["client_closure_proven"] != false || report["selected_count"] != 1 {
			t.Fatal(report)
		}
		if s := canonical(report); strings.Contains(s, otherThread) || strings.Contains(s, "private-test-message") {
			t.Fatal("unselected evidence escaped")
		}
		found := map[string]doc{}
		for _, source := range report["sources"].([]doc) {
			if source["blocks_delete"] != true {
				t.Fatal(source)
			}
			found[str(source["domain"])] = source
		}
		if len(found) != 5 {
			t.Fatal(report)
		}
		return found
	}
	first := inspect()
	for _, domain := range []string{"paseo_registry_and_creations", "paseo_app_0_indexeddb_keys", "t3code_app_0_indexeddb_keys"} {
		source := first[domain]
		counts, _ := source["counts"].(map[string]int)
		if counts == nil {
			counts, _ = source["incomplete_counts"].(map[string]int)
		}
		if counts["root_unclassified"] != 1 || strings.Contains(canonical(source), "unknown.json") {
			t.Fatal("private name leaked or lost", domain, counts)
		}
	}
	cindyMembers := func(observation map[string]doc) map[string]string {
		t.Helper()
		stamps, ok := observation["cindy_sdk_switches_and_locations"]["member_fingerprints"].(map[string]string)
		if !ok || len(stamps["wal"]) != 64 || len(stamps["shm"]) != 64 || len(stamps["database"]) != 64 || len(stamps["root"]) != 64 {
			t.Fatal("missing physical member groups")
		}
		return stamps
	}
	original := cindyMembers(first)
	t3Members := func(observation map[string]doc) map[string]string {
		t.Helper()
		s := observation["t3_provider_metadata"]["member_fingerprints"].(map[string]string)
		if len(s["sqlite_wal"]) != 64 || len(s["sqlite_database"]) != 64 {
			t.Fatal("missing nested SQLite evidence")
		}
		return s
	}
	prior := t3Members(first)
	execProbeSQL(t, t3, "UPDATE orchestration_v2_events SET payload_json='{}'")
	next := t3Members(inspect())
	if prior["sqlite_wal"] == next["sqlite_wal"] || prior["sqlite_database"] != next["sqlite_database"] {
		t.Fatal("nested WAL write lost or attributed to the wrong member")
	}
	// The same number of sessions and the same folder can conceal activity.
	execProbeSQL(t, db, "UPDATE sessions SET sdk_session_id=NULL")
	updated := cindyMembers(inspect())
	if updated["wal"] == original["wal"] || updated["database"] != original["database"] {
		t.Fatal("WAL activity was not isolated from the main database")
	}
	for _, domain := range []string{"paseo_registry_and_creations", "t3_provider_metadata", "cindy_sdk_switches_and_locations"} {
		source := first[domain]
		if source["coverage"] != "partial" || source["reference_status"] != "no_match_in_checked_fields" {
			t.Fatal(source)
		}
	}
	for _, name := range []string{"paseo_app_0", "t3code_app_0"} {
		source := first[name+"_indexeddb_keys"]
		if source["coverage"] != "unavailable" || source["reference_status"] != "unknown" || source["inspection_issue"] != "explicit_LARJ_NODE_required" {
			t.Fatal(source)
		}
	}
	blocked := func() {
		t.Helper()
		_, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil})
		var obstacles frontendObstacles
		if !errors.As(err, &obstacles) || len(obstacles) != 5 {
			t.Fatalf("five sources must remain protected, got %v", err)
		}
	}
	blocked()
	// A new reference can arrive in the WAL between two inspections. Each
	// projection must see it while the connection remains open.
	execProbeSQL(t, t3, "INSERT INTO orchestration_v2_events VALUES(?)", canonical(doc{"nested": doc{"nativeThreadRef": doc{"nativeId": id}}}))
	execProbeSQL(t, db, "INSERT INTO messages VALUES('agent_switch',?)", canonical(doc{"fromSdkSessionId": strings.ToUpper(id)}))
	checkHits := func() {
		t.Helper()
		sources := inspect()
		for _, name := range []string{"t3_provider_metadata", "cindy_sdk_switches_and_locations"} {
			s := sources[name]
			if s["coverage"] != "partial" || s["reference_status"] != "candidate_found" || !same(s["matched_ids"], []string{id}) {
				t.Fatal(s)
			}
		}
	}
	checkHits()
	execProbeSQL(t, t3, "DELETE FROM orchestration_v2_events")
	execProbeSQL(t, t3, "INSERT INTO provider_session_runtime VALUES(?)", canonical(doc{"threadId": id}))
	execProbeSQL(t, db, "DELETE FROM messages WHERE role='agent_switch'")
	execProbeSQL(t, backup, "INSERT INTO sessions VALUES(?)", id)
	checkHits()
	if !same(inspect()["cindy_sdk_switches_and_locations"]["matched_fields"], doc{id: []string{"backup_sessions"}}) {
		t.Fatal("lost backup provenance")
	}
	execProbeSQL(t, backup, "DELETE FROM sessions")
	execProbeSQL(t, t3, "DELETE FROM provider_session_runtime")
	execProbeSQL(t, t3, "INSERT INTO orchestration_v2_projection_provider_threads VALUES(?)", canonical(doc{"nativeThreadRef": doc{"nativeId": id}}))
	location := filepath.Join(cindy, "codex-accounts", strings.Repeat("a", 64), "thread-index", "locations", id+".json")
	otherHome := t.TempDir()
	put(t, location, doc{"threadId": id, "path": filepath.Join(otherHome, "sessions", "file.jsonl"), "sqliteHome": otherHome})
	outside := inspect()["cindy_sdk_switches_and_locations"]
	if outside["reference_status"] != "candidate_found" || outside["counts"].(map[string]int)["locations_outside_selected_home"] != 1 || !same(outside["matched_fields"], doc{id: []string{"location_id"}}) {
		t.Fatal(outside)
	}
	put(t, location, doc{"threadId": id, "path": filepath.Join(otherHome, "sessions", "file.jsonl"), "sqliteHome": root})
	checkHits()
	put(t, location+".lock", doc{})
	execProbeSQL(t, t3, "INSERT INTO orchestration_v2_events VALUES('invalid')")
	incomplete := inspect()
	for _, name := range []string{"t3_provider_metadata", "cindy_sdk_switches_and_locations"} {
		s := incomplete[name]
		if s["coverage"] != "unavailable" || s["inspection_issue"] == nil || s["reference_status"] == "no_match_in_checked_fields" {
			t.Fatal(s)
		}
	}
	blocked()
}

func TestInspectPaseoCreationPair(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".paseo", "creations")
	if err := os.MkdirAll(filepath.Join(root, ".paseo", "agents"), 0700); err != nil {
		t.Fatal(err)
	}
	snapshot := doc{"kind": "agent", "phase": "completed", "agentId": "a", "idempotencyKey": "k", "agent": doc{"id": "a", "persistence": doc{"sessionId": otherThread}}}
	digest := hash([]string{"agent", "k"})
	receipt := filepath.Join(dir, digest+".json")
	put(t, receipt, doc{"snapshot": snapshot, "inFlight": nil})
	probe := func() doc {
		p := referenceProbe{selected: map[string]bool{otherThread: true}, hits: map[string]map[string]bool{}, counts: map[string]int{}}
		d := doc{"coverage": "unavailable"}
		sources, err := records.DiscoverFrontendSources(nil, root, "", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, source := range sources {
			if source.Path == filepath.Dir(dir) {
				p.inspect(source, d)
				return d
			}
		}
		t.Fatal("missing Paseo source")
		return d
	}
	if d := probe(); d["coverage"] != "unavailable" {
		t.Fatal(d)
	}
	claim := filepath.Join(dir, hash([]string{"agent", "a"})+".claim")
	if err := os.WriteFile(claim, []byte(digest), 0600); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, ".paseo", "agent-requests", "pending.json"), doc{"private": "request-text"})
	if d := probe(); d["reference_status"] != "candidate_found" || d["coverage"] != "partial" || !same(d["matched_ids"], []string{otherThread}) || d["counts"].(map[string]int)["agent_requests_entries"] != 1 || strings.Contains(canonical(d), "request-text") {
		t.Fatal(d)
	}
	put(t, receipt, doc{"snapshot": snapshot, "inFlight": doc{"pending": true}})
	if d := probe(); d["coverage"] != "unavailable" {
		t.Fatal(d)
	}
	if err := os.WriteFile(receipt, []byte(`{"snapshot":{},"snapshot":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if d := probe(); d["reference_status"] != "unknown" {
		t.Fatal(d)
	}
	t.Setenv("T3CODE_HOME", filepath.Dir(dir))
	if d := probe(); d["inspection_issue"] != "conflicting_source_roots" {
		t.Fatal(d)
	}
}

func TestInspectAdditionalMetadata(t *testing.T) {
	root := isolatedOperationHome(t)
	probe := func() referenceProbe {
		return referenceProbe{selected: map[string]bool{otherThread: true}, hits: map[string]map[string]bool{}, counts: map[string]int{}}
	}
	db := probeDB(t, filepath.Join(root, "userdata", "statev2.sqlite"), `
	CREATE TABLE orchestration_v2_projection_provider_threads(payload_json TEXT);
	CREATE TABLE orchestration_v2_projection_run_attempts(payload_json TEXT);
	CREATE TABLE orchestration_v2_projection_messages(payload_json TEXT);
	CREATE TABLE provider_session_runtime(resume_cursor_json TEXT,runtime_payload_json TEXT);
	CREATE TABLE orchestration_events(payload_json TEXT);
	CREATE TABLE orchestration_v2_events(payload_json TEXT);
	CREATE TABLE restored(native_thread_id TEXT);
	CREATE VIEW untrusted AS SELECT '2acefe7c-9c69-4a1e-a67a-fc1de1bd34bc' AS sdk_session_id;`)
	ref := doc{"nativeThreadId": otherThread}
	execProbeSQL(t, db, "INSERT INTO orchestration_v2_events VALUES(?)", canonical(doc{"input": ref, "output": []doc{ref}, "messages": []doc{ref}, "content": ref, "body": ref, "message": ref, "description": ref, "draft": ref, "title": ref}))
	execProbeSQL(t, db, "INSERT INTO orchestration_v2_projection_messages VALUES(?)", canonical(ref))
	p := probe()
	if err := p.t3(root); err != nil || len(p.hits) != 0 || p.counts["history_tables"] != 3 {
		t.Fatal(err, p)
	}
	for _, tc := range []struct{ table, value, count string }{
		{"orchestration_events", canonical(ref), "projection_references"},
		{"orchestration_v2_projection_run_attempts", canonical(doc{"nested": ref}), "projection_references"},
		{"restored", otherThread, "t3_additional_handles"},
	} {
		execProbeSQL(t, db, "INSERT INTO "+tc.table+" VALUES(?)", tc.value)
		p = probe()
		if err := p.t3(root); err != nil || p.hits[otherThread] == nil || p.counts[tc.count] != 1 {
			t.Fatal(tc.table, err, p)
		}
		execProbeSQL(t, db, "DELETE FROM "+tc.table)
	}
	execProbeSQL(t, db, "INSERT INTO provider_session_runtime VALUES('{}',?)", canonical(doc{"importedTranscripts": []doc{{"providerSessionId": otherThread}}}))
	p = probe()
	if err := p.t3(root); err != nil || p.hits[otherThread] == nil || p.counts["import_references"] != 1 {
		t.Fatal(err, p)
	}
	execProbeSQL(t, db, `CREATE TABLE "unknown-name"(sdk_session_id TEXT)`)
	if err := p.t3(root); err == nil {
		t.Fatal("unexpected identifier accepted")
	}
}

func TestPaseoDaemonAndWorkspaceAgent(t *testing.T) {
	root := isolatedOperationHome(t)
	if err := os.MkdirAll(filepath.Join(root, "agents"), 0700); err != nil {
		t.Fatal(err)
	}
	probe := func() (referenceProbe, error) {
		p := referenceProbe{selected: map[string]bool{desktopA: true, desktopB: true}, hits: map[string]map[string]bool{}, counts: map[string]int{}}
		err := p.paseo(root)
		return p, err
	}
	db := probeDB(t, filepath.Join(root, "paseo.db"), `
	CREATE TABLE schema_versions(module TEXT PRIMARY KEY,version INTEGER,min_reader_version INTEGER);
	INSERT INTO schema_versions VALUES ('timeline',2,2),('agent_message_queues',1,1);
	CREATE TABLE timeline_scopes(agent_id TEXT,subagent_id TEXT,provider_switch TEXT);
	CREATE TABLE timeline_rows(row TEXT);
	CREATE TABLE timeline_text(text_json TEXT);
	CREATE TABLE timeline_source_ranges(scope_id INTEGER);
	CREATE TABLE timeline_retirements(scope_id INTEGER);
	CREATE TABLE timeline_retired_keys(scope_id INTEGER);
	CREATE TABLE agent_message_queue_recipients(recipient_id TEXT);
	CREATE TABLE agent_message_queue_items(provider_switch_json TEXT,text_json TEXT);`)
	execProbeSQL(t, db, "INSERT INTO timeline_text VALUES(?)", canonical(doc{"sessionId": desktopB}))
	execProbeSQL(t, db, "INSERT INTO timeline_scopes VALUES('agent',NULL,?)", canonical(doc{"nativeHandle": desktopA}))
	execProbeSQL(t, db, "INSERT INTO agent_message_queue_items VALUES(?,?)", canonical(doc{"threadId": desktopA}), desktopB)
	p, err := probe()
	if err != nil || p.counts["timeline_text"] != 1 || len(p.hits) != 1 || !p.hits[desktopA]["timeline_switch_handles"] || !p.hits[desktopA]["queue_switch_handles"] {
		t.Fatal(err, p)
	}
	dir := filepath.Join(root, "creations")
	name := hash([]string{"workspace", "key"})
	snap := doc{"kind": "workspace", "phase": "completed", "idempotencyKey": "key", "workspaceId": "w", "agentId": "a", "agent": doc{"id": "a", "persistence": doc{"sessionId": desktopB}}}
	put(t, filepath.Join(dir, name+".json"), doc{"inFlight": nil, "snapshot": snap})
	for _, pair := range [][]string{{"workspace", "w"}, {"agent", "a"}} {
		if err = os.WriteFile(filepath.Join(dir, hash(pair)+".claim"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if pair[0] == "workspace" {
			if _, err = probe(); err == nil {
				t.Fatal("missing agent claim")
			}
		}
	}
	p, err = probe()
	if err != nil || p.counts["claims"] != 2 || p.counts["creations"] != 1 || !p.hits[desktopB]["creation_receipt"] {
		t.Fatal(err, p)
	}
	execProbeSQL(t, db, "UPDATE schema_versions SET min_reader_version=3 WHERE module='timeline'")
	if _, err = probe(); err == nil {
		t.Fatal("unknown recovery schema accepted")
	}
}

func TestCindyReplacedHomeIsNotTheOriginalOwner(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "codex-home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	selected, err := hostfs.DirectoryIdentity(home)
	if err != nil {
		t.Fatal(err)
	}
	p := referenceProbe{nativeHome: selected, selected: map[string]bool{otherThread: true}, hits: map[string]map[string]bool{}, counts: map[string]int{}}
	path := filepath.Join(home, "sessions", "rollout-2026-12-12T01-02-03-"+otherThread+".jsonl")
	if err = os.Rename(home, filepath.Join(root, "prior")); err != nil {
		t.Fatal(err)
	}
	put(t, path, doc{"opaque": "fixture"})
	state := probeDB(t, filepath.Join(home, "state_5.sqlite"), "CREATE TABLE threads(id TEXT, rollout_path TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)")
	execProbeSQL(t, state, "INSERT INTO threads VALUES(?,?)", otherThread, path)
	entry := doc{"path": path, "sqliteHome": home}
	location := p.locationHomes(entry)
	if p.counts["locations_touching_selected_home"] != 0 || p.counts["locations_outside_selected_home"] != 1 {
		t.Fatal("same spelling attributed the new store to the old owner", p.counts)
	}
	key := cindyThread{"fixture", otherThread}
	h := cindyHistory{locations: map[cindyThread]cindyLocation{key: location}, sessions: []cindySession{{thread: key}}}
	if err = h.reconcile(root, &p); err != nil || p.counts["session_catalog_matches"] != 1 || !p.hits[otherThread]["dedicated_thread"] {
		t.Fatal("a separate catalog still needs the matching ID reported", err, p.counts)
	}
}

func TestInspectCindySplitLocations(t *testing.T) {
	selected := t.TempDir()
	different := t.TempDir()
	home, err := hostfs.DirectoryIdentity(selected)
	if err != nil {
		t.Fatal(err)
	}
	p := referenceProbe{nativeHome: home, counts: map[string]int{}}
	for _, pair := range [][2]string{{selected, different}, {different, selected}, {different, different}, {different, filepath.Join(selected, "missing")}} {
		p.locationHomes(doc{"path": filepath.Join(pair[0], "archived_sessions", "file.jsonl"), "sqliteHome": pair[1]})
	}
	if p.counts["split_locations"] != 2 || p.counts["locations_touching_selected_home"] != 2 || p.counts["locations_outside_selected_home"] != 1 || p.counts["unverified_locations"] != 1 {
		t.Fatal(p.counts)
	}
}

func TestCindyHistoricalLocationJoin(t *testing.T) {
	root := isolatedOperationHome(t)
	native := filepath.Join(root, "codex-home")
	selected, err := hostfs.DirectoryIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	probe := func() referenceProbe {
		t.Helper()
		p := referenceProbe{selected: map[string]bool{desktopA: true}, nativeHome: selected, counts: map[string]int{}, hits: map[string]map[string]bool{}}
		if err := p.cindy(root); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const schema = "CREATE TABLE sessions(sdk_session_id TEXT, agent_kind TEXT, remote_host_id TEXT, agent_device_id TEXT); CREATE TABLE messages(role TEXT, content TEXT)"
	for _, name := range []string{"cindy-first.db", "cindy-first.db.bak.1", "cindy-second.db.bak.1"} {
		db := probeDB(t, filepath.Join(root, name), schema)
		execProbeSQL(t, db, "INSERT INTO sessions VALUES(?,'codex',NULL,NULL)", otherThread)
		execProbeSQL(t, db, "INSERT INTO sessions VALUES(?,'codex','private-host',NULL)", desktopB)
	}
	path := filepath.Join(native, "sessions", "rollout-2026-12-12T01-02-03-"+otherThread+".jsonl")
	put(t, path, doc{"opaque": "never parse the payload"})
	location := filepath.Join(root, "codex-accounts", sha([]byte("first")), "thread-index", "locations", otherThread+".json")
	put(t, location, doc{"threadId": otherThread, "sqliteHome": native, "path": path})
	state := probeDB(t, filepath.Join(native, "state_5.sqlite"), "CREATE TABLE threads(id TEXT, rollout_path TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)")
	execProbeSQL(t, state, "INSERT INTO threads VALUES(?,?)", otherThread, path)
	p := probe()
	if p.counts["owner_location_matches"] != 1 || p.counts["backup_owner_location_matches"] != 1 ||
		p.counts["backup_location_unmapped"] != 1 || p.counts["device_or_remote_sessions"] != 1 ||
		p.counts["dedicated_catalog_matches"] != 1 || len(p.hits) != 0 {
		t.Fatal(p.counts)
	}
	execProbeSQL(t, state, "INSERT INTO thread_spawn_edges VALUES(?,?)", desktopA, otherThread)
	p = probe()
	if !p.hits[desktopA]["dedicated_spawn_parent"] {
		t.Fatal("missed historical edge")
	}
	put(t, location, doc{"threadId": otherThread, "sqliteHome": t.TempDir(), "path": path})
	if p = probe(); p.counts["dedicated_catalog_matches"] != 0 || p.counts["split_locations"] != 1 {
		t.Fatal(p.counts)
	}
	put(t, location, doc{"threadId": otherThread, "sqliteHome": native, "path": path})
	if err = os.Link(path, filepath.Join(native, "alias")); err != nil {
		t.Fatal(err)
	}
	if p = probe(); p.counts["dedicated_catalog_matches"] != 0 || p.counts["dedicated_locator_unverified"] != 1 {
		t.Fatal(p.counts)
	}
}

func TestInspectExternalBlobTree(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "1", "00")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	empty, err := inspectBlobs(root)
	if err != nil || empty.files != 0 || empty.top != 1 {
		t.Fatal(err, empty)
	}
	path := filepath.Join(dir, "1")
	put(t, path, doc{"text": "opaque"})
	first, err := inspectBlobs(root)
	if err != nil || first.files != 1 || same(first, empty) {
		t.Fatal(err, first)
	}
	outside := filepath.Join(t.TempDir(), "saved")
	if err = os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	put(t, path, doc{"text": "opaque"})
	next, err := inspectBlobs(root)
	if err != nil || same(first, next) {
		t.Fatal("replacement missed", err)
	}
	if err = os.Link(outside, filepath.Join(dir, "2")); err != nil {
		t.Fatal(err)
	}
	if _, err = inspectBlobs(root); err == nil {
		t.Fatal("hard-linked object accepted")
	}
}

func TestReferenceAmbiguity(t *testing.T) {
	root := isolatedOperationHome(t)
	probe := func() referenceProbe {
		return referenceProbe{selected: map[string]bool{otherThread: true}, hits: map[string]map[string]bool{}, counts: map[string]int{}}
	}
	const schema = "CREATE TABLE sessions(sdk_session_id TEXT); CREATE TABLE messages(role TEXT,content TEXT);"
	db := probeDB(t, filepath.Join(root, "cindy.db"), schema)
	backup := probeDB(t, filepath.Join(root, "CINDY.db.BAK.x"), schema)
	execProbeSQL(t, backup, "INSERT INTO sessions VALUES(?)", otherThread)
	p := probe()
	if err := p.cindy(root); err != nil || p.hits[otherThread] == nil {
		t.Error("mixed case backup", err, p)
	}
	execProbeSQL(t, backup, "DELETE FROM sessions")
	execProbeSQL(t, db, "INSERT INTO messages VALUES('agent_switch',?)", `{"fromSdkSessionId":"old","fromSdkSessionId":"`+otherThread+`"}`)
	p = probe()
	if p.cindy(root) == nil {
		t.Error("duplicate switch field")
	}
	execProbeSQL(t, db, "DELETE FROM messages")
	put(t, filepath.Join(root, "cindy.db.bak.lost-wal"), doc{})
	p = probe()
	if p.cindy(root) == nil {
		t.Error("orphan backup WAL")
	}
	t3 := probeDB(t, filepath.Join(root, "userdata", "statev2.sqlite"), `
 CREATE TABLE orchestration_v2_projection_provider_threads(payload_json TEXT);
 CREATE TABLE provider_session_runtime(resume_cursor_json TEXT,runtime_payload_json TEXT);
 CREATE TABLE orchestration_v2_events(payload_json TEXT);`)
	for _, pair := range [][2]string{
		{`{"threadId":"old","threadId":"` + otherThread + `"}`, "{}"},
		{"{}", `{"nativeThreadRef":{"nativeId":"old","nativeId":"` + otherThread + `"}}`},
		{"{}", `{"nativeThreadId":["` + otherThread + `"]}`},
		{"{}", `{"nativeThreadRef":{"id":"` + otherThread + `"}}`},
	} {
		execProbeSQL(t, t3, "INSERT INTO provider_session_runtime VALUES(?,?)", pair[0], pair[1])
		p = probe()
		if p.t3(root) == nil {
			t.Error("ambiguous runtime accepted", pair)
		}
		execProbeSQL(t, t3, "DELETE FROM provider_session_runtime")
	}
	execProbeSQL(t, t3, "INSERT INTO orchestration_v2_events VALUES(?)", canonical(doc{"toolCalls": []doc{{"input": doc{"nativeHandle": doc{"id": otherThread}}}}}))
	p = probe()
	if err := p.t3(root); err != nil || p.hits[otherThread] == nil {
		t.Error("structured tool reference", err, p)
	}
}

func TestProfileMemberReplacementAndQuota(t *testing.T) {
	root := isolatedOperationHome(t)
	dir := filepath.Join(root, "WebStorage")
	path := filepath.Join(dir, "QuotaManager")
	db := probeDB(t, path, "CREATE TABLE buckets(id INTEGER); INSERT INTO buckets VALUES(1)")
	entries, err := names(dir, 32)
	if err != nil {
		t.Fatal(err)
	}
	p := referenceProbe{counts: map[string]int{}}
	if err = p.quota(dir, entries); err != nil || p.counts["quota_buckets"] != 1 {
		t.Fatal(err, p.counts)
	}
	db.Close()
	put(t, filepath.Join(dir, "pending"), doc{})
	entries, err = names(dir, 32)
	if err != nil || p.quota(dir, entries) == nil {
		t.Fatal("unrecognized namespace accepted")
	}
	before, err := profileMembers(dir, entries)
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(dir, "pending")
	if err := os.Rename(pending, filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	put(t, pending, doc{})
	after, err := profileMembers(dir, entries)
	if err != nil || before[pending].Inode == after[pending].Inode {
		t.Fatal("same-name replacement missed", err)
	}
	if err = os.Link(pending, filepath.Join(root, "other")); err != nil {
		t.Fatal(err)
	}
	if _, err = profileMembers(dir, entries); err == nil {
		t.Fatal("file alias accepted")
	}
}

func TestT3BackupRecovery(t *testing.T) {
	root := isolatedOperationHome(t)
	dir := filepath.Join(root, "userdata")
	const schema = `CREATE TABLE orchestration_v2_projection_provider_threads(payload_json TEXT);
 CREATE TABLE provider_session_runtime(resume_cursor_json TEXT,runtime_payload_json TEXT);
 CREATE TABLE orchestration_v2_events(payload_json TEXT);`
	probeDB(t, filepath.Join(dir, "statev2.sqlite"), schema)
	backup := probeDB(t, filepath.Join(dir, "STATEV2.sqlite.BAK.1"), schema)
	execProbeSQL(t, backup, "INSERT INTO provider_session_runtime VALUES(?,?)", "{}", canonical(doc{"importedTranscripts": []doc{{"providerSessionId": otherThread}}}))
	p := referenceProbe{counts: map[string]int{}, selected: map[string]bool{otherThread: true}, hits: map[string]map[string]bool{}}
	if err := p.t3(root); err != nil || p.hits[otherThread] == nil || p.counts["backup_databases"] != 1 {
		t.Fatal(err, p)
	}
	put(t, filepath.Join(dir, "snapshots", "unknown"), doc{})
	if p.t3(root) == nil {
		t.Fatal("unrecognized recovery entry accepted")
	}
}

func TestT3RestoreScopeCountsTransfersAndImportPaths(t *testing.T) {
	root := isolatedOperationHome(t)
	db := probeDB(t, filepath.Join(root, "userdata", "statev2.sqlite"), `
	CREATE TABLE orchestration_v2_projection_provider_threads(payload_json TEXT);
	CREATE TABLE orchestration_v2_projection_context_transfers(payload_json TEXT);
	CREATE TABLE orchestration_events(aggregate_kind TEXT,stream_id TEXT,payload_json TEXT);
	CREATE TABLE orchestration_v2_projection_messages(payload_json TEXT);
	CREATE TABLE provider_session_runtime(resume_cursor_json TEXT,runtime_payload_json TEXT);
	CREATE TABLE orchestration_v2_events(payload_json TEXT);`)
	ref := doc{"providerThreadRef": doc{"nativeId": desktopA}}
	execProbeSQL(t, db, "INSERT INTO orchestration_events VALUES('thread',?,'{}'),('project',?,'{}')", desktopB, otherThread)
	execProbeSQL(t, db, "INSERT INTO orchestration_v2_projection_context_transfers VALUES(?)", canonical(doc{"sourcePoint": ref}))
	execProbeSQL(t, db, "INSERT INTO orchestration_v2_projection_messages VALUES(?)", canonical(doc{"nativeThreadId": otherThread}))
	file := filepath.Join(root, "sessions", "rollout-2026-12-01T00-00-00-"+desktopB+".jsonl")
	execProbeSQL(t, db, "INSERT INTO provider_session_runtime VALUES('{}',?)", canonical(doc{"importedTranscripts": []doc{{"filePath": file}}}))
	p := referenceProbe{selected: map[string]bool{desktopA: true, desktopB: true, otherThread: true}, counts: map[string]int{}, hits: map[string]map[string]bool{}}
	if err := p.t3(root); err != nil || !p.hits[desktopA]["projection_references"] || !p.hits[desktopB]["import_paths"] ||
		!p.hits[desktopB]["legacy_thread_stream"] || p.counts["legacy_project_events"] != 1 || p.hits[otherThread] != nil || p.counts["restore_rows"] != 5 || p.counts["restore_tables"] != 6 || p.counts["unrecognized_ddl"] != 1 {
		t.Fatal(err, p)
	}
}
