package cindyrecords

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// A migration can leave a one-page empty SQLite stub. Any data-bearing
// backup or independent recovery directory needs its own approval.
func cindyRecovery(n namespace, include bool) (doc, error) {
	files := doc{}
	var total int64
	entries, e := os.ReadDir(n.root)
	if e != nil {
		return nil, e
	}
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, ".larj-cindy-") || strings.HasPrefix(lower, ".ratel-cindy-") || strings.Contains(lower, "backup") || strings.Contains(lower, ".bak") {
			path := filepath.Join(n.root, name)
			if !strings.HasPrefix(name, filepath.Base(n.db)+".bak.") {
				return nil, bad("cindy_joint_unqualified_recovery_source")
			}
			id, e := cindyID(path, "file")
			if e != nil {
				return nil, e
			}
			info, e := entry.Info()
			if e != nil {
				return nil, bad("cindy_joint_unqualified_migration_backup")
			}
			if include && info.Size() > 4096 {
				const format = "2006-01-02T15-04-05.000Z"
				stamp := strings.TrimPrefix(name, filepath.Base(n.db)+".bak.")
				if len(stamp) != len(format) || stamp[19] != '-' || info.Size() > 128<<20 || len(files) >= 16 {
					return nil, bad("cindy_joint_unqualified_migration_backup")
				}
				stamp = stamp[:19] + "." + stamp[20:]
				t, err := time.Parse(format, stamp)
				total += info.Size()
				if err != nil || t.Format(format) != stamp || total > 256<<20 {
					return nil, bad("cindy_joint_unqualified_migration_backup")
				}
				raw, err := hostfs.ReadMetadata(path, info, 128<<20)
				if err != nil || len(raw) < 16 || string(raw[:16]) != "SQLite format 3\x00" {
					return nil, bad("cindy_joint_unqualified_migration_backup")
				}
				files[path] = doc{"identity": id, "sha256": sum(raw), "migration": true}
				continue
			}
			raw, e := hostfs.ReadMetadata(path, info, 4096)
			if e != nil || sum(raw) != "1ac554a3b93e1f40a1deb22d68fe34d089d8bd24ef14f378fdd9b56e4fe1d539" {
				return nil, bad("cindy_joint_unqualified_migration_backup")
			}
			files[path] = doc{"identity": id, "sha256": sum(raw)}
		}
	}
	return files, nil
}

func cindyEnvironment(n namespace, o options) (doc, map[string]string, error) {
	lookup := cindyAccounts
	if explicitClaude(o) {
		lookup = claudeAccounts
	}
	accounts, registry, err := lookup(n)
	if err != nil {
		return nil, nil, err
	}
	f, err := cindyStoreEnvironment(n, registry, o)
	return f, accounts, err
}

func cindyStoreEnvironment(n namespace, registry doc, o options) (doc, error) {
	db, e := cindyID(n.db, "file")
	if e != nil {
		return nil, e
	}
	dirs := []doc{}
	for _, path := range []string{filepath.Dir(n.root), n.root} {
		id, e := cindyID(path, "dir")
		if e != nil {
			return nil, e
		}
		reason := "exclusive Cindy database membership lease"
		if embeddedCindyHome(n) {
			reason = "Cindy database and evidence reservations with profile name monitoring"
		}
		dirs = append(dirs, doc{"path": path, "identity": id, "reason": reason})
	}
	backups, e := cindyRecovery(n, explicitCodex(o) && (last(o, "cindy_migration_backups") == "true" || last(o, "cindy_orphans") == "true"))
	if e != nil {
		return nil, e
	}
	return doc{"profile": n.root, "database": n.db, "database_identity": db, "native_root": n.home,
		"approved_directory_metadata": dirs, "accounts": registry, "recovery": backups}, nil
}

// Freeze only the selected owner's native IDs. The index is part of the
// frontend transaction. An unselected location never enters its write set.
func addCindyLocations(n namespace, ids []string, f doc) (doc, error) {
	locations := doc{}
	dirs := f["approved_directory_metadata"].([]doc)
	seen := map[string]bool{n.root: true, filepath.Dir(n.root): true}
	reader := cindyLocationReader{}
	for _, id := range ids {
		location, err := reader.read(n, id)
		if err != nil {
			return nil, err
		}
		if location == nil {
			continue
		}
		if !locationMatchesStore(n, location) {
			return nil, bad("cindy_thread_location_outside_selected_store")
		}
		guard := str(location["guard"])
		if rel, err := filepath.Rel(n.home, guard); err == nil && filepath.IsLocal(rel) {
			return nil, bad("cindy_thread_index_inside_native_store")
		}
		locations[id] = location
		dir := filepath.Dir(guard)
		if !seen[dir] {
			dirs = append(dirs, doc{"path": dir, "identity": location["parent_identity"], "reason": "selected Cindy thread location membership"})
			seen[dir] = true
		}
	}
	if len(locations) != 0 {
		f["thread_locations"], f["approved_directory_metadata"] = locations, dirs
	}
	return locations, nil
}

// Require both the exact current frontend ID and its complete provider tree.
// Every history boundary, other session and opaque owner remains protective.
func cindySelection(items []binding, accounts map[string]string, ids []string) (binding, []string, error) {
	var selected binding
	var members []string
	for _, id := range ids {
		var match *binding
		for i, b := range items {
			if b.boundary == nil && (id == b.id || id == "cindy:"+b.id) {
				if match != nil {
					return binding{}, nil, bad("cindy_joint_ambiguous_selector")
				}
				match = &items[i]
			}
		}
		if match == nil && cindyThreadID.MatchString(id) {
			members = append(members, id)
		} else if match != nil && selected.id == "" {
			selected = *match
		} else {
			return binding{}, nil, bad("cindy_joint_select_one_exact_session")
		}
	}
	if selected.id == "" || (selected.engine != "codex" && selected.engine != "claude") || selected.host != "local" || !slices.Contains(members, str(selected.handle)) {
		return binding{}, nil, bad("cindy_joint_exact_local_session_and_thread_required")
	}
	for _, id := range members {
		// The fallback is a rule for an unbound root. A descendant without
		// its own subscription is proved by the exact in-store tree below.
		// An explicit binding or location in a different home still blocks.
		if _, bound := accounts[id]; !bound && id != str(selected.handle) && selected.engine == "codex" {
			continue
		}
		if !cindyHomeMatches(accounts, id, selected.home) {
			return binding{}, nil, bad("cindy_joint_historical_account_mismatch")
		}
	}
	for _, b := range items {
		if b.id == selected.id && b.boundary == nil {
			continue
		}
		if b.id == selected.id || b.engine == selected.engine && (slices.Contains(members, str(b.handle)) || slices.Contains(members, str(b.foreign))) {
			return binding{}, nil, bad("cindy_joint_protective_reference")
		}
	}
	slices.Sort(members)
	return selected, members, nil
}

func jointNamespace(o options) (namespace, error) {
	ns, e := namespaces(o)
	if e != nil {
		return namespace{}, e
	}
	if last(o, "engine") == "antigravity" {
		return agyNamespace(o, ns)
	}
	if last(o, "engine") == "pi" {
		return piNamespace(o, ns)
	}
	return singleCindyStore(o, ns)
}

// Both live and orphan selections require one complete, physically indexed
// tree. An orphan has no current session from which to take the root ID.
func exactCindyTree(n namespace, locations doc, members []string, want string) (string, error) {
	rows, err := cindyNativeCatalog(n)
	if err != nil {
		return "", err
	}
	root := ""
	for _, id := range members {
		if rows[id]["lineage_status"] != "root" {
			continue
		}
		children, _ := rows[id]["descendant_thread_ids"].([]string)
		expected := append([]string{id}, children...)
		slices.Sort(expected)
		if root != "" || want != "" && want != id || !slices.Equal(expected, members) {
			return "", bad("cindy_joint_select_entire_native_tree")
		}
		root = id
	}
	if root == "" {
		return "", bad("cindy_joint_select_entire_native_tree")
	}
	for _, id := range members {
		if rows[id] == nil || !locationMatchesCatalog(n, cindyObj(locations[id]), rows[id]) {
			return "", bad("cindy_thread_location_rollout_mismatch")
		}
	}
	return root, nil
}

func cindyBefore(o options, checkNative bool) (doc, controllerImage, error) {
	if last(o, "cindy_orphans") == "true" {
		return orphanBefore(o)
	}
	var img controllerImage
	n, e := jointNamespace(o)
	if e != nil {
		return nil, img, e
	}
	f, accounts, e := cindyEnvironment(n, o)
	if e != nil {
		return nil, img, e
	}
	original, e := agy.ReplicaIdentity(n.db)
	if e != nil {
		return nil, img, e
	}
	refs, e := readDatabase(n.db, n.root, n.home)
	if e != nil {
		return nil, img, e
	}
	var selected binding
	var members []string
	switch last(o, "engine") {
	case "antigravity":
		selected, members, e = agySelection(refs, o["record_id"])
	default:
		selected, members, e = cindySelection(refs, accounts, o["record_id"])
	}
	if e != nil {
		return nil, img, e
	}
	if selected.engine != last(o, "engine") {
		return nil, img, bad("cindy_joint_provider_mismatch")
	}
	if explicitClaude(o) && (len(members) != 1 || hostfs.Local(last(o, "claude_bin")) == "") {
		return nil, img, bad("cindy_claude_exact_pair_and_binary_required")
	}
	sid, nid := selected.id, str(selected.handle)
	if selected.engine == "codex" {
		locations, err := addCindyLocations(n, members, f)
		if err != nil {
			return nil, img, err
		}
		if checkNative {
			if _, err := exactCindyTree(n, locations, members, nid); err != nil {
				return nil, img, err
			}
		}
	}
	img, e = jointImage(n, sid, nid, false, selected.engine)
	if e != nil {
		return nil, img, e
	}
	backupChanges, e := prepareMigrationCopies(n, f, selected, members, &img)
	if e != nil {
		return nil, img, e
	}
	refreshed, e := agy.ReplicaIdentity(n.db)
	if e != nil || original != refreshed {
		return nil, img, bad("cindy_joint_database_changed")
	}
	if current, e := jointNamespace(o); e != nil || current != n {
		return nil, img, bad("cindy_joint_namespace_changed")
	}
	current, _, e := cindyEnvironment(n, o)
	if e == nil && selected.engine == "codex" {
		_, e = addCindyLocations(n, members, current)
	}
	if e != nil || !sameCindy(f, current) {
		return nil, img, bad("cindy_joint_environment_changed")
	}
	if selected.engine == "claude" {
		f["engine"], f["claude_bin"] = selected.engine, last(o, "claude_bin")
	}
	if selected.engine == "antigravity" {
		f["engine"], f["antigravity_bin"] = selected.engine, last(o, "antigravity_bin")
	}
	f["session_id"], f["thread_id"], f["native_ids"], f["record_ids"] = sid, nid, members, o["record_id"]
	f["original_sha256"], f["expected_sha256"], f["rows"] = sum(img.old), sum(img.new), img.witness
	f["actions"] = []doc{
		{"action_id": "cindy-session:" + sid, "kind": controllerFamily, "database": n.db, "session_id": sid, "owned_rows": img.witness["owned_rows"]},
		{"action_id": "cindy-reference:" + sid, "kind": "remove_frontend_reference", "session_id": sid, "thread_id": nid, "binding_key": selected.bindingKey()},
	}
	if len(backupChanges) > 0 {
		f["actions"].([]doc)[0]["migration_backups"] = backupChanges
	}
	indexed := []string{}
	locations := cindyObj(f["thread_locations"])
	for _, member := range members {
		if location := cindyObj(locations[member]); location != nil && location["absent"] != true {
			indexed = append(indexed, str(location["path"]))
		}
	}
	if dirs := f["approved_directory_metadata"].([]doc); len(dirs) == 3 {
		f["actions"].([]doc)[1]["thread_location_directory"] = dirs[2]["path"]
	}
	if len(indexed) != 0 {
		f["actions"].([]doc)[1]["remove_thread_locations"] = indexed
	}
	return f, img, nil
}

func CindyJointPlan(o map[string][]string) (map[string]any, error) {
	f, _, e := cindyBefore(o, true)
	return f, e
}

func checkedCindyEnvironment(o options, f doc, after bool) (namespace, error) {
	n, e := jointNamespace(o)
	if e != nil {
		return n, e
	}
	var current doc
	if after {
		var registry doc
		registry, e = frozenCindyRegistry(n, o, cindyObj(f["accounts"]))
		if e == nil {
			current, e = cindyStoreEnvironment(n, registry, o)
		}
	} else {
		current, _, e = cindyEnvironment(n, o)
	}
	if e != nil {
		return n, e
	}
	if explicitCodex(o) && cindyOwnerDigest(n) != "" {
		// JSON plans and freshly generated plans carry the same IDs.
		ids, ok := f["native_ids"].([]string)
		if !ok {
			values, _ := f["native_ids"].([]any)
			for _, id := range values {
				ids = append(ids, str(id))
			}
		}
		if len(ids) == 0 {
			return n, bad("cindy_joint_native_ids_required")
		}
		locs, err := addCindyLocations(n, ids, current)
		if err != nil {
			return n, err
		}
		if _, included := f["thread_locations"]; !included {
			if err := compareHistoricalCindyLocations(current, f); err != nil {
				return n, err
			}
		} else if after {
			old := cindyObj(f["thread_locations"])
			if len(locs) != len(old) {
				return n, bad("cindy_thread_location_set_changed")
			}
			for id, raw := range locs {
				loc := cindyObj(raw)
				expected := cindyObj(old[id])
				if loc["absent"] != true || loc["guard"] != expected["guard"] || !sameCindy(loc["parent_identity"], expected["parent_identity"]) {
					return n, bad("cindy_thread_location_after_unverified")
				}
			}
			delete(current, "thread_locations")
		}
	}
	if after {
		if err := verifyMigrationCopies(f, current); err != nil {
			return n, err
		}
	}
	for k, v := range current {
		if !sameCindy(v, f[k]) {
			return n, bad("cindy_joint_environment_changed")
		}
	}
	return n, nil
}

func cindyAfter(o options, f doc) error {
	n, e := checkedCindyEnvironment(o, f, true)
	if e != nil {
		return e
	}
	if last(o, "cindy_orphans") == "true" {
		return verifyOrphan(n, f)
	}
	img, e := jointImage(n, str(f["session_id"]), str(f["thread_id"]), true, last(o, "engine"))
	if e != nil {
		return e
	}
	rows := cindyObj(f["rows"])
	if img.witness["schema_sha256"] != rows["schema_sha256"] || img.witness["original_rows_sha256"] != rows["expected_rows_sha256"] {
		return bad("cindy_joint_preserved_rows_changed")
	}
	return nil
}
