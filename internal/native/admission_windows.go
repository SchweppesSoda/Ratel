package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Inspect metadata even if the first independent lease is impossible.
// No full native rows, rollout digests, Desktop edits, or plan publication.
func (c *catalog) inspectAdmission(targets []doc, report doc) {
	ids := make([]string, 0, len(targets))
	for _, t := range targets {
		id := str(t["native_thread_id"])
		if !IsThreadID(id) {
			report["admission_issue"] = "non_uuid_target"
			return
		}
		ids = append(ids, id)
	}
	selected := setFrom(ids)
	if len(ids) == 0 || len(ids) > 256 || len(selected) != len(ids) {
		report["admission_issue"] = "selection_outside_review_budget"
		return
	}
	slices.Sort(ids)
	report["schema_checked"] = ReadOnlySQLite(c.root, filepath.Join(c.root, "state_5.sqlite"), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := safeCols(ctx, tx, "threads", true); err != nil {
			return err
		}
		issue, err := checkWriteTriggers(ctx, tx)
		if err != nil || issue != "" {
			return unproven
		}
		return nil
	}) == nil
	covered := map[string]bool{}
	issues := map[string]int{}
	families, extra := 0, 0
	for _, id := range ids {
		if len(c.parents[id]) != 0 {
			continue
		}
		members := append([]string{id}, c.descendants(id)...)
		if slices.ContainsFunc(members, func(member string) bool { return !selected[member] }) {
			issues["selection_incomplete"]++
			continue
		}
		slices.Sort(members)
		_, requests, err := c.checkedFamily(members, true)
		if err != nil {
			issues["family_metadata_unverified"]++
			continue
		}
		families++
		extra += max(0, len(requests)-1)
		for _, member := range members {
			covered[member] = true
		}
	}
	if len(covered) != len(ids) {
		issues["unverified_members"] = len(ids) - len(covered)
	}
	report["family_issues"] = issues
	report["family_members_verified"] = len(covered)
	report["families_verified"] = families
	report["guardian_leaf_requests"] = extra
	owners, err := desktopCreators(c.root, ids)
	if err != nil {
		report["desktop_bindings"] = doc{"issue": "creator_query_unverified"}
	} else {
		bindings, _ := c.desktop.checkBindings(c.root, ids, owners)
		report["desktop_bindings"] = bindings
	}
	report["desktop_sql"] = inspectDesktopSQL(c.root, ids)
}

// Use the writer's SELECTs on private, query-only replicas. Catalog rows
// and protected references have different meanings. Never expose raw SQL
// errors, owner identifiers, paths, settings or unselected thread IDs.
func inspectDesktopSQL(root string, ids []string) doc {
	result := doc{"status": "unverified", "settings_checked": false}
	dir := filepath.Join(root, "sqlite")
	if _, err := observed(dir, "dir"); errors.Is(err, os.ErrNotExist) {
		result["status"] = "absent"
		return result
	}
	paths, err := desktopSQLPaths(dir)
	if err != nil {
		result["issue"] = "catalog_or_sidecar_unverified"
		return result
	}
	before, err := profileMembers(dir, paths)
	if err != nil {
		result["issue"] = "directory_identity_unverified"
		return result
	}
	protected, catalogs, rows := 0, 0, 0
	for _, path := range paths {
		if strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			continue
		}
		primary := protectedDesktopTable(filepath.Base(path))
		err = withSQLiteCopy(root, path, func(ctx context.Context, db *sql.DB) error {
			if primary != "" {
				return checkDesktopProtection(ctx, db, primary, ids)
			}
			counts, err := desktopRelations(ctx, db, ids)
			for _, count := range counts {
				rows += count
			}
			return err
		})
		if err != nil {
			result["issue"] = "catalog_relations_unverified"
			if primary != "" {
				result["issue"] = "protected_schema_or_snapshot_unverified"
				result["protected_table"] = primary
			}
			if errors.Is(err, errDesktopClaim) {
				result["issue"] = "protected_reference"
			}
			return result
		}
		if primary == "" {
			catalogs++
		} else {
			protected++
		}
	}
	again, err := desktopSQLPaths(dir)
	after, e := profileMembers(dir, again)
	if err != nil || e != nil || !same(before, after) {
		result["issue"] = "directory_changed"
		return result
	}
	result["status"] = "checked_fields"
	result["catalogs_checked"] = catalogs
	result["protected_databases_checked"] = protected
	result["local_relation_rows"] = rows
	return result
}
