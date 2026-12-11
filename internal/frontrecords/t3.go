package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
	"path/filepath"
	"regexp"
	"strings"
)

const v2 = "orchestration_v2_projection_"

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/%-]{0,255}$`)

type t3data struct {
	version                string
	projects               map[string]string
	copies, refs           map[string][]doc
	anti                   map[string]bool
	engines                map[string]bool
	msg, legacy, schedules map[string]int64
	peers                  int64
}

func query(ctx context.Context, tx *sql.Tx, q string, visit func(doc) error, args ...any) error {
	rs, e := tx.QueryContext(ctx, q, args...)
	if e != nil {
		return e
	}
	defer rs.Close()
	cols, e := rs.Columns()
	if e != nil {
		return e
	}
	n, bytes := 0, 0
	for rs.Next() {
		n++
		if n > 20000 {
			return errors.New("t3code_inventory_budget_exceeded")
		}
		v := make([]any, len(cols))
		to := make([]any, len(cols))
		for j := range v {
			to[j] = &v[j]
		}
		if e = rs.Scan(to...); e != nil {
			return e
		}
		m := doc{}
		for j, k := range cols {
			if s, ok := v[j].(string); ok {
				bytes += len(s)
				if len(s) > 1<<20 || bytes > 64<<20 {
					return errors.New("t3code_inventory_budget_exceeded")
				}
			}
			m[k] = v[j]
		}
		if e = visit(m); e != nil {
			return e
		}
	}
	return rs.Err()
}
func displayTitle(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	for _, m := range []string{"transcript start", "the following is the codex agent history", ">>> approval request", "reviewed codex session id:"} {
		if strings.Contains(strings.ToLower(s), m) {
			return "Automatic review record"
		}
	}
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 240 {
		return string(r[:239]) + "…"
	}
	return string(r)
}
func (d *t3data) read(ctx context.Context, tx *sql.Tx, source string, titles bool) error {
	var e error
	if d.version, e = t3binding.InventoryVersion(ctx, tx); e != nil {
		return errors.New("t3code_schema_unverified")
	}
	if e := query(ctx, tx, "SELECT project_id,workspace_root FROM projection_projects ORDER BY project_id", func(m doc) error {
		id := text(m["project_id"])
		if !validID.MatchString(id) {
			return errors.New("t3code_identifier_invalid")
		}
		d.projects[id] = text(m["workspace_root"])
		return nil
	}); e != nil {
		return e
	}
	extra := ""
	if titles {
		extra = ",title"
	}
	for _, t := range []struct{ table, version, fields string }{{"projection_threads", "v1", "worktree_path,"}, {v2 + "threads", "v2", `default_provider,provider_instance_id,json_extract(payload_json,'$.worktreePath') AS worktree_path,json_extract(payload_json,'$.lineage.parentThreadId') AS parent_thread_id,json_extract(payload_json,'$.lineage.relationshipToParent') AS parent_relationship,`}} {
		q := "SELECT thread_id,project_id," + t.fields + "created_at,updated_at,archived_at,deleted_at" + extra + " FROM " + t.table + " ORDER BY thread_id"
		e := query(ctx, tx, q, func(m doc) error {
			id, project := text(m["thread_id"]), text(m["project_id"])
			if !validID.MatchString(id) || (m["parent_thread_id"] != nil && !validID.MatchString(text(m["parent_thread_id"]))) {
				return errors.New("t3code_identifier_invalid")
			}
			if _, ok := d.projects[project]; !ok {
				return errors.New("t3code_project_reference_unresolved")
			}
			m["version"] = t.version
			if titles {
				m["title"] = displayTitle(text(m["title"]))
			}
			d.copies[id] = append(d.copies[id], compact(m))
			if v := text(m["default_provider"]); v != "" {
				d.engines[engine("t3code", v)] = true
			}
			return nil
		})
		if e != nil {
			return e
		}
	}
	notOrphan := func(id string) error {
		if len(d.copies[id]) == 0 {
			return errors.New("t3code_orphan_projection_present")
		}
		return nil
	}
	for _, t := range []struct {
		legacy bool
		q      string
	}{{false, `SELECT provider_thread_id,thread_id,provider,driver,provider_instance_id,status,json_extract(payload_json,'$.nativeThreadRef.driver') AS native_driver,json_extract(payload_json,'$.nativeThreadRef.nativeId') AS native_id,json_extract(payload_json,'$.nativeThreadRef.strength') AS native_strength FROM orchestration_v2_projection_provider_threads ORDER BY provider_thread_id`}, {true, "SELECT thread_id,provider_name,provider_thread_id,provider_session_id,status FROM projection_thread_sessions ORDER BY thread_id"}} {
		e := query(ctx, tx, t.q, func(m doc) error {
			id := text(m["thread_id"])
			if e := notOrphan(id); e != nil {
				return e
			}
			provider := text(m["driver"])
			if provider == "" {
				provider = text(m["provider"])
			}
			if t.legacy {
				provider = text(m["provider_name"])
			}
			d.engines[engine("t3code", provider)] = true
			if provider == "antigravity" {
				d.anti[id] = true
			}
			if t.legacy {
				for _, k := range []string{"provider_thread_id", "provider_session_id"} {
					if m[k] == nil {
						continue
					}
					value := text(m[k])
					if !validID.MatchString(value) {
						return errors.New("t3code_identifier_invalid")
					}
					key := sha(python([]any{source, id, k, value}, true))
					d.refs[id] = append(d.refs[id], reference("t3code", source, id, provider, "projection_thread_sessions/"+k, value, "id", key))
				}
				return nil
			}
			physical := text(m["provider_thread_id"])
			if !validID.MatchString(physical) {
				return errors.New("t3code_identifier_invalid")
			}
			if m["native_id"] == nil {
				return nil
			}
			value := text(m["native_id"])
			if text(m["native_driver"]) != provider {
				return errors.New("t3code_provider_reference_conflict")
			}
			kind := "id"
			if provider == "pi" {
				kind = "path"
				if hostfs.Local(value) == "" {
					return errors.New("t3code_native_path_invalid")
				}
			} else if !validID.MatchString(value) {
				return errors.New("t3code_identifier_invalid")
			}
			key := sha(python([]any{source, m}, true))
			d.refs[id] = append(d.refs[id], reference("t3code", source, id, provider, v2+"provider_threads/"+physical, value, kind, key))
			return nil
		})
		if e != nil {
			return e
		}
	}
	for _, q := range []struct {
		table string
		to    map[string]int64
		known bool
	}{{v2 + "messages", d.msg, true}, {"projection_thread_messages", d.legacy, true}, {"scheduled_tasks", d.schedules, false}} {
		e := query(ctx, tx, "SELECT thread_id,count(*) AS n FROM "+q.table+" WHERE thread_id IS NOT NULL GROUP BY thread_id", func(row doc) error {
			id := text(row["thread_id"])
			if q.known {
				if e := notOrphan(id); e != nil {
					return e
				}
			}
			q.to[id], _ = row["n"].(int64)
			return nil
		})
		if e != nil {
			return e
		}
	}
	return tx.QueryRowContext(ctx, "SELECT count(*) FROM peer_environment_links").Scan(&d.peers)
}
func (i *inventory) readT3(root string, titles bool) {
	source := filepath.Join(root, "userdata", "statev2.sqlite")
	d := t3data{projects: map[string]string{}, copies: map[string][]doc{}, refs: map[string][]doc{}, anti: map[string]bool{}, engines: map[string]bool{}, msg: map[string]int64{}, legacy: map[string]int64{}, schedules: map[string]int64{}}
	e := native.ReadOnlySQLite(root, source, func(ctx context.Context, tx *sql.Tx) error {
		if err := d.read(ctx, tx, source, titles); err != nil {
			return err
		}
		if i.binding == nil || i.binding.databaseOnly || titles {
			return nil
		}
		return d.bind(ctx, tx, source, i.binding)
	})
	if e != nil {
		msg := e.Error()
		if !strings.HasPrefix(msg, "t3code_") && !strings.HasPrefix(msg, "antigravity_cli_") {
			msg = "t3code_database_unreadable"
		}
		i.issue(root, source, msg, true)
		i.engines["unknown"] = true
		return
	}
	if len(d.engines) == 0 {
		i.engines["unknown"] = true
	}
	for en := range d.engines {
		i.engines[en] = true
	}
	for _, id := range sorted(d.copies) {
		copies := d.copies[id]
		ens := map[string]bool{}
		cwds := map[string]bool{}
		sub := false
		anti := d.anti[id]
		for _, r := range d.refs[id] {
			ens[text(r["engine"])] = true
		}
		for _, snap := range copies {
			path := text(snap["worktree_path"])
			if path == "" {
				path = d.projects[text(snap["project_id"])]
			}
			cwds[path] = true
			sub = sub || snap["parent_relationship"] == "subagent"
			anti = anti || snap["default_provider"] == "antigravity"
		}
		if len(ens) == 0 {
			for _, snap := range copies {
				if name := text(snap["default_provider"]); name != "" {
					ens[engine("t3code", name)] = true
				}
			}
		}
		if anti {
			delete(ens, "unknown")
			ens["unsupported:antigravity"] = true
		}
		if len(ens) == 0 {
			ens["unknown"] = true
		}
		cwd := ""
		if len(cwds) == 1 {
			v := sorted(cwds)[0]
			if hostfs.Local(v) != "" {
				cwd = v
			}
		}
		for _, en := range sorted(ens) {
			i.engines[en] = true
			md := doc{"scope": "database_metadata", "version": d.version, "snapshots": copies, "message_count": d.msg[id], "legacy_message_count": d.legacy[id], "scheduled_task_count": d.schedules[id], "peer_environment_count": d.peers, "coverage": doc{"native_root_verified": false, "full_record_closure": false, "remote_delete": false}}
			if d.version == "0.1.8-nightly.20261107.4301" {
				md["upstream_commit"] = "4cb6945dc60ed03f567dc5daafd083e52308e82b"
			}
			if en == "unsupported:antigravity" && anti {
				md["provider_backend_family_hint"] = "antigravity-acp"
				md["native_cleanup_status"] = "requires_t3code_binding"
			}
			i.rows = append(i.rows, target{id: id, engine: en, root: root, cwd: cwd, kind: "t3code_thread", sub: sub, refs: d.refs[id], blockers: []string{"t3code_full_cleanup_unverified"}, metadata: md})
		}
	}
}
