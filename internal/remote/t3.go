package remote

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	_ "modernc.org/sqlite"
)

const t3v2 = "orchestration_v2_projection_"
const t3RowLimit = 20000

// The four projections are read within one SQLite snapshot. Identifiers and
// delegated relationships are the only fields extracted from payload_json.
func projectedRows(ctx context.Context, tx *sql.Tx, query string, consume func(object) error) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	n := 0
	for rows.Next() {
		n++
		if n > t3RowLimit {
			return errors.New("t3code_inventory_budget_exceeded")
		}
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := object{}
		for i, k := range cols {
			switch values[i].(type) {
			case nil, string, int64:
			default:
				return errUnverified
			}
			row[k] = values[i]
		}
		if err = consume(row); err != nil {
			return err
		}
	}
	return rows.Err()
}
func t3ID(v any, optional bool) bool { return optional && v == nil || envID.MatchString(str(v)) }
func safeFileData(path string, limit int64) ([]byte, error) {
	info, id, err := inspectPath(path, false)
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, errUnverified
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	seen, err := f.Stat()
	if err != nil || !os.SameFile(info, seen) {
		return nil, errUnverified
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) != info.Size() {
		return nil, errUnverified
	}
	after, last, err := inspectPath(path, false)
	if err != nil || id != last || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		return nil, errUnverified
	}
	return raw, nil
}
func t3Settings(root string) object {
	raw, err := safeFileData(filepath.Join(root, "userdata", "settings.json"), 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return object{}
	}
	if err != nil {
		return nil
	}
	value, err := decode(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if err != nil {
		return nil
	}
	result := object{}
	if has(value, "providerInstances") {
		var ok bool
		result, ok = value["providerInstances"].(map[string]any)
		if !ok {
			return nil
		}
	}
	legacy := object{}
	if has(value, "providers") {
		var ok bool
		legacy, ok = value["providers"].(map[string]any)
		if !ok {
			return nil
		}
	}
	for _, driver := range []string{"codex", "claudeAgent", "pi", "antigravity", "opencode"} {
		entry, ok := legacy[driver].(map[string]any)
		if has(result, driver) || !ok {
			continue
		}
		config := object{}
		for k, v := range entry {
			if k != "enabled" {
				config[k] = v
			}
		}
		result[driver] = object{"driver": driver, "config": config}
	}
	return result
}
func openCodeRoute(settings object, instance, driver string, allow func() bool) string {
	if settings == nil {
		if driver == "opencode" {
			return "unverified"
		}
		return ""
	}
	entry := object{}
	if has(settings, instance) {
		var ok bool
		entry, ok = settings[instance].(map[string]any)
		if !ok {
			if driver == "opencode" {
				return "unverified"
			}
			return ""
		}
	}
	configured := instance
	if has(settings, instance) {
		configured = str(entry["driver"])
	}
	if configured != "opencode" {
		if driver == "opencode" {
			return "unverified"
		}
		return ""
	}
	if !allow() || driver != "" && driver != configured && driver != instance {
		return "unverified"
	}
	cfg := object{}
	if has(entry, "config") {
		var ok bool
		cfg, ok = entry["config"].(map[string]any)
		if !ok {
			return "unverified"
		}
	}
	if cfg["serverUrl"] == nil {
		return "spawn_on_environment"
	}
	v, ok := cfg["serverUrl"].(string)
	if !ok {
		return "unverified"
	}
	if strings.TrimSpace(v) == "" {
		return "spawn_on_environment"
	}
	return "configured_server"
}
func t3Records(root string) ([]object, error) {
	file := filepath.Join(root, "userdata", "statev2.sqlite")
	var rows []object
	err := native.ReadOnlySQLite(root, file, func(ctx context.Context, tx *sql.Tx) error {
		var e error
		rows, e = readT3Projections(ctx, tx, root)
		return e
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}
func readT3Projections(ctx context.Context, tx *sql.Tx, root string) ([]object, error) {
	var err error
	for _, t := range []string{"projection_threads", t3v2 + "threads", t3v2 + "subagents", t3v2 + "provider_threads", "projection_thread_sessions"} {
		var k string
		if e := tx.QueryRowContext(ctx, "SELECT type FROM sqlite_schema WHERE name=?", t).Scan(&k); e != nil || k != "table" {
			return nil, errors.New("t3code_thread_projection_unavailable")
		}
	}
	// Machine policy can change provider settings. Avoid touching machine
	// configuration for non-OpenCode records; evaluate it once when needed.
	var checked, allowed bool
	policyOK := func() bool {
		if !checked {
			checked = true
			allowed = t3PolicyAllows()
		}
		return allowed
	}
	settings := t3Settings(root)
	records := map[string]object{}
	for _, table := range []string{"projection_threads", t3v2 + "threads"} {
		extra := ""
		current := table != "projection_threads"
		if current {
			extra = `, default_provider,provider_instance_id,json_type(payload_json,'$.linkOrigin') AS link_origin,
            json_extract(payload_json,'$.delegatedFrom.environmentId') AS parent_env,
            json_extract(payload_json,'$.delegatedFrom.threadId') AS parent_thread`
		}
		err = projectedRows(ctx, tx, "SELECT thread_id,project_id,archived_at,deleted_at"+extra+" FROM "+table+" ORDER BY thread_id", func(row object) error {
			if !t3ID(row["thread_id"], false) {
				return errUnverified
			}
			thread := str(row["thread_id"])
			delete(row, "thread_id")
			r := records[thread]
			if r == nil {
				r = object{"record_id": thread, "projections": []any{}, "provider_references": []any{}}
				records[thread] = r
			}
			if current {
				if str(row["link_origin"]) == "object" {
					r["peer_link_origin_present"] = true
				}
				delete(row, "link_origin")
				parent, env := row["parent_thread"], row["parent_env"]
				delete(row, "parent_thread")
				delete(row, "parent_env")
				if parent != nil || env != nil {
					if !t3ID(parent, false) || !t3ID(env, false) {
						return errUnverified
					}
					r["delegated_from"] = object{"environment_id": env, "thread_id": parent}
				}
				instance := str(row["provider_instance_id"])
				driver := str(row["default_provider"])
				if instance == "" {
					instance = driver
				}
				if route := openCodeRoute(settings, instance, driver, policyOK); route != "" {
					r["opencode_configured_route"] = route
				}
			}
			row["table"] = table
			r["projections"] = append(r["projections"].([]any), row)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	err = projectedRows(ctx, tx, `SELECT thread_id,subagent_id,json_extract(payload_json,'$.remoteChild.environmentId') AS environment_id,
        json_extract(payload_json,'$.remoteChild.threadId') AS child_id FROM orchestration_v2_projection_subagents
        WHERE json_type(payload_json,'$.remoteChild')='object' ORDER BY thread_id,subagent_id`, func(row object) error {
		r := records[str(row["thread_id"])]
		if r == nil || !t3ID(row["subagent_id"], false) || !t3ID(row["environment_id"], false) || !t3ID(row["child_id"], false) {
			return errUnverified
		}
		tasks, _ := r["remote_children"].([]any)
		r["remote_children"] = append(tasks, object{"task_id": row["subagent_id"], "environment_id": row["environment_id"], "thread_id": row["child_id"]})
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = projectedRows(ctx, tx, `SELECT provider_thread_id,thread_id,provider,driver,provider_instance_id,
        json_extract(payload_json,'$.nativeThreadRef.driver') AS native_driver,
        json_extract(payload_json,'$.nativeThreadRef.nativeId') AS native_id,
        json_extract(payload_json,'$.nativeThreadRef.strength') AS native_strength
        FROM orchestration_v2_projection_provider_threads ORDER BY provider_thread_id`, func(row object) error {
		r := records[str(row["thread_id"])]
		if r == nil || !t3ID(row["provider_thread_id"], false) || !t3ID(row["thread_id"], false) {
			return errUnverified
		}
		driver := str(row["driver"])
		if driver == "" {
			driver = str(row["provider"])
		}
		if row["native_id"] != nil {
			native := str(row["native_id"])
			if str(row["native_driver"]) != driver || driver == "pi" && hostfs.Local(native) == "" || driver != "pi" && !t3ID(row["native_id"], false) {
				return errUnverified
			}
		}
		ref := object{"provider": driver, "instance_id": row["provider_instance_id"], "locator": row["native_id"], "kind": "nativeThreadRef", "strength": row["native_strength"]}
		if route := openCodeRoute(settings, str(row["provider_instance_id"]), driver, policyOK); route != "" {
			ref["opencode_configured_route"] = route
		}
		r["provider_references"] = append(r["provider_references"].([]any), ref)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = projectedRows(ctx, tx, `SELECT thread_id,provider_name,provider_thread_id,provider_session_id FROM projection_thread_sessions ORDER BY thread_id`, func(row object) error {
		r := records[str(row["thread_id"])]
		if r == nil {
			return errUnverified
		}
		for _, k := range []string{"provider_thread_id", "provider_session_id"} {
			v := row[k]
			if v == nil {
				continue
			}
			if !t3ID(v, false) {
				return errUnverified
			}
			r["provider_references"] = append(r["provider_references"].([]any), object{"provider": row["provider_name"], "kind": k, "locator": v})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(records))
	for k := range records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	list := make([]object, 0, len(keys))
	for _, key := range keys {
		list = append(list, records[key])
	}
	return list, nil
}
