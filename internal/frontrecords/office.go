package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

// This digest covers all 81 ordered DDL rows in the frozen QwenWork CN 1.2.5
// office_schemas.json. A secondary or virtual table edit changes the contract.
const officeSchema = "c45896fabc6f5db551729e1428da65c8a25561bcb3d784270e883884106eabfa"

var officeID = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$")
var sdkID = regexp.MustCompile("^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$")

func officeDefaults(o options) ([]string, error) {
	base := last(o, "appdata")
	if base == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return nil, e
		}
		switch runtime.GOOS {
		case "windows":
			base = os.Getenv("APPDATA")
			if base == "" {
				base = filepath.Join(home, "AppData", "Roaming")
			}
		case "darwin":
			base = filepath.Join(home, "Library", "Application Support")
		default:
			base = os.Getenv("XDG_CONFIG_HOME")
			if base == "" {
				base = filepath.Join(home, ".config")
			}
		}
	}
	if hostfs.Local(base) == "" {
		return nil, errors.New("office_local_root_unproven")
	}
	roots := []string{}
	for _, name := range []string{"QwenWorkCN", "QwenWorkCNDev", "QwenWorkCNCanary"} {
		root := filepath.Join(base, name)
		if hostfs.NewProbe().Inspect(root, "QwenWork CN profile", "dir").Status != "missing" {
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		roots = append(roots, filepath.Join(base, "QwenWorkCN"))
	}
	return roots, nil
}

func officeSDK(root string, ids map[string]bool) (map[string][]doc, error) {
	artifacts := map[string][]doc{}
	if hostfs.Local(root) == "" {
		return nil, errors.New("office_local_root_unproven")
	}
	seen := 0
	sessionIDs := sorted(ids)
	for _, sid := range sessionIDs {
		if !sdkID.MatchString(sid) {
			return nil, errors.New("office_sdk_identity_unverified")
		}
	}
	for _, family := range []string{"projects", "file-history", "tmp", "logs/sessions"} {
		base := filepath.Join(root, filepath.FromSlash(family))
		probe := hostfs.NewProbe()
		switch probe.Inspect(base, "SDK family", "dir").Status {
		case "missing":
			continue
		case "present":
		default:
			return nil, errors.New("office_path_redirected")
		}
		parents := []string{base}
		if family != "file-history" {
			parents = probe.Children(base, "SDK namespace", 20000-seen)
			if len(probe.Issues) > 0 {
				return nil, errors.New("office_sdk_inventory_budget_exceeded")
			}
			seen += len(parents)
		}
		for _, parent := range parents {
			if hostfs.NewProbe().Inspect(parent, "SDK namespace", "dir").Info == nil {
				return nil, errors.New("office_path_redirected")
			}
			for _, sid := range sessionIDs {
				names := []string{sid}
				if family == "projects" {
					names = []string{sid + ".jsonl", sid}
				}
				if family == "tmp" {
					names = []string{sid, filepath.Join("logs", "session-"+sid+".jsonl"), filepath.Join("tool-outputs", "session-"+sid)}
				}
				for _, name := range names {
					seen++
					if seen > 20000 {
						return nil, errors.New("office_sdk_inventory_budget_exceeded")
					}
					p := filepath.Join(parent, name)
					v := hostfs.NewProbe().Inspect(p, "SDK filename", "")
					if v.Status == "missing" {
						continue
					}
					if v.Info == nil {
						return nil, errors.New("office_path_redirected")
					}
					kind := "file"
					if v.Info.IsDir() {
						kind = "directory"
					} else if !v.Info.Mode().IsRegular() {
						return nil, errors.New("office_path_redirected")
					}
					artifacts[sid] = append(artifacts[sid], doc{"family": family, "path": p, "kind": kind})
				}
			}
		}
	}
	return artifacts, nil
}

type officeChat struct {
	row                           doc
	children                      []doc
	messages, cloud, runs, nudges int64
	turns                         int64
}
type officeData struct {
	current         bool
	projects        map[string]string
	chats           map[string]*officeChat
	owners          map[string]string
	sessionIDs      map[string]bool
	referenceErrors []string
}

func officeDDL(ctx context.Context, tx *sql.Tx) error {
	ddl := [][]any{}
	if e := query(ctx, tx, "SELECT type,name,tbl_name,sql FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,name", func(row doc) error {
		ddl = append(ddl, []any{row["type"], row["name"], row["tbl_name"], row["sql"]})
		return nil
	}); e != nil {
		return e
	}
	if sha(python(ddl, true)) != officeSchema {
		return errors.New("office_schema_unverified")
	}
	return nil
}
func (d *officeData) read(ctx context.Context, tx *sql.Tx) error {
	if e := officeDDL(ctx, tx); e != nil {
		if e.Error() != "office_schema_unverified" {
			return e
		}
		if e = officeCurrentSchema(ctx, tx); e != nil {
			return e
		}
		d.current = true
	}
	var one int
	var e error
	if !d.current {
		e = tx.QueryRowContext(ctx, "SELECT 1 FROM pragma_foreign_key_check LIMIT 1").Scan(&one)
		if e == nil {
			return errors.New("office_relations_inconsistent")
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
	}
	if e = query(ctx, tx, "SELECT id,path FROM projects ORDER BY id", func(row doc) error {
		id := text(row["id"])
		if !officeID.MatchString(id) {
			return errors.New("office_metadata_identity_invalid")
		}
		d.projects[id] = text(row["path"])
		return nil
	}); e != nil {
		return e
	}
	chatFields := "id,project_id,created_at,updated_at,archived_at,deleted_at,worktree_path"
	if d.current {
		chatFields += ",identity_key,session_namespace"
	}
	if e = query(ctx, tx, "SELECT "+chatFields+" FROM chats ORDER BY id", func(row doc) error {
		id := text(row["id"])
		if !officeID.MatchString(id) {
			return errors.New("office_metadata_identity_invalid")
		}
		if _, ok := d.projects[text(row["project_id"])]; !ok && !(d.current && row["project_id"] == nil) {
			return errors.New("office_relations_inconsistent")
		}
		if !officeTimestamps(row, "created_at", "updated_at", "archived_at", "deleted_at") {
			return errors.New("office_metadata_shape_invalid")
		}
		if d.current && (row["identity_key"] != nil && text(row["identity_key"]) == "" || text(row["session_namespace"]) == "") {
			return errors.New("office_metadata_shape_invalid")
		}
		d.chats[id] = &officeChat{row: row, children: []doc{}}
		return nil
	}); e != nil {
		return e
	}
	if e = query(ctx, tx, "SELECT id,chat_id,session_id,mode,created_at,updated_at,(stream_id IS NOT NULL AND stream_id<>'') AS stream_active FROM sub_chats ORDER BY id", func(row doc) error {
		id, cid, sid := text(row["id"]), text(row["chat_id"]), text(row["session_id"])
		if !officeID.MatchString(id) || !officeID.MatchString(text(row["mode"])) || row["session_id"] != nil && !officeID.MatchString(sid) {
			return errors.New("office_metadata_identity_invalid")
		}
		c := d.chats[cid]
		if c == nil {
			return errors.New("office_relations_inconsistent")
		}
		if !officeTimestamps(row, "created_at", "updated_at") {
			return errors.New("office_metadata_shape_invalid")
		}
		d.owners[id] = cid
		if sid != "" {
			d.sessionIDs[sid] = true
		}
		row["stream_active"] = row["stream_active"] != int64(0)
		c.children = append(c.children, compact(row))
		return nil
	}); e != nil {
		return e
	}
	for _, q := range []struct {
		sql   string
		cloud bool
	}{
		{"SELECT chat_id,sub_chat_id,count(*) AS n FROM messages GROUP BY chat_id,sub_chat_id", false},
		{"SELECT chat_id,sub_chat_id,count(*) AS n FROM rc_session_mappings GROUP BY chat_id,sub_chat_id", true},
	} {
		if e = query(ctx, tx, q.sql, func(row doc) error {
			id := text(row["chat_id"])
			c := d.chats[id]
			if c == nil || d.owners[text(row["sub_chat_id"])] != id {
				return errors.New("office_relations_inconsistent")
			}
			n, _ := row["n"].(int64)
			if q.cloud {
				c.cloud += n
			} else {
				c.messages += n
			}
			return nil
		}); e != nil {
			return e
		}
	}
	unassignedNudge, unassignedTask := false, false
	nudgeOwners := map[string]map[string]bool{}
	for child, owner := range d.owners {
		keys := []string{child}
		if len(child) > 8 {
			keys = append(keys, child[:8])
		}
		for _, key := range keys {
			if nudgeOwners[key] == nil {
				nudgeOwners[key] = map[string]bool{}
			}
			nudgeOwners[key][owner] = true
		}
	}
	if e = query(ctx, tx, "SELECT sub_chat_id,count(*) AS n FROM nudge_logs GROUP BY sub_chat_id", func(row doc) error {
		if row["sub_chat_id"] == nil {
			return nil
		}
		owners := nudgeOwners[text(row["sub_chat_id"])]
		if len(owners) == 0 {
			unassignedNudge = true
		}
		for id := range owners {
			n, _ := row["n"].(int64)
			d.chats[id].nudges += n
		}
		return nil
	}); e != nil {
		return e
	}
	if e = query(ctx, tx, "SELECT chat_id,sub_chat_id,count(*) AS n FROM task_run_logs GROUP BY chat_id,sub_chat_id", func(row doc) error {
		chat, child := text(row["chat_id"]), text(row["sub_chat_id"])
		owner := d.owners[child]
		if row["chat_id"] != nil && d.chats[chat] == nil || row["sub_chat_id"] != nil && (owner == "" || chat != "" && chat != owner) {
			unassignedTask = true
		}
		n, _ := row["n"].(int64)
		if c := d.chats[chat]; c != nil {
			c.runs += n
		}
		if owner != "" && owner != chat {
			d.chats[owner].runs += n
		}
		return nil
	}); e != nil {
		return e
	}
	if unassignedNudge {
		d.referenceErrors = append(d.referenceErrors, "office_nudge_references_unresolved")
	}
	if unassignedTask {
		d.referenceErrors = append(d.referenceErrors, "office_task_run_references_unresolved")
	}
	if d.current {
		return query(ctx, tx, "SELECT chat_id,sub_chat_id,count(*) AS n FROM agent_turn_inputs GROUP BY chat_id,sub_chat_id", func(row doc) error {
			chat, sub := text(row["chat_id"]), text(row["sub_chat_id"])
			if d.chats[chat] == nil || sub != "" && d.owners[sub] != chat {
				return errors.New("office_relations_inconsistent")
			}
			d.chats[chat].turns += row["n"].(int64)
			return nil
		})
	}
	return nil
}
func officeTimestamps(row doc, fields ...string) bool {
	for _, k := range fields {
		if row[k] != nil {
			if _, ok := row[k].(int64); !ok {
				return false
			}
		}
	}
	return true
}
func (i *inventory) readOffice(root, sdk string, explicitSDK bool) {
	i.engines["qwenwork"] = true
	sources, err := officeSourceSet(root)
	if err != nil {
		i.issue(root, root, err.Error(), true)
		return
	}
	first := len(i.rows)
	for _, name := range []string{"data/agents.db", "data/agents.identity-v2.db"} {
		if sources[name] == nil && (name != "data/agents.db" || sources["data/agents.identity-v2.db"] != nil) {
			continue
		}
		i.readOfficeSource(root, sdk, explicitSDK, filepath.Join(root, filepath.FromSlash(name)), sources)
	}
	after, err := officeSourceSet(root)
	if err != nil || string(python(sources, true)) != string(python(after, true)) {
		i.rows = i.rows[:first]
		i.issue(root, root, "office_identity_sources_changed", true)
	}
}

func (i *inventory) readOfficeSource(root, sdk string, explicitSDK bool, source string, sources doc) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := source + suffix
		v := hostfs.NewProbe().Inspect(path, "Office SQLite member", "file")
		if v.Status == "missing" {
			continue
		}
		if v.Info == nil {
			i.issue(root, source, "office_path_redirected_or_unreadable", true)
			return
		}
		identity, ok := hostfs.Identity(path, v.Info)
		if !ok || identity.Links != 1 {
			i.issue(root, source, "office_database_file_alias_unverified", true)
			return
		}
	}
	d := officeData{projects: map[string]string{}, chats: map[string]*officeChat{}, owners: map[string]string{}, sessionIDs: map[string]bool{}}
	e := native.ReadOnlySQLite(root, source, d.read)
	if e != nil {
		code := e.Error()
		if strings.Contains(code, "budget_exceeded") {
			code = "office_inventory_budget_exceeded"
		}
		if !strings.HasPrefix(code, "office_") {
			code = "office_inventory_unreadable"
		}
		i.issue(root, source, code, true)
		return
	}
	qualified := d.current || len(sources) > 1 || filepath.Base(source) == "agents.identity-v2.db"
	artifacts := map[string][]doc{}
	if explicitSDK || !qualified {
		artifacts, e = officeSDK(sdk, d.sessionIDs)
	}
	if e != nil {
		i.issue(root, source, e.Error(), true)
	}
	for _, code := range d.referenceErrors {
		i.issue(root, source, code, false)
	}
	complete := e == nil && len(d.referenceErrors) == 0 && !qualified
	for _, id := range sorted(d.chats) {
		c := d.chats[id]
		r := c.row
		cwd := text(r["worktree_path"])
		if cwd == "" {
			cwd = d.projects[text(r["project_id"])]
		}
		if hostfs.Local(cwd) == "" {
			cwd = ""
		}
		t := target{id: id, engine: "qwenwork", root: root, cwd: cwd, kind: "office_chat"}
		if qualified {
			t.database = source
		}
		if c.cloud > 0 {
			t.class = "partial_remote"
			t.blockers = []string{"office_remote_session_requires_remote_contract"}
		}
		life := "unknown"
		if r["deleted_at"] != nil {
			life = "deleted"
		}
		key := sha(python([]string{"qwenwork", source, id}, true))
		t.refs = []doc{{"client": "qwenwork", "source": source, "frontend_id": id, "native_id": id, "raw_backend": "qwenwork", "engine": "qwenwork", "binding_key": key,
			"native_record": doc{"store": t.store("qwenwork"), "record_id": id, "kind": t.kind, "value": t.key("qwenwork")}, "kind": "current", "lifecycle": life, "source_locator": "chats/id/" + id, "evidence_complete": complete, "host": "local", "path_namespace": "local"}}
		paths := []doc{}
		for _, child := range c.children {
			paths = append(paths, artifacts[text(child["session_id"])]...)
		}
		t.metadata = compact(doc{"schema_version": "1.2.5", "edition": "CN", "created_at": r["created_at"], "updated_at": r["updated_at"], "archived_at": r["archived_at"], "deleted_at": r["deleted_at"], "sub_chats": c.children,
			"message_count": c.messages, "message_count_scope": "normalized_messages_table", "cloud_reference_count": c.cloud, "task_run_count": c.runs, "nudge_count": c.nudges, "sdk_root": sdk, "sdk_artifacts": paths,
			"coverage": doc{"scope": "database_metadata_and_known_sdk_paths", "message_bodies_read": false, "full_record_closure": false, "closure_validation": "delete_plan_required", "cloud_delete": false,
				"preserved_shared_data": []string{"global_input_history", "global_logs", "shared_memories", "generated_outputs", "account_settings"}}})
		if qualified {
			t.blockers = append(t.blockers, "office_identity_account_and_app_store_unverified")
			delete(t.refs[0], "native_record")
			delete(t.refs[0], "native_id")
			t.refs[0]["kind"] = "database_chat"
			t.metadata["database_path"] = source
			t.metadata["physical_sources"] = sources
			t.metadata["account_binding"] = "unverified"
			t.metadata["coverage"].(doc)["scope"] = "physical_chat_database_metadata"
			t.metadata["coverage"].(doc)["sdk_owner_verified"] = false
			if !explicitSDK {
				delete(t.metadata, "sdk_root")
			}
			if d.current {
				delete(t.metadata, "schema_version")
				t.metadata["metadata_contract"] = "QwenWork CN chat columns"
				t.metadata["turn_input_count"] = c.turns
				t.metadata["chat_scope_sha256"] = sha(python([]any{r["identity_key"], r["session_namespace"]}, true))
				owner := officeOwner(text(r["identity_key"]))
				if owner != "" {
					t.metadata["account_binding"] = "historical_chat_identity"
					t.metadata["owner_sha256"] = owner
					t.metadata["session_namespace"] = r["session_namespace"]
				}
				if explicitSDK {
					dirs := officeAppDirectories(sdk, text(r["identity_key"]))
					if app, err := officeAppRoot(root, sdk, owner); err == nil {
						t.metadata["identity_app_data"] = app
						if !slices.Contains(dirs, app) {
							dirs = append(dirs, app)
						}
					}
					t.metadata["app_data_candidates"] = dirs
				}
			}
		}
		i.rows = append(i.rows, t)
	}
}
