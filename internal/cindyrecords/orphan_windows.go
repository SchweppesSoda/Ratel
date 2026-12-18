package cindyrecords

import (
	"context"
	"database/sql"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

const orphanFields = "client engine cindy_root cindy_db cindy_codex_home cindy_orphans progress"

func orphanIDs(o options) ([]string, error) {
	ids := slices.Clone(o["record_id"])
	slices.Sort(ids)
	if last(o, "client") != "cindy" || last(o, "cindy_orphans") != "true" || !explicitCodex(o) || len(ids) == 0 || len(ids) > 256 {
		return nil, bad("cindy_orphan_exact_native_ids_required")
	}
	for i, id := range ids {
		if !cindyThreadID.MatchString(id) || (i > 0 && id == ids[i-1]) {
			return nil, bad("cindy_orphan_exact_native_ids_required")
		}
	}
	return ids, nil
}

// Inventory each recovery generation under its own digest. A historical
// reference is never an implicit request to modify that copy.
func orphanEvidence(o options, ids []string, selected *binding) (namespace, doc, map[string]string, error) {
	n, err := jointNamespace(o)
	if err != nil || cindyOwnerDigest(n) == "" {
		return n, nil, nil, bad("cindy_orphan_owner_required")
	}
	f, accounts, err := cindyEnvironment(n, o)
	if err != nil {
		return n, nil, nil, err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(n.db + suffix); !os.IsNotExist(err) {
			return n, nil, nil, bad("cindy_joint_live_sqlite_companion")
		}
	}
	refs := map[string][]doc{}
	schemas := doc{}
	scan := func(path, want string) error {
		bindings, e := readCheckedDatabase(path, n.root, n.home, func(ctx context.Context, db *sql.DB) error {
			if fields, err := schema(ctx, db, "messages", []string{"session_id"}); err != nil || fields == "" {
				return bad("cindy_orphan_message_history_unqualified")
			}
			_, data, err := jointReplicaImage(ctx, db)
			if err != nil {
				return err
			}
			h := sum(data)
			if path == n.db {
				f["original_sha256"] = h
			} else if h != want {
				return bad("cindy_migration_preimage_changed")
			}
			schema, err := legacy.ReadCindySchema(ctx, db)
			if err != nil {
				return err
			}
			schemas[path] = doc{"sha256": schema.Digest, "definitions": len(schema.Definitions)}
			if path == n.db && selected != nil {
				var exists bool
				err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?) OR EXISTS(SELECT 1 FROM messages WHERE session_id=?)", selected.id, selected.id).Scan(&exists)
				if err != nil || exists {
					return bad("cindy_orphan_current_session_or_messages")
				}
			}
			return nil
		})
		if e != nil {
			return e
		}
		for _, b := range bindings {
			if selected != nil && b.id == selected.id {
				if path == n.db || b.host != "local" || b.engine != "codex" || b.boundary != nil || b.sessionCreated == nil ||
					!slices.Contains(ids, str(b.handle)) || selected.handle != nil && (selected.handle != b.handle || !sameCindy(selected.sessionCreated, b.sessionCreated)) {
					return bad("cindy_migration_session_mismatch")
				}
				*selected = b
			}
			for _, handle := range []string{str(b.handle), str(b.foreign)} {
				id := strings.ToLower(strings.TrimSpace(handle))
				if slices.Contains(ids, id) {
					if id != handle {
						return bad("cindy_orphan_ambiguous_handle")
					}
					refs[id] = append(refs[id], doc{"database": path, "session_id": b.id, "local": b.host == "local", "engine": b.engine, "history": b.boundary != nil})
				}
			}
		}
		return nil
	}
	if err = scan(n.db, ""); err != nil {
		return n, nil, nil, err
	}
	backups := cindyObj(f["recovery"])
	paths := []string{}
	for path, v := range backups {
		if cindyObj(v)["migration"] == true {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	for _, path := range paths {
		if err = scan(path, str(cindyObj(backups[path])["sha256"])); err != nil {
			return n, nil, nil, err
		}
	}
	f["references"] = refs
	f["schemas"] = schemas
	if _, err = addCindyLocations(n, ids, f); err != nil {
		return n, nil, nil, err
	}
	return n, f, accounts, nil
}

func orphanRecords(o options) (any, int) {
	ids, err := orphanIDs(o)
	opts := make(options)
	for k, v := range o {
		if k != "record_id" {
			opts[k] = v
		}
	}
	if err != nil || !cindyAllowed(opts, orphanFields) {
		return blocked("cindy_orphan_exact_native_ids_required")
	}
	n, f, accounts, err := orphanEvidence(o, ids, nil)
	if err != nil {
		return blocked(err.Error())
	}
	rows, err := native.NativeCatalogRows(n.home)
	if err != nil {
		return blocked(err.Error())
	}
	byID := map[string]doc{}
	for _, row := range rows {
		byID[str(row["thread_id"])] = row
	}
	refs := f["references"].(map[string][]doc)
	missing := map[string]string{}
	for _, id := range ids {
		loc := cindyObj(cindyObj(f["thread_locations"])[id])
		if byID[id] == nil && len(refs[id]) == 0 && loc != nil && loc["absent"] != true && cindyHomeMatches(accounts, id, n.home) {
			missing[id] = str(loc["rollout"])
		}
	}
	if len(missing) > 0 {
		if _, err := native.CindyAbsentLocations(n.home, missing); err != nil {
			clear(missing)
		}
	}
	records := []doc{}
	for _, id := range ids {
		loc := cindyObj(cindyObj(f["thread_locations"])[id])
		row := byID[id]
		active := false
		for _, r := range refs[id] {
			if r["database"] == n.db {
				active = true
			}
		}
		cls := "unverified"
		if !active && locationMatchesStore(n, loc) {
			if row != nil && locationMatchesCatalog(n, loc, row) {
				cls = "orphan_native"
			} else if missing[id] != "" {
				cls = "stale_index"
			}
		}
		records = append(records, doc{"record_id": id, "native_present": row != nil, "location": loc, "references": refs[id], "classification": cls, "historical_home": accounts[id]})
	}
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": "cindy", "goal_status": "complete", "goal_satisfied": true, "count": len(records), "records": records, "targets": records, "database_schemas": f["schemas"], "blockers": []doc{}}, 0
}

const locationFamily = "delete_cindy_locations"

func missingLocationProof(f doc) (doc, error) {
	paths := map[string]string{}
	for id, v := range cindyObj(f["thread_locations"]) {
		paths[id] = str(cindyObj(v)["rollout"])
	}
	proof, err := native.CindyAbsentLocations(str(f["native_root"]), paths)
	if err != nil {
		return nil, bad("cindy_orphan_native_absence_unproven")
	}
	return proof, nil
}

func orphanBefore(o options) (doc, controllerImage, error) {
	var img controllerImage
	tree := len(o["codex_bin"]) == 1
	var selected *binding
	nativeOptions := maps.Clone(o)
	nativeOptions["record_id"] = nil
	for _, id := range o["record_id"] {
		if sid, ok := strings.CutPrefix(id, "cindy:"); ok {
			if !tree || selected != nil || strings.TrimSpace(sid) == "" || last(o, "cindy_migration_backups") != "true" {
				return nil, img, bad("cindy_orphan_exact_backup_approval_required")
			}
			selected = &binding{id: sid}
		} else {
			nativeOptions["record_id"] = append(nativeOptions["record_id"], id)
		}
	}
	if selected == nil && len(o["cindy_migration_backups"]) != 0 {
		return nil, img, bad("cindy_orphan_exact_backup_approval_required")
	}
	ids, err := orphanIDs(nativeOptions)
	if err != nil {
		return nil, img, err
	}
	n, f, accounts, err := orphanEvidence(o, ids, selected)
	if err != nil {
		return nil, img, err
	}
	refs := f["references"].(map[string][]doc)
	locations := cindyObj(f["thread_locations"])
	var root string
	if tree {
		root, err = exactCindyTree(n, locations, ids, "")
		if err != nil {
			return nil, img, err
		}
		if selected != nil && selected.handle != root {
			return nil, img, bad("cindy_orphan_exact_root_required")
		}
		f["thread_id"] = root
	}
	var files []string
	for _, id := range ids {
		for _, ref := range refs[id] {
			if selected == nil || id != root || ref["database"] == n.db || ref["session_id"] != selected.id || ref["history"] != false {
				return nil, img, bad("cindy_orphan_reference_present")
			}
		}
		if _, bound := accounts[id]; (bound || !tree || id == root) && !cindyHomeMatches(accounts, id, n.home) {
			return nil, img, bad("cindy_joint_historical_account_mismatch")
		}
		loc := cindyObj(locations[id])
		if tree && id != root && loc != nil && loc["absent"] == true {
			continue
		}
		if loc == nil || loc["absent"] == true {
			return nil, img, bad("cindy_orphan_location_missing")
		}
		files = append(files, str(loc["path"]))
	}
	f["native_ids"], f["record_ids"] = ids, o["record_id"]
	action := doc{"kind": locationFamily, "action_id": "cindy-locations:" + countStrings(ids), "database": n.db, "thread_location_directory": filepath.Dir(files[0]), "remove_thread_locations": files}
	f["actions"] = []doc{action}
	if tree {
		if selected != nil {
			changes, err := prepareMigrationCopies(n, f, *selected, ids, &img)
			if err != nil {
				return nil, img, err
			}
			if len(changes) == 0 {
				return nil, img, bad("cindy_orphan_backup_not_found")
			}
			action["migration_backups"], action["session_id"] = changes, selected.id
		}
		return f, img, nil
	}
	proof, err := missingLocationProof(f)
	if err != nil {
		return nil, img, err
	}
	f["native_absence"] = proof
	return f, img, nil
}
