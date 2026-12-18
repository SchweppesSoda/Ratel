package native

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type desktopReview struct {
	root, binary, titles  string
	groups                [][]string
	roots, files, keepers []string
	adapters              map[string]JointAdapter
}

func seedDesktopReview(t *testing.T) desktopReview {
	t.Helper()
	root, binary, db := providerStore(t)
	var groups [][]string
	var roots, selected []string
	var titles strings.Builder
	add := func(project, parent, role string) string {
		id := fmt.Sprintf("00000000-1111-4444-8888-%012d", len(selected)+1)
		line := providerProjectThread(t, db, root, project, id, parent, role)
		if role == "spawn" {
			execProbeSQL(t, db, "INSERT INTO thread_spawn_edges(parent_thread_id,child_thread_id,status) VALUES(?,?,'open')", parent, id)
		} else {
			titles.WriteString(line)
		}
		selected = append(selected, id)
		return id
	}
	type tree struct{ spawned, guardians int }
	for _, project := range []struct {
		trees           []tree
		isolated, total int
	}{
		{[]tree{{4, 33}, {1, 6}, {1, 0}, {1, 0}, {1, 0}, {1, 0}, {1, 0}, {0, 0}, {0, 0}}, 5, 63},
		{nil, 4, 4},
		{[]tree{{2, 3}}, 0, 6},
	} {
		dir, start := t.TempDir(), len(selected)
		for _, family := range project.trees {
			begin := len(selected)
			parent := add(dir, "", "cli")
			roots = append(roots, parent)
			child := parent
			for range family.spawned {
				child = add(dir, parent, "spawn")
			}
			for range family.guardians {
				add(dir, child, "guardian")
			}
			groups = append(groups, slices.Clone(selected[begin:]))
		}
		for range project.isolated {
			groups = append(groups, []string{add(dir, "", "index-only")})
		}
		if len(selected)-start != project.total {
			t.Fatal("incorrect project population")
		}
	}
	execProbeSQL(t, db, "UPDATE threads SET creator_user_id='fixture', creator_account_id='owner'")
	var keepers []string
	for i := range 57 {
		id := fmt.Sprintf("10000000-1111-4444-8888-%012d", i+1)
		keepers = append(keepers, id)
		titles.WriteString(providerThread(t, db, root, id, "", "cli"))
	}
	if err := os.WriteFile(filepath.Join(root, aggregateName), []byte(titles.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	files := independentProfiles(t)
	desktopPair(t, root, keepers[0], roots...)
	protected := probeDB(t, filepath.Join(root, "sqlite", "state_5.sqlite"), "CREATE TABLE threads(id TEXT,rollout_path TEXT)")
	if err := protected.Close(); err != nil {
		t.Fatal(err)
	}
	owners, err := desktopCreators(root, selected)
	if err != nil || len(owners.scopes) != 73 {
		t.Fatal("creator coverage", err)
	}
	desktop, err := readDesktop(root)
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := desktop.checkBindings(root, selected, owners)
	if err != nil || bindings["reciprocal_pairs"] != 12 || bindings["catalog_threads_matched"] != 10 {
		t.Fatal(bindings, err)
	}
	adapters := map[string]JointAdapter{"native": {Plan: DesktopJointPlan, Front: DesktopJointFront}}
	return desktopReview{root: root, binary: binary, titles: titles.String(), groups: groups, roots: roots, files: files, keepers: keepers, adapters: adapters}
}

func (f desktopReview) plan(t *testing.T, ids []string) (doc, int) {
	t.Helper()
	o := options{"client": {"native"}, "engine": {"codex"}, "delete_action": {"plan"}, "record_id": ids, "codex_home": {f.root}, "codex_bin": {f.binary}}
	r, rc, ok := JointOperation([]string{"delete"}, o, f.adapters)
	if !ok {
		t.Fatal("missing Desktop dispatch")
	}
	return r.(doc), rc
}

// Generate an entire review from scratch. Every plan describes the same
// unmodified generation. None may be chained after an earlier write.
func TestDesktopProviderReviewedScope(t *testing.T) {
	f := seedDesktopReview(t)
	root, groups := f.root, f.groups
	before := preparedSnapshot(root)
	if len(before.ids()) != 130 || len(groups) != 19 || len(before.legacy) != 118 {
		t.Fatal("wrong inventory")
	}
	leaves, err := digestLeaves(before, true)
	if err != nil {
		t.Fatal(err)
	}
	var plans []doc
	extra, isolated := 0, 0
	for _, ids := range groups {
		r, code := f.plan(t, ids)
		if code != 0 || r["goal_status"] != "ready" {
			t.Fatal("qualified group", len(plans), code, r["blockers"])
		}
		p, n, err := readJoint(str(r["operation_id"]), "native", "", nil)
		if err != nil || p["plan_sha256"] != r["plan_sha256"] || !slices.Equal(n.members, ids) || len(n.proof.vacant) != 5 {
			t.Fatal("incorrect approval", err)
		}
		keep := maps.Clone(leaves)
		if len(ids) == 1 && !slices.Contains(f.roots, ids[0]) {
			if !before.missingGuardian(ids[0]) {
				t.Fatal("unverified singleton")
			}
			isolated++
		}
		for _, id := range ids {
			delete(keep, id)
		}
		if hash(keep) != n.scope["keeper_digest"] || n.proof.titleIndex["before"] != sha([]byte(f.titles)) {
			t.Fatal("unselected records or title image missing from approval")
		}
		if requests, ok := n.owner["thread_delete_requests"].([]any); ok {
			extra += len(requests) - 1
		}
		plans = append(plans, p)
	}
	if isolated != 9 || extra != 42 {
		t.Fatal("wrong Guardian coverage", isolated, extra)
	}
	addHistoricalSources(t, root, f.files, f.roots)
	for i, ids := range groups {
		previous := plans[i]
		value, rc, ok := JointOperation([]string{"operation", "status"}, options{"operation_id": {str(previous["operation_id"])}}, f.adapters)
		if !ok || rc == 0 || value.(doc)["plan_sha256"] != previous["plan_sha256"] || value.(doc)["mutation_started"] != false {
			t.Fatal("old approval still usable or missing", i)
		}
		r, code := f.plan(t, ids)
		cindyBlocked := false
		for _, block := range r["blockers"].([]doc) {
			if block["source_kind"] == "cindy" {
				cindyBlocked = true
			}
		}
		if cindyBlocked != (slices.Contains(ids, f.roots[0]) || slices.Contains(ids, f.roots[6])) {
			t.Fatal("Cindy route mismatch", i, cindyBlocked)
		}
		if code != 3 || r["goal_status"] != "blocked" || r["plan_sha256"] != nil || len(r["blockers"].([]doc)) < 2 || r["mutation_started"] != false || r["counts"].(doc)["batch_count"] != 0 ||
			r["request_evidence"].(doc)["record_ids_sha256"] != sha([]byte(strings.Join(ids, "\n"))) {
			t.Fatal("unbound refusal", i, code, r["blockers"])
		}
	}
	after := preparedSnapshot(root)
	current, err := digestLeaves(after, true)
	if err != nil || !maps.Equal(leaves, current) || after.legacyStamp != before.legacyStamp {
		t.Fatal("preflight affected native records or titles", err)
	}
	if _, err := desktopMatch(plans[0]["frontend"].(doc), "before"); err != nil {
		t.Fatal("preflight changed Desktop", err)
	}
}

// Exercise each newly reviewed generation against the signed provider.
// A failed request ends the rehearsal without retrying or advancing a peer.
func TestDesktopProviderSequentialReview(t *testing.T) {
	rehearseDesktopReview(t, 130, false)
}

func TestDesktopProviderLaterArrivals(t *testing.T) {
	rehearseDesktopReview(t, 133, false)
}

func TestDesktopProviderMixedHistory(t *testing.T) {
	rehearseDesktopReview(t, 133, true)
}

// Add a keeper in each selected project after approval. The old generation
// must become unusable without acquiring permission to delete the new rows.
func (f *desktopReview) addKeepers(t *testing.T) {
	t.Helper()
	plan, code := f.plan(t, f.groups[0])
	if code != 0 || plan["goal_status"] != "ready" {
		t.Fatal("initial plan", code)
	}
	db := probeDB(t, filepath.Join(f.root, "state_5.sqlite"), "")
	rows, err := db.Query("SELECT DISTINCT cwd FROM threads WHERE creator_user_id='fixture' ORDER BY cwd")
	if err != nil {
		t.Fatal(err)
	}
	var projects []string
	for rows.Next() {
		var cwd string
		if err := rows.Scan(&cwd); err != nil {
			t.Fatal(err)
		}
		projects = append(projects, cwd)
	}
	if err := rows.Err(); err != nil || len(projects) != 3 {
		t.Fatal("project scope", err)
	}
	for i, project := range projects {
		id := fmt.Sprintf("20000000-1111-4444-8888-%012d", i+1)
		f.keepers = append(f.keepers, id)
		f.titles += providerProjectThread(t, db, f.root, project, id, "", "cli")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, aggregateName), []byte(f.titles), 0600); err != nil {
		t.Fatal(err)
	}
	got, rc, ok := JointOperation([]string{"operation", "status"}, options{"operation_id": {str(plan["operation_id"])}}, f.adapters)
	r := got.(doc)
	if !ok || rc == 0 || r["goal_status"] == "ready" || r["modified"] != false || r["mutation_started"] != false || r["plan_sha256"] != plan["plan_sha256"] {
		t.Fatal("original approval survived unreviewed arrivals", rc)
	}
}

func rehearseDesktopReview(t *testing.T, total int, mixed bool) {
	t.Helper()
	f := seedDesktopReview(t)
	if mixed {
		mixedProfiles(t, f.files, f.groups[0])
	} else {
		projectHistory(t, filepath.Dir(f.files[1]), f.groups[0][0])
		workspaceIdentity(t, f.files[0])
		projectCatalogs(t, filepath.Dir(f.files[2]), f.groups[0][0])
		for _, file := range f.files[3:5] {
			reopenedStorage(t, filepath.Dir(file))
		}
	}
	var profiles []string
	for i, file := range f.files {
		root := filepath.Dir(file)
		if i != 2 {
			root = filepath.Dir(root)
		}
		profiles = append(profiles, root)
	}
	original, err := reviewedFiles(profiles)
	if err != nil {
		t.Fatal(err)
	}

	if mixed {
		if len(original) != 249 {
			t.Fatal("incomplete mixed history", len(original))
		}
		t.Log("independent files", len(original))
	} else if len(original) != 27 {
		t.Fatal("unexpected independent file count", len(original))
	}
	f.files = keys(original)
	if total == 133 {
		f.addKeepers(t)
	}
	before := preparedSnapshot(f.root)
	want, err := digestLeaves(before, true)
	if err != nil || len(want) != total || len(before.legacy) != total-12 || len(f.keepers) != total-73 {
		t.Fatal("incomplete starting inventory", err)
	}
	requests := 0
	approved := map[string]bool{}
	for i, ids := range f.groups {
		r, code := f.plan(t, ids)
		id := str(r["operation_id"])
		if code != 0 || r["goal_status"] != "ready" || id == "" || approved[id] {
			t.Fatal("missing fresh approval", i, code, r["blockers"])
		}
		p, n, err := readJoint(id, "native", "", nil)
		if err != nil || p["plan_sha256"] != r["plan_sha256"] || !slices.Equal(n.members, ids) || len(n.proof.vacant) != 5 {
			t.Fatal("approval changed", i, err)
		}
		var pinned []string
		for _, proof := range n.proof.vacant {
			pinned = append(pinned, keys(proof.(doc)["metadata_files"].(doc))...)
		}
		slices.Sort(pinned)
		if mixed {
			if !slices.Contains(pinned, filepath.Join(profiles[1], "userdata", "statev2.sqlite")) || !slices.Contains(pinned, filepath.Join(profiles[0], "config.json")) || len(pinned) >= len(original) {
				t.Fatal("missing recovery inputs or unrelated profile frozen")
			}
		} else if !slices.Equal(pinned, f.files) {
			t.Fatal("independent member missing from approval")
		}
		approved[id] = true
		calls, _, err := runDesktopProvider(t, p, n, pinned, "complete")
		if err != nil {
			t.Fatal("joint write", i, err)
		}
		requests += calls
		for _, key := range ids {
			if _, ok := want[key]; !ok {
				t.Fatal("repeated or undeclared target")
			}
			delete(want, key)
		}
		for _, verb := range []string{"verify", "status"} {
			value, rc, ok := JointOperation([]string{"operation", verb}, options{"operation_id": {id}}, f.adapters)
			result := value.(doc)
			if !ok || rc != 0 || result["goal_status"] != "complete" || result["plan_sha256"] != p["plan_sha256"] || result["modified"] != true || result["mutation_started"] != true {
				t.Fatal("unconfirmed operation", i, verb, rc, result["goal_status"], result["blockers"])
			}
			batches := result["batches"].([]doc)
			if len(batches) != 2 || batches[0]["status"] != "complete" || batches[1]["status"] != "complete" {
				t.Fatal("lost completed batch", i, batches)
			}
		}
		current, err := digestLeaves(preparedSnapshot(f.root), true)
		if err != nil || !maps.Equal(current, want) {
			t.Fatal("unapproved change to survivors", i, err)
		}
		if _, err = desktopMatch(p["frontend"].(doc), "after"); err != nil {
			t.Fatal("wrong Desktop image", i, err)
		}
		t.Logf("group %d, selected %d, provider calls %d, remaining %d", i+1, len(ids), calls, len(current))
	}
	after := preparedSnapshot(f.root)
	if final, e := reviewedFiles(profiles); e != nil || !same(original, final) {
		t.Fatal("independent profile was changed", e)
	}

	raw, _, err := after.observedTitleIndex()
	lines := strings.SplitAfter(f.titles, "\n")
	if err != nil || len(approved) != 19 || requests != 61 || !slices.Equal(after.ids(), f.keepers) ||
		len(after.legacy) != total-73 || string(raw) != strings.Join(lines[61:], "") {
		t.Fatal("incorrect final inventory or title bytes", len(approved), requests, err)
	}
}

func reviewedFiles(profiles []string) (doc, error) {
	all := doc{}
	for _, profile := range profiles {
		err := filepath.WalkDir(profile, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			info, _, err := fileImage(path, maxProfileDatabase)
			if err != nil {
				return err
			}
			all[path] = info
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return all, nil
}

func addHistoricalSources(t *testing.T, root string, files, ids []string) {
	t.Helper()
	cindy := filepath.Dir(files[2])
	const schema = "CREATE TABLE sessions(sdk_session_id TEXT,agent_kind TEXT,remote_host_id TEXT,agent_device_id TEXT); CREATE TABLE messages(role TEXT,content TEXT)"
	for i, name := range []string{"cindy.db", "cindy-one.db.bak.1", "cindy-two.db.bak.2", "cindy-two.db.bak.3"} {
		db := probeDB(t, filepath.Join(cindy, name), schema)
		execProbeSQL(t, db, "INSERT INTO sessions VALUES(?,'codex',NULL,NULL)", ids[i])
		if i == 0 {
			execProbeSQL(t, db, "INSERT INTO messages VALUES('agent_switch',?)", canonical(doc{"fromSdkSessionId": ids[4]}))
			execProbeSQL(t, db, "INSERT INTO messages VALUES('user',?)", ids[5])
		}
	}
	home := filepath.Join(cindy, "codex-home")
	path := filepath.Join(home, "sessions", "rollout-2026-12-12T01-02-03-"+ids[1]+".jsonl")
	put(t, path, doc{"opaque": "independent fixture"})
	catalog := probeDB(t, filepath.Join(home, "state_5.sqlite"), "CREATE TABLE threads(id TEXT,rollout_path TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)")
	execProbeSQL(t, catalog, "INSERT INTO threads VALUES(?,?)", ids[1], path)
	locations := filepath.Join(cindy, "codex-accounts", sha([]byte("one")), "thread-index", "locations")
	put(t, filepath.Join(locations, ids[1]+".json"), doc{"threadId": ids[1], "path": path, "sqliteHome": home})
	put(t, filepath.Join(locations, ids[6]+".json"), doc{"threadId": ids[6], "path": filepath.Join(home, "sessions", "missing.jsonl"), "sqliteHome": root})
	t3 := probeDB(t, filepath.Join(filepath.Dir(files[1]), "statev2.sqlite"), "CREATE TABLE orchestration_v2_projection_provider_threads(payload_json TEXT); CREATE TABLE provider_session_runtime(resume_cursor_json TEXT); CREATE TABLE orchestration_v2_events(payload_json TEXT)")
	execProbeSQL(t, t3, "INSERT INTO provider_session_runtime VALUES(?)", canonical(doc{"threadId": ids[7]}))
	put(t, filepath.Join(filepath.Dir(filepath.Dir(files[0])), "agent-requests", "pending.json"), doc{"unknown": true})
	for _, file := range files[3:] {
		put(t, filepath.Join(filepath.Dir(file), "000004.log"), doc{"unknown": true})
	}
	t.Setenv("LARJ_NODE", "")
	var targets []doc
	for _, id := range ids {
		targets = append(targets, doc{"native_thread_id": id})
	}
	report := inspectProtection(nil, targets, root)
	found := map[string]doc{}
	for _, source := range report["sources"].([]doc) {
		found[str(source["domain"])] = source
	}
	c := found["cindy_sdk_switches_and_locations"]
	counts, _ := c["counts"].(map[string]int)
	if len(found) != 5 || report["authorizes_delete"] != false || counts["backup_databases"] != 3 || counts["split_locations"] != 1 ||
		!same(c["matched_ids"], []string{ids[0], ids[1], ids[2], ids[3], ids[4], ids[6]}) || !same(found["t3_provider_metadata"]["matched_ids"], []string{ids[7]}) {
		t.Fatal("lost provenance or interpreted ordinary text as a restoration reference", c, found["t3_provider_metadata"])
	}
}
