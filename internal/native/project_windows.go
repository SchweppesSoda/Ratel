package native

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const projectWriter = "ratel.native-project.v1"

type localProject struct{ ID, Root, Home, Mapped string }

func init() { projectInventory = localEnvironments }

func localEnvironments(home string) []doc {
	raw, e := body(filepath.Join(home, desktopStates[0]), 16<<20)
	if e != nil {
		return nil
	}
	v, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return []doc{{"issue": "invalid_desktop_state"}}
	}
	d, _ := v.(doc)
	items, _ := d["local-projects"].(doc)
	var out []doc
	for _, id := range keys(items) {
		r, _ := items[id].(doc)
		paths, _ := r["rootPaths"].([]any)
		if !IsThreadID(id) || r["id"] != id || len(paths) != 1 || hostfs.Local(str(paths[0])) == "" {
			out = append(out, doc{"issue": "unsupported_registration"})
			continue
		}
		out = append(out, doc{"project_id": id, "root": paths[0], "kind": "local_environment"})
	}
	return out
}

func (p localProject) absent() error {
	if !IsThreadID(p.ID) || hostfs.Local(p.Root) == "" || p.Root == filepath.Dir(p.Root) {
		return unproven
	}
	if _, e := directoryEvidence(filepath.Dir(p.Root)); e != nil {
		return e
	}
	if _, e := os.Lstat(p.Root); !errors.Is(e, os.ErrNotExist) {
		return errors.New("project directory exists or is unavailable")
	}
	return ReadOnlySQLite(p.Home, filepath.Join(p.Home, "state_5.sqlite"), func(ctx context.Context, tx *sql.Tx) error {
		for _, table := range []string{"threads", "projects", "project_roots"} {
			if ok, e := plainTable(ctx, tx, table); e != nil || !ok {
				return unproven
			}
		}
		var hit bool
		if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE lower(id) IN (?,?) UNION ALL SELECT 1 FROM project_roots WHERE lower(project_id) IN (?,?) UNION ALL SELECT 1 FROM threads WHERE lower(project_id) IN (?,?) OR lower(id) IN (?,?))", p.ID, p.Mapped, p.ID, p.Mapped, p.ID, p.Mapped, p.ID, p.Mapped).Scan(&hit); e != nil || hit {
			return errors.New("project or thread database binding unresolved")
		}
		rows, e := tx.QueryContext(ctx, "SELECT path FROM project_roots UNION ALL SELECT cwd FROM threads")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var path string
			if rows.Scan(&path) != nil {
				return unproven
			}
			if projectPath(path, p.Root) {
				return errors.New("native working directory still used")
			}
		}
		return rows.Err()
	})
}
func projectPath(path, root string) bool {
	path = filepath.Clean(strings.TrimPrefix(filepath.FromSlash(path), "\\\\"+"?\\"))
	rel, e := filepath.Rel(root, path)
	return e == nil && filepath.IsLocal(rel)
}

// Unknown structural references fail closed. Do not interpret embedded
// prose or search it for project names.
func (p localProject) references(v any) bool {
	switch x := v.(type) {
	case doc:
		for k, u := range x {
			if k == "prompt-history" || k == "thread-descriptions-v1" {
				continue
			}
			if p.references(k) || p.references(u) {
				return true
			}
		}
	case []any:
		for _, u := range x {
			if p.references(u) {
				return true
			}
		}
	case string:
		if strings.EqualFold(x, p.ID) || p.Mapped != "" && strings.EqualFold(x, p.Mapped) || filepath.IsAbs(x) && projectPath(x, p.Root) {
			return true
		}
		if strings.HasPrefix(x, "[") || strings.Contains(x, ":") {
			for _, id := range desktopUUID.FindAllString(strings.ToLower(x), -1) {
				if id == p.ID || id == p.Mapped {
					return true
				}
			}
		}
	}
	return false
}
func (p localProject) edit(d doc, atoms bool) error {
	for k, v := range d {
		m, _ := v.(doc)
		switch {
		case !atoms && k == "app-server-project-id-by-legacy-project-id-by-host":
			local, _ := m["local:"+p.Home].(doc)
			if id, ok := local[p.ID]; ok {
				if id != p.Mapped {
					return unproven
				}
				delete(local, p.ID)
			}
		case !atoms && (k == "selected-project" || strings.HasPrefix(k, "electron-owner-value:selected-project:")):
			if m["type"] == "local" && m["projectId"] == p.ID && len(m) == 2 {
				delete(d, k)
			}
		case !atoms && (k == "electron-persisted-atom-state" || strings.HasPrefix(k, "electron-owner-atoms:")):
			if e := p.edit(m, true); e != nil {
				return e
			}
		case !atoms && k == "project-order" || atoms && k == "unified-sidebar-project-order-v1":
			if a, ok := v.([]any); ok {
				d[k] = slices.DeleteFunc(a, func(x any) bool {
					return !atoms && x == p.ID || atoms && (x == "codex:project:"+p.ID || x == "chatgpt:project:"+p.ID)
				})
			}
		case atoms && (k == "sidebar-project-expanded-v1-codex:"+p.ID || k == "sidebar-project-expanded-v1-chatgpt:"+p.ID):
			if _, ok := v.(bool); ok {
				delete(d, k)
			}
		case atoms && (k == "new-task-project-by-computer" || k == "new-task-execution-by-account-project"):
			for key, item := range m {
				var parts []string
				if json.Unmarshal([]byte(key), &parts) != nil || len(parts) != 3 {
					continue
				}
				if k == "new-task-project-by-computer" && parts[2] == "local" && item == p.ID || k == "new-task-execution-by-account-project" && parts[2] == p.ID {
					delete(m, key)
				}
			}
		case !atoms && strings.HasPrefix(k, "electron-owner-value:thread-writable-roots:") && digestName.MatchString(strings.TrimPrefix(k, "electron-owner-value:thread-writable-roots:")):
			// Only remove this exact missing directory from orphaned path lists.
			// A surviving thread may still own a grant independently of the project.
			for thread, value := range m {
				paths, ok := value.([]any)
				if !ok || !IsThreadID(thread) {
					continue
				}
				before := len(paths)
				paths = slices.DeleteFunc(paths, func(item any) bool { x, ok := item.(string); return ok && strings.EqualFold(x, p.Root) })
				if before == len(paths) {
					continue
				}
				if e := ReadOnlySQLite(p.Home, filepath.Join(p.Home, "state_5.sqlite"), func(ctx context.Context, tx *sql.Tx) error {
					var found bool
					if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM threads WHERE id=?)", thread).Scan(&found); err != nil || found {
						return unproven
					}
					return nil
				}); e != nil {
					return e
				}
				if len(paths) == 0 {
					delete(m, thread)
				} else {
					m[thread] = paths
				}
			}
		case k == "composer-mode-by-project:"+canonical([]string{"local", p.Root}):
			delete(d, k)
		}
	}
	if p.references(d) {
		return errors.New("unclassified Desktop project binding")
	}
	return nil
}
func (p localProject) settings(ctx context.Context, db *sql.DB) (map[string]int, error) {
	if e := desktopSettingsSchema(ctx, db); e != nil {
		return nil, e
	}
	rows, e := db.QueryContext(ctx, "SELECT scope,key,value FROM settings ORDER BY scope,key")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var edits []desktopSettingEdit
	for rows.Next() {
		var scope, k, value string
		if rows.Scan(&scope, &k, &value) != nil {
			return nil, unproven
		}
		if k == "prompt-history" || k == "thread-descriptions-v1" {
			continue
		}
		v, e := hostfs.DecodeJSON([]byte(value))
		if e != nil {
			return nil, e
		}
		d := doc{k: v}
		before := canonical(d)
		if e = p.edit(d, scope == "atom" || strings.HasPrefix(scope, "electron-owner-atoms:")); e != nil {
			label, _, _ := strings.Cut(k, ":")
			switch label {
			case "prompt-history", "composer-mode-by-project", "electron-owner-value", "app-server-project-id-by-legacy-project-id-by-host", "sidebar-project-expanded-v1-codex", "unified-sidebar-project-order-v1", "new-task-execution-by-account-project":
			default:
				label = "other"
			}
			return nil, errors.New("unclassified project setting in " + label + ": " + e.Error())
		}
		if canonical(d) == before {
			continue
		}
		edit := desktopSettingEdit{scope: scope, key: k}
		if u, ok := d[k]; ok {
			edit.value = json.RawMessage(canonical(u))
		}
		edits = append(edits, edit)
	}
	if e = rows.Err(); e != nil || len(edits) == 0 {
		return nil, e
	}
	return applySettingEdits(ctx, db, edits, len(edits))
}
func prepareProject(home, id string) (desktopImage, error) {
	var im desktopImage
	before, data, dirs, e := desktopSnapshot(home)
	if e != nil {
		return im, e
	}
	im.before = data
	im.after = map[string][]byte{}
	after := doc{}
	for path, b := range data {
		im.after[path] = b
		after[path] = shallow(before[path].(doc))
	}
	p := localProject{Home: home, ID: id}
	var registration string
	for i, name := range desktopStates {
		path := filepath.Join(home, name)
		raw, exists := data[path]
		if !exists && i > 0 {
			continue
		}
		v, e := hostfs.DecodeJSON(raw)
		if e != nil {
			return im, e
		}
		d, _ := v.(doc)
		items, _ := d["local-projects"].(doc)
		r, _ := items[id].(doc)
		paths, _ := r["rootPaths"].([]any)
		if !IsThreadID(id) || r["id"] != id || str(r["name"]) == "" || len(paths) != 1 || hostfs.Local(str(paths[0])) == "" {
			return im, errors.New("select a complete single-root local project ID")
		}
		for k := range r {
			switch k {
			case "id", "name", "rootPaths":
			case "createdAt", "updatedAt":
				if _, ok := r[k].(json.Number); !ok {
					return im, unproven
				}
			default:
				return im, unproven
			}
		}
		hosts, _ := d["app-server-project-id-by-legacy-project-id-by-host"].(doc)
		local, _ := hosts["local:"+home].(doc)
		mapped := str(local[id])
		if _, ok := local[id]; ok && !IsThreadID(mapped) {
			return im, unproven
		}
		if i > 0 && (registration != canonical(r) || p.Mapped != mapped) {
			return im, errors.New("registration copies disagree")
		}
		registration = canonical(r)
		p.Root = str(paths[0])
		p.Mapped = mapped
		delete(items, id)
		if e = p.edit(d, false); e != nil {
			return im, e
		}
		im.after[path] = []byte(canonical(d))
		after[path].(doc)["sha256"] = sha(im.after[path])
	}
	if e = p.absent(); e != nil {
		return im, e
	}
	for _, name := range desktopSettings {
		path := filepath.Join(home, name)
		if data[path] == nil {
			continue
		}
		raw, _, e := desktopReplica(path, data, p.settings)
		if e != nil {
			return im, e
		}
		im.after[path] = raw
		after[path].(doc)["sha256"] = sha(raw)
	}
	db, e := plainID(filepath.Join(home, "state_5.sqlite"))
	if e != nil {
		return im, e
	}
	im.proof = doc{"native_root": home, "project_id": id, "root": p.Root, "mapped": p.Mapped, "database": db, "before": before, "after": after, "approved_directory_metadata": dirs}
	if len(dirs) == 1 {
		im.proof["profile"] = home
	}
	return im, nil
}

func projectPlan(home, id, op, path string, proof doc) (doc, error) {
	aid := "environment:" + hash(proof)
	batch := doc{"location": home, "storage_id": "storage-" + sha([]byte(home))[:16], "child_operation_id": op + "-1", "mutation_family": "delete_native_project", "action_ids": []string{aid}}
	d := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "writer": projectWriter, "operation_id": op, "plan_path": path, "scope": doc{"client": "native", "record_ids": []string{id}}, "actions": []doc{{"action_id": aid, "kind": "delete_native_project", "project_id": id, "root": proof["root"]}}, "child_batches": []doc{batch}, "project": proof, "goal_status": "ready", "counts": doc{"action_count": 1, "batch_count": 1}, "blockers": []doc{}}
	h, e := legacy.PlanHash(d)
	d["plan_sha256"] = h
	return d, e
}

func projectOperation(cmd, verb string, o options) (any, int, bool) {
	op := val(o, "operation_id")
	plan := cmd == "delete" && verb == "plan" && val(o, "client") == "native" && val(o, "codex_bin") == "" && len(o["record_id"]) == 1
	if !plan && !(strings.HasPrefix(op, "project-") && (cmd == "delete" && verb == "apply" || cmd == "operation" && (verb == "status" || verb == "verify"))) {
		return nil, 0, false
	}
	fail := func(e error) (any, int, bool) {
		return nativeParentFailure(cmd, verb, op, "", "native_project_unqualified", e)
	}
	if plan {
		home := hostfs.Local(val(o, "codex_home"))
		id := val(o, "record_id")
		if home == "" || !IsThreadID(id) {
			return nil, 0, false
		}
		found := false
		for _, r := range localEnvironments(home) {
			if id == r["project_id"] {
				found = true
			}
		}
		if !found {
			return nil, 0, false
		}
		if e := nativeParentOptions(o, "client record_id codex_home delete_action out"); e != nil {
			return fail(e)
		}
		if err := targetClosure(home, 0); err != nil {
			return fail(err)
		}
		im, e := prepareProject(home, id)
		if e != nil {
			return fail(e)
		}
		var nonce [12]byte
		if _, e = rand.Read(nonce[:]); e != nil {
			return fail(e)
		}
		op = "project-" + hex.EncodeToString(nonce[:])
		path, e := legacy.PlanLocation(op, "")
		if e != nil {
			return fail(e)
		}
		out, e := legacy.PlanLocation(op, val(o, "out"))
		if e != nil {
			return fail(e)
		}
		if e = jointOutput(out, im.proof); e != nil {
			return fail(e)
		}
		d, e := projectPlan(home, id, op, path, im.proof)
		if e != nil {
			return fail(e)
		}
		if e = legacy.PublishOfflinePlan(path, out, d, nil); e != nil {
			return fail(e)
		}
		return d, 0, true
	}
	allowed := "operation_id plan"
	if verb == "apply" {
		allowed += " delete_action authorized_plan_sha256 clients_closed"
	}
	if verb == "verify" {
		allowed += " verify_timeout"
	}
	if e := nativeParentOptions(o, allowed); e != nil {
		return fail(e)
	}
	path, e := legacy.PlanLocation(op, "")
	if e != nil {
		return fail(e)
	}
	d, e := legacy.ReadPlan(path)
	if e != nil {
		return fail(e)
	}
	h := str(d["plan_sha256"])
	if val(o, "plan") != "" {
		other, e := legacy.ReadPlan(val(o, "plan"))
		if e != nil || other["plan_sha256"] != h {
			return fail(changed)
		}
	}
	proof, _ := d["project"].(doc)
	home, id := str(proof["native_root"]), str(proof["project_id"])
	expected, e := projectPlan(home, id, op, path, proof)
	if e != nil || expected["plan_sha256"] != h || home == "" || !IsThreadID(id) {
		return fail(changed)
	}
	apply := verb == "apply"
	if apply && (val(o, "clients_closed") != "true" || val(o, "authorized_plan_sha256") != h) {
		return fail(errors.New("confirm closure and exact project plan digest"))
	}
	dirs, _ := proof["approved_directory_metadata"].([]any)
	p := localProject{id, str(proof["root"]), home, str(proof["mapped"])}
	verify := func() error {
		if _, e := desktopMatch(proof, "after"); e != nil {
			return e
		}
		db, e := plainID(filepath.Join(home, "state_5.sqlite"))
		if e != nil || canonical(db) != canonical(proof["database"]) {
			return changed
		}
		return p.absent()
	}
	stage := func(tx *hostfs.FileTransaction, start func() error) error {
		if e := targetClosure(home, 0); e != nil {
			return e
		}
		release, e := hostfs.FenceDirectory(home)
		if e != nil {
			return e
		}
		defer release()
		im, e := prepareProject(home, id)
		if e != nil {
			return e
		}
		if canonical(im.proof) != canonical(proof) {
			return changed
		}
		if e = start(); e != nil {
			return e
		}
		if len(dirs) == 2 {
			if e = tx.FreezeNames(filepath.Join(home, "sqlite")); e != nil {
				return e
			}
		}
		held := map[string]*os.File{}
		defer func() {
			for _, f := range held {
				f.Close()
			}
		}()
		if e = im.lock(tx, held); e != nil {
			return e
		}
		if e = targetClosure(home, 0); e != nil {
			return e
		}
		if e = p.absent(); e != nil {
			return e
		}
		tx.CheckBeforeCommit = func() error {
			if err := targetClosure(home, 0); err != nil {
				return err
			}
			current, err := plainID(filepath.Join(home, "state_5.sqlite"))
			if err != nil || canonical(current) != canonical(proof["database"]) {
				return changed
			}
			return p.absent()
		}
		return im.stage(tx, held)
	}
	fact, e := legacy.CompanionStep(d, 0, dirs, apply, verify, nil, stage)
	if fact == nil {
		return fail(e)
	}
	if e == nil && fact["goal_status"] == "ready" {
		im, err := prepareProject(home, id)
		if err != nil || canonical(im.proof) != canonical(proof) {
			e = changed
		} else {
			e = targetClosure(home, 0)
		}
	}
	if e != nil {
		if fact["goal_status"] == "ready" {
			fact["goal_status"] = "blocked"
		}
		fact["blockers"] = []doc{{"blocker_code": "project_verification_required", "message": e.Error()}}
	}
	fact["operation_id"] = op
	fact["plan_sha256"] = h
	fact["goal_satisfied"] = fact["goal_status"] == "complete" && e == nil
	if fact["goal_satisfied"] == true || verb == "status" && fact["goal_status"] == "ready" {
		return fact, 0, true
	}
	return fact, 1, true
}
