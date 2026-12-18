package agy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type object = map[string]any

var validID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")

type family struct {
	parent string
	depth  int64
}

func readRows(ctx context.Context, db *sql.DB, root string, instance, edges bool) ([]object, error) {
	rs, e := db.QueryContext(ctx, "SELECT conversation_id,parent_conversation_id,winning_conversation_id,nesting_depth,app_data_dir,battle_id,group_id,step_count FROM conversation_summaries ORDER BY conversation_id LIMIT 20001")
	if e != nil {
		return nil, failure("database_schema_unqualified")
	}
	defer rs.Close()
	out := []object{}
	rows := map[string]family{}
	for rs.Next() {
		if len(out) >= rowLimit {
			return nil, failure("summary_budget_exceeded")
		}
		var id, parent, winner, app, battle, group string
		var depth, steps any
		if e = rs.Scan(&id, &parent, &winner, &depth, &app, &battle, &group, &steps); e != nil {
			return nil, failure("summary_relationship_unqualified")
		}
		if !validID.MatchString(id) || parent != "" && !validID.MatchString(parent) || winner != "" && !validID.MatchString(winner) {
			return nil, failure("session_id_invalid")
		}
		d, ok := depth.(int64)
		if !ok || d < 0 {
			return nil, failure("summary_relationship_unqualified")
		}
		if instance && app != "antigravity-acp" || !instance && app != "" && app != "antigravity-cli" {
			return nil, failure("summary_external_store")
		}
		if winner != "" || battle != "" || group != "" {
			return nil, failure("summary_group_relationship_unqualified")
		}
		step, ok := steps.(int64)
		if !ok {
			return nil, failure("summary_step_count_unqualified")
		}
		rows[id] = family{parent, d}
		var publicParent any
		if parent != "" {
			publicParent = parent
		}
		out = append(out, object{"record_id": id, "engine": "antigravity", "native_root": root, "parent_record_id": publicParent, "step_count": step, "native_cleanup_status": "requires_frozen_plan"})
	}
	if e = rs.Err(); e != nil {
		return nil, e
	}
	rs.Close()
	if edges {
		parents, e := db.QueryContext(ctx, "SELECT conversation_id,parent_id FROM conversation_parents LIMIT 20001")
		if e != nil {
			return nil, failure("summary_parent_unresolved")
		}
		defer parents.Close()
		count := 0
		for parents.Next() {
			count++
			var id, parent string
			if e = parents.Scan(&id, &parent); e != nil || count > rowLimit {
				return nil, failure("summary_parent_unresolved")
			}
			r, ok := rows[id]
			if !ok || r.parent != parent {
				return nil, failure("summary_parent_unresolved")
			}
			if _, ok = rows[parent]; !ok {
				return nil, failure("summary_parent_unresolved")
			}
		}
		if e = parents.Err(); e != nil {
			return nil, e
		}
	}
	// Checking each edge decreases an integer depth by exactly one. It
	// proves every chain ends at depth zero, including long chains.
	for _, r := range rows {
		if r.parent == "" {
			if r.depth != 0 {
				return nil, failure("summary_parent_unresolved")
			}
			continue
		}
		p, ok := rows[r.parent]
		if !ok || r.depth < 1 || p.depth != r.depth-1 {
			return nil, failure("summary_parent_unresolved")
		}
	}
	return out, nil
}
func boundInstance(root string) (bool, string, error) {
	parts := strings.Split(filepath.ToSlash(root), "/")
	n := len(parts)
	equal := func(a, b string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	if n < 6 || !equal(parts[n-1], "antigravity-acp") || !equal(strings.Join(parts[n-5:n-2], "/"), "userdata/providers/antigravity") {
		return false, "", nil
	}
	profile := root
	for i := 0; i < 5; i++ {
		profile = filepath.Dir(profile)
	}
	path := filepath.Join(profile, "userdata", "settings.json")
	b := hostfs.NewProbe().Inspect(path, "antigravity instance", "file")
	if b.Info == nil {
		return false, "", failure("instance_root_unproven")
	}
	raw, e := hostfs.ReadMetadata(path, b.Info, 1<<20)
	if e != nil {
		return false, "", failure("instance_root_unproven")
	}
	v, e := hostfs.DecodeJSON(raw)
	m, _ := v.(object)
	instances, _ := m["providerInstances"].(object)
	if e != nil || len(instances) == 0 {
		return false, "", failure("instance_root_unproven")
	}
	for key, val := range instances {
		h := sha256.Sum256([]byte(key))
		if hex.EncodeToString(h[:]) != parts[n-2] {
			continue
		}
		settings, _ := val.(object)
		if settings["driver"] != "antigravity" {
			break
		}
		cfg, _ := settings["config"].(object)
		bin, _ := cfg["binaryPath"].(string)
		if hostfs.Local(bin) == "" || !strings.EqualFold(filepath.Base(bin), "agy.exe") || nonempty(cfg["homePath"]) || nonempty(cfg["launchArgs"]) {
			return false, "", failure("instance_runtime_unproven")
		}
		sum := sha256.Sum256(raw)
		return true, hex.EncodeToString(sum[:]), nil
	}
	return false, "", failure("instance_root_unproven")
}
func nonempty(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) != 0
	case object:
		return len(x) != 0
	}
	return true
}
func blocked(reason, message string) (any, int) {
	return object{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": "records", "subcommand": "inventory", "phase": "failed", "operation_id": "unaccepted", "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false, "scope": object{}, "counts": object{}, "blockers": []object{{"blocker_code": reason, "scope": "operation", "severity": "error", "retryable": false, "remediation": "Use the supported CleanupService operation interface. No change was made.", "message": message}}}, 3
}

// Records reads only metadata from a verified private copy of the summary database.
func Records(o map[string][]string) (any, int) {
	fail := func(e error) (any, int) {
		code := e.Error()
		if !strings.HasPrefix(code, "antigravity_cli_") {
			code = "antigravity_cli_inventory_failed"
		}
		return blocked(code, e.Error())
	}
	unsupported := len(o["project"]) != 0 || len(o["all_projects"]) != 0
	for _, v := range o["engine"] {
		unsupported = unsupported || v != "antigravity"
	}
	if unsupported {
		return blocked("antigravity_cli_inventory_failed", "Antigravity CLI records supports exact IDs or the selected native root")
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return fail(e)
	}
	root := filepath.Join(home, ".gemini", "antigravity-cli")
	if paths := o["antigravity_root"]; len(paths) > 0 {
		root = paths[len(paths)-1]
	}
	if root == "~" {
		root = home
	} else if strings.HasPrefix(root, "~/") || strings.HasPrefix(root, "~\\") {
		raw := root[2:]
		for _, p := range strings.Split(filepath.ToSlash(raw), "/") {
			if p == ".." {
				return fail(failure("root_invalid"))
			}
		}
		root = filepath.Join(home, raw)
	}
	if hostfs.Local(root) == "" {
		return fail(failure("root_invalid"))
	}
	root = filepath.Clean(root)
	info := hostfs.NewProbe().Inspect(root, "antigravity", "dir")
	if info.Info == nil {
		return fail(failure("root_invalid"))
	}
	firstID, ok := hostfs.Identity(root, info.Info)
	if !ok {
		return fail(failure("root_invalid"))
	}
	instance, proof, e := boundInstance(root)
	if e != nil {
		return fail(e)
	}
	allow := map[string]bool{}
	for _, id := range o["record_id"] {
		if !validID.MatchString(id) {
			return fail(failure("session_id_invalid"))
		}
		allow[id] = true
	}
	rows, e := privateRows(root, instance)
	if e != nil {
		return fail(e)
	}
	if instance {
		_, after, e := boundInstance(root)
		if e != nil || proof != after {
			return fail(failure("instance_root_unproven"))
		}
	}
	end := hostfs.NewProbe().Inspect(root, "antigravity", "dir")
	if end.Info == nil {
		return fail(failure("database_changed"))
	}
	last, ok := hostfs.Identity(root, end.Info)
	if !ok || firstID.Device != last.Device || firstID.File != last.File {
		return fail(failure("database_changed"))
	}
	selected := []object{}
	for _, r := range rows {
		if id, _ := r["record_id"].(string); len(allow) == 0 || allow[id] {
			selected = append(selected, r)
		}
	}
	return object{"schema_version": "lam.antigravity-cli-records.v1", "client": "antigravity", "records": selected, "counts": object{"record_count": len(selected)}, "goal_status": "complete", "goal_satisfied": true, "modified": false, "mutation_started": false}, 0
}
