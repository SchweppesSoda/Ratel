package native

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// The nested native store and the account/host-scoped summary index belong to
// separate owners. Their WAL-visible reference columns participate in preflight;
// their complete database and sidecar images participate in the existing lease.
func protectedDesktopTable(base string) string {
	switch base {
	case "codex-thread-summaries-dev.db":
		return "thread_turn_summaries"
	case "state_5.sqlite":
		return "threads"
	case "goals_1.sqlite":
		return "thread_goals"
	case "logs_2.sqlite":
		return "logs"
	case "memories_1.sqlite":
		return "stage1_outputs"
	}
	return ""
}

var errDesktopClaim = errors.New("protected Desktop reference")

func checkDesktopProtection(ctx context.Context, db *sql.DB, primary string, ids []string) error {
	cols, err := desktopColumns(ctx, db, primary)
	if err != nil || len(cols) == 0 {
		return fmt.Errorf("unqualified protected Desktop database: %s", primary)
	}
	if primary == "thread_turn_summaries" && (!slices.Contains(cols, "host_key") || !slices.Contains(cols, "principal_key")) {
		return errors.New("unqualified Desktop summary ownership schema")
	}
	rs, err := db.QueryContext(ctx, `SELECT m.name,c.name FROM sqlite_schema m JOIN pragma_table_xinfo(m.name) c
 WHERE m.type='table' AND (lower(c.name) LIKE '%thread_id' OR lower(c.name) LIKE '%conversation_id' OR (m.name='threads' AND c.name='id'))
 ORDER BY m.name,c.cid LIMIT 513`)
	if err != nil {
		return err
	}
	var fields [][2]string
	for rs.Next() {
		var field [2]string
		if err = rs.Scan(&field[0], &field[1]); err != nil {
			rs.Close()
			return err
		}
		fields = append(fields, field)
	}
	rs.Close()
	if err = rs.Err(); err != nil {
		return err
	}
	if len(fields) > 512 {
		return unproven
	}
	want := "thread_id"
	if primary == "threads" {
		want = "id"
	}
	primaryFound := false
	args := make([]any, len(ids))
	selected := map[string]bool{}
	for i, id := range ids {
		args[i] = id
		selected[id] = true
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	for _, field := range fields {
		if field[0] == primary && field[1] == want {
			primaryFound = true
		}
		q := "SELECT EXISTS(SELECT 1 FROM " + desktopQuote(field[0]) + " WHERE " + desktopQuote(field[1]) + " COLLATE NOCASE IN (" + marks + "))"
		var hit bool
		if err = db.QueryRowContext(ctx, q, args...).Scan(&hit); err != nil {
			return err
		}
		if hit {
			return fmt.Errorf("%w in %s.%s requires its host and owner binding", errDesktopClaim, field[0], field[1])
		}
	}
	if !primaryFound {
		return errors.New("protected Desktop thread identity column missing")
	}
	if primary != "threads" {
		return nil
	}
	paths, err := db.QueryContext(ctx, "SELECT rollout_path FROM threads")
	if err != nil {
		return err
	}
	defer paths.Close()
	for paths.Next() {
		var path string
		if err = paths.Scan(&path); err != nil {
			return err
		}
		// Codex names both current and archived rollouts with their canonical UUID.
		for _, id := range desktopUUID.FindAllString(filepath.Base(path), -1) {
			if selected[strings.ToLower(id)] {
				return fmt.Errorf("%w: independent Desktop state claims a selected rollout", errDesktopClaim)
			}
		}
	}
	return paths.Err()
}
