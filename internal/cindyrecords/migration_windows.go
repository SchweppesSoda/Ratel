package cindyrecords

import (
	"context"
	"database/sql"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

// A corruption restore can copy any dated generation back to the live path.
// Bind each file to this profile. Never infer a target from a native UUID alone.
func prepareMigrationCopies(n namespace, f doc, selected binding, members []string, img *controllerImage) (doc, error) {
	changes := doc{}
	for path, raw := range cindyObj(f["recovery"]) {
		file := cindyObj(raw)
		if file["migration"] != true {
			continue
		}
		// Absence requires the inventory schema and exact image. Only
		// matched copies enter jointImage's stricter write qualification.
		var hasMessages bool
		refs, err := readCheckedDatabase(path, n.root, n.home, func(ctx context.Context, db *sql.DB) error {
			_, data, err := jointReplicaImage(ctx, db)
			if err != nil || sum(data) != file["sha256"] {
				return bad("cindy_migration_preimage_changed")
			}
			if fields, err := schema(ctx, db, "messages", []string{"session_id"}); err != nil || fields == "" {
				return bad("cindy_migration_messages_unqualified")
			}
			return db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM messages WHERE session_id=?)", selected.id).Scan(&hasMessages)
		})
		if err != nil {
			return nil, bad("cindy_migration_inventory_unqualified")
		}
		found := false
		for _, b := range refs {
			if b.id == selected.id {
				if found || b.boundary != nil || b.host != "local" || b.engine != "codex" || b.handle != selected.handle ||
					b.sessionCreated == nil || !sameCindy(b.sessionCreated, selected.sessionCreated) {
					return nil, bad("cindy_migration_session_mismatch")
				}
				found = true
			} else if slices.Contains(members, str(b.handle)) || slices.Contains(members, str(b.foreign)) {
				return nil, bad("cindy_migration_shared_reference")
			}
		}
		if !found {
			if hasMessages {
				return nil, bad("cindy_migration_orphan_messages")
			}
			continue
		}
		copyNS := n
		copyNS.db = path
		image, err := buildJointImage(copyNS, selected.id, str(selected.handle), false, "codex", true)
		if err != nil {
			return nil, err
		}
		if sum(image.old) != file["sha256"] {
			return nil, bad("cindy_migration_preimage_changed")
		}
		if img.backups == nil {
			img.backups = map[string]controllerImage{}
		}
		img.backups[path] = image
		changes[path] = doc{"original_sha256": file["sha256"], "expected_sha256": sum(image.new), "rows": image.witness}
	}
	return changes, nil
}

func stageMigrationCopies(tx *hostfs.FileTransaction, protect doc, img controllerImage) error {
	for path, b := range img.backups {
		file := cindyObj(protect[path])
		id, _ := file["identity"].([]any)
		if len(id) != 2 || file["migration"] != true || file["sha256"] != sum(b.old) {
			return bad("cindy_migration_preimage_changed")
		}
		if err := native.StageCindySQLiteImage(tx, path, doc{"device": id[0], "inode": id[1]}, b.old, b.new); err != nil {
			return err
		}
		// The enlisted SQLite file and all sidecar names are already leased.
		delete(protect, path)
	}
	return nil
}

func verifyMigrationCopies(f, current doc) error {
	var action doc
	switch a := f["actions"].(type) {
	case []doc:
		if len(a) > 0 {
			action = a[0]
		}
	case []any:
		if len(a) > 0 {
			action = cindyObj(a[0])
		}
	}
	// Compare the full frozen membership, physical identities and digests.
	// The retained rows were checked while constructing the private image.
	expected := cindyCopy(cindyObj(f["recovery"]))
	for path, v := range cindyObj(action["migration_backups"]) {
		file := cindyCopy(cindyObj(expected[path]))
		change := cindyObj(v)
		if file["migration"] != true || file["sha256"] != change["original_sha256"] || len(str(change["expected_sha256"])) != 64 {
			return bad("cindy_migration_approval_invalid")
		}
		file["sha256"] = change["expected_sha256"]
		expected[path] = file
	}
	if !sameCindy(current["recovery"], expected) {
		return bad("cindy_migration_after_image_changed")
	}
	delete(current, "recovery")
	return nil
}
