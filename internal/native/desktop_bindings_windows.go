package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Project only the two binding fields from the already parsed Desktop tree.
// Keep each active file and backup independent. Never join half a pair from
// one generation with its counterpart in another.
func ownerBindingFields(root *desktopValue) map[string]doc {
	scopes := map[string]doc{}
	for _, s := range root.fields {
		if !strings.HasPrefix(s.key, "electron-owner-atoms:") {
			continue
		}
		atoms := doc{}
		for _, field := range s.child.fields {
			switch {
			case field.key == "client-thread-bindings-v1":
				entries := doc{}
				for _, item := range field.child.fields {
					entries[item.key] = item.child.text
				}
				atoms[field.key] = entries
			case strings.HasPrefix(field.key, "thread-client-id-v1:"):
				atoms[field.key] = field.child.text
			}
		}
		scopes[s.key] = atoms
	}
	return scopes
}

func readOwnerBindings(root, path string) (map[string]doc, error) {
	scopes := map[string]doc{}
	err := withSQLiteCopy(root, path, func(ctx context.Context, db *sql.DB) error {
		if err := desktopSettingsSchema(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, `SELECT scope,key,value FROM settings
   WHERE scope GLOB 'electron-owner-atoms:*' AND
    (key='client-thread-bindings-v1' OR key GLOB 'thread-client-id-v1:*') LIMIT 200001`)
		if err != nil {
			return err
		}
		defer rows.Close()
		budget := 16 << 20
		for n := 0; rows.Next(); n++ {
			var scope, key, raw string
			if err = rows.Scan(&scope, &key, &raw); err != nil || n >= 200000 {
				return unproven
			}
			budget -= len(scope) + len(key) + len(raw)
			if budget < 0 {
				return unproven
			}
			value, e := hostfs.DecodeJSON([]byte(raw))
			if e != nil {
				return unproven
			}
			if scopes[scope] == nil {
				scopes[scope] = doc{}
			}
			scopes[scope][key] = value
		}
		return rows.Err()
	})
	return scopes, err
}

func (c *desktopCatalog) checkBindings(root string, ids []string, owners desktopOwnerEvidence) (doc, error) {
	result := doc{"creator_pairs": len(owners.scopes), "coverage": "binding_fields_only"}
	if c == nil {
		result["issue"] = "desktop_inventory_unavailable"
		return result, unproven
	}
	images := c.bindings
	sidecars := 0
	result["json_sources"] = len(images)
	for _, base := range desktopSettings {
		path := filepath.Join(root, base)
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := observed(path+suffix, "file"); !errors.Is(err, os.ErrNotExist) {
				sidecars++
			}
		}
		if _, err := observed(path, "file"); errors.Is(err, os.ErrNotExist) {
			continue
		}
		scopes, err := readOwnerBindings(root, path)
		if err != nil {
			result["issue"] = "settings_snapshot_or_schema_unverified"
			return result, unproven
		}
		images = append(images, scopes)
	}
	result["settings_sidecars"] = sidecars
	result["sqlite_sources"] = len(images) - len(c.bindings)
	verified, conflicts, pairs := 0, 0, 0
	matched, missing := 0, 0
	for _, id := range ids {
		client, ambiguous := "", false
		for _, image := range images {
			for scope, atoms := range image {
				alias, present := localClientBinding(atoms, id)
				if !present {
					continue
				}
				if alias == "" || owners.scopes[id] != scope || client != "" && client != alias {
					ambiguous = true
					conflicts++
					continue
				}
				client = alias
				pairs++
			}
		}
		if !ambiguous && client != "" {
			for _, image := range images {
				if conflictingClientAlias(image[owners.scopes[id]], id, client) {
					ambiguous = true
					conflicts++
					break
				}
			}
		}
		if !ambiguous && client != "" {
			verified++
			if len(c.threads[id].sessions) > 0 {
				matched++
			}
		} else if len(c.threads[id].sessions) > 0 {
			missing++
		}
	}
	result["catalog_threads_matched"] = matched
	result["catalog_threads_without_verified_binding"] = missing
	result["verified_threads"] = verified
	result["reciprocal_pairs"] = pairs
	result["conflicts"] = conflicts
	if conflicts != 0 {
		return result, errors.New("ambiguous local client binding across Desktop owners or recovery files")
	}
	return result, nil
}
