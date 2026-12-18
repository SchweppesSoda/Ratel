package frontrecords

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
	"golang.org/x/sys/windows"
)

const t3OfflineSchema = "ratel.t3code-offline-database.v1"
const t3DB = "statev2.sqlite"
const t3Owner = "server-owner.sqlite"

func t3Data(root string) string { return filepath.Join(root, "userdata") }

func t3FileSet(root string, joint bool) (map[string]bool, error) {
	dir := t3Data(root)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{filepath.Join(dir, t3DB): true, filepath.Join(dir, t3Owner): true, filepath.Join(dir, "environment-id"): true}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		switch name {
		case t3DB, t3Owner, "environment-id", t3DB + "-wal", t3DB + "-shm", t3Owner + "-journal":
			files[path] = true
		case "backups", "snapshots":
			if hostfs.NewProbe().Inspect(path, "recovery directory", "dir").Info == nil {
				return nil, errors.New("t3code_recovery_directory_unverified")
			}
			members, e := os.ReadDir(path)
			if e != nil || len(members) != 0 {
				return nil, errors.New("t3code_recovery_database_unqualified")
			}
			files[path] = false
		default:
			lower := strings.ToLower(name)
			if strings.HasPrefix(lower, "state") || strings.HasPrefix(lower, t3Owner) ||
				strings.HasSuffix(lower, ".sqlite") || strings.HasSuffix(lower, ".sqlite3") || strings.HasSuffix(lower, ".db") ||
				strings.HasSuffix(lower, ".bak") || lower == "backups" || lower == "snapshots" {
				return nil, errors.New("t3code_recovery_database_unqualified")
			}
		}
	}
	if joint {
		if err = t3JointFiles(dir, files); err != nil {
			return nil, err
		}
	}
	return files, nil
}

func t3OwnerIdle(dir string, objects doc) error {
	owner := filepath.Join(dir, t3Owner)
	if journal := obj(objects[owner+"-journal"]); journal != nil {
		// The released 5967 lock can leave one header sector and an empty
		// owner. Accept only that inert layout, never replay a journal.
		raw, err := ordinaryBytes(owner+"-journal", 512)
		if err != nil || !t3schema.InertOwnerJournal(raw) || sha(raw) != journal["sha256"] ||
			obj(objects[owner])["bytes"] != "0" {
			return errors.New("t3code_owner_journal_unverified")
		}
	}
	if obj(objects[owner])["bytes"] == "0" {
		return nil
	}
	return native.ReadOnlySQLite(dir, owner, func(ctx context.Context, tx *sql.Tx) error {
		return rejectT3Rows(ctx, tx, "sqlite_master", "1", "t3code_owner_schema_unverified")
	})
}

func t3Snapshot(m *explicitManifest, after bool) (doc, error) {
	dir := t3Data(m.root)
	if hostfs.NewProbe().Inspect(dir, "T3 user data", "dir").Info == nil {
		return nil, errors.New("t3code_userdata_unverified")
	}
	files, err := t3FileSet(m.root, m.schema == t3Joint)
	if err != nil {
		return nil, err
	}
	if !outsideRoot(m.path, m.root) || !outsideRoot(os.TempDir(), m.root) {
		return nil, errors.New("t3code_control_overlaps_profile")
	}
	files[m.root], files[dir], files[m.path] = false, false, true
	cachePath := text(m.webCache["database"])
	if cachePath != "" {
		if err = t3CacheIdle(cachePath); err != nil {
			return nil, err
		}
		files[cachePath], files[filepath.Dir(cachePath)], files[text(m.webCache["browser_binary"])] = true, false, true
	}
	for _, bin := range m.runtimes {
		if !outsideRoot(bin, m.root) || strings.EqualFold(bin, m.path) {
			return nil, errors.New("t3code_runtime_overlaps_profile")
		}
		files[bin] = true
	}
	objects := doc{}
	budget := int64(1536 << 20)
	for _, path := range sorted(files) {
		isDir := !files[path]
		mutable := path == m.root || path == dir || path == filepath.Dir(cachePath) || after && (t3ImageMember(dir, path) || path == cachePath)
		value, n, e := offlineStat(path, isDir, mutable, budget)
		if e != nil {
			return nil, e
		}
		budget -= n
		objects[path] = value
	}
	if obj(objects[m.path])["sha256"] != m.digest {
		return nil, errors.New("t3code_manifest_changed")
	}
	if err = t3OwnerIdle(dir, objects); err != nil {
		return nil, err
	}
	if err = m.check(); err != nil {
		return nil, err
	}
	return objects, nil
}
func t3ImageMember(dir, path string) bool {
	return filepath.Dir(path) == dir && slices.Contains([]string{t3DB, t3DB + "-wal", t3DB + "-shm"}, filepath.Base(path))
}
func t3Binding(w doc) (*explicitManifest, error) {
	m, err := loadExplicit("t3code", options{"t3code_bindings": {text(w["manifest"])}})
	if err != nil {
		return nil, err
	}
	if m.schema != w["binding"] || m.digest != obj(obj(w["objects"])[m.path])["sha256"] {
		return nil, errors.New("t3code_offline_binding_changed")
	}
	if m.schema == t3Joint {
		scope, err := t3JointScope(m, text(w["codex_bin"]))
		if err != nil {
			return nil, err
		}
		if !sameJSON(scope["web_cache"], w["web_cache"]) || (m.webCache != nil) != (obj(w["web_cache_image"]) != nil) {
			return nil, errors.New("t3code_joint_cache_binding_changed")
		}
		for k, v := range scope {
			if !sameJSON(v, w[k]) {
				return nil, errors.New("t3code_joint_binding_changed")
			}
		}
		identity, _, e := offlineStat(text(w["native_root"]), true, true, 0)
		if e != nil || !sameJSON(identity, w["native_identity"]) {
			return nil, errors.New("t3code_joint_native_root_changed")
		}
	} else if m.root != w["profile"] || m.owner != w["owner"] || !sameJSON(m.runtimes, w["runtimes"]) {
		return nil, errors.New("t3code_offline_binding_changed")
	}
	return m, nil
}

func t3View(p doc, after bool) error {
	w := obj(p["proof"])
	m, err := t3Binding(w)
	if err != nil {
		return err
	}
	current, err := t3Snapshot(m, after)
	if err != nil {
		return err
	}
	expected := obj(w["objects"])
	if len(current) != len(expected) {
		return errors.New("t3code_database_members_changed")
	}
	for path, objBefore := range expected {
		wanted := obj(objBefore)
		if after && (t3ImageMember(t3Data(m.root), path) || path == text(m.webCache["database"])) {
			wanted = doc{}
			for k, v := range obj(objBefore) {
				if k != "written" && k != "changed" {
					wanted[k] = v
				}
			}
			wanted["sha256"], wanted["bytes"] = sha(nil), "0"
			if filepath.Base(path) == t3DB {
				image := obj(w["image"])
				wanted["sha256"], wanted["bytes"] = image["sha256"], fmt.Sprint(image["bytes"])
			} else if path == text(m.webCache["database"]) {
				image := obj(w["web_cache_image"])
				wanted["sha256"], wanted["bytes"] = image["sha256"], fmt.Sprint(image["bytes"])
			}
		}
		if !sameJSON(wanted, current[path]) {
			return errors.New("t3code_frozen_object_or_image_changed")
		}
	}
	return nil
}

func t3IDs(value any) ([]string, error) {
	ids, ok := value.([]string)
	if !ok {
		for _, v := range array(value) {
			ids = append(ids, text(v))
		}
	}
	if len(ids) == 0 || len(ids) > 20000 {
		return nil, errors.New("t3code_exact_ids_required")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	for i, id := range ids {
		if !validID.MatchString(id) || i > 0 && ids[i-1] == id {
			return nil, errors.New("t3code_invalid_or_duplicate_id")
		}
	}
	return ids, nil
}

func t3Action(w doc) doc {
	action := doc{"kind": "delete_t3code_frontend", "action_id": "t3code-database:" + sha(python(w["selected"], true))[:24],
		"record_ids": w["selected"], "database": filepath.Join(t3Data(text(w["profile"])), t3DB), "affected_rows": obj(w["image"])["affected_rows"]}
	if w["binding"] == t3Project {
		action["project_ids"] = w["selected"]
		action["workspace_root"] = obj(w["image"])["workspace_root"]
	}
	if cache := obj(w["web_cache"]); cache != nil {
		action["web_cache"] = doc{"database": cache["database"], "browser_binary": cache["browser_binary"], "environment_id": w["owner"],
			"object_store": "thread", "affected_rows": obj(w["web_cache_image"])["affected_rows"]}
	}
	return action
}

func t3Child(p doc) (doc, error) {
	return t3ScopedChild(p, false)
}

func t3ScopedChild(p doc, joint bool) (doc, error) {
	w, scope := obj(p["proof"]), obj(p["scope"])
	root, id := text(w["profile"]), text(p["operation_id"])
	ids, err := t3IDs(w["selected"])
	action := t3Action(w)
	suffix := "-1"
	if joint {
		suffix = "-2"
	}
	if err != nil || id == "" || hostfs.Local(root) == "" || hostfs.Local(text(w["manifest"])) == "" ||
		(joint && w["binding"] != t3Joint || !joint && w["binding"] != t3Reset && w["binding"] != t3Visits && w["binding"] != t3Project) || !sameJSON(w["selected"], ids) ||
		!sameJSON(p["approved_directory_metadata"], t3ApprovedDirectories(root, obj(w["web_cache"]))) ||
		!sameJSON(scope, doc{"client": "t3code", "record_ids": ids, "binding_schema": w["binding"]}) ||
		!sameJSON(p["actions"], []doc{action}) {
		return nil, errors.New("t3code_database_approval_invalid")
	}
	action["parent_sha256"] = p["plan_sha256"]
	ch := doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": id + suffix, "mutation_family": "delete_t3code_frontend", "writer": "t3code_offline_database",
		"target": doc{"codex_home": root, "storage_id": "storage-" + sha([]byte(root))[:16]}, "scope": scope, "actions": []doc{action}, "authorization": doc{"blockers": []doc{}}}
	if joint {
		ch["parent_operation_id"] = id
	}
	h, err := legacy.PlanHash(ch)
	ch["plan_sha256"] = h
	return ch, err
}

func t3DatabasePlan(o options) (any, int, bool) {
	m, err := loadExplicit("t3code", o)
	if err != nil || m.schema != t3Reset && m.schema != t3Visits && m.schema != t3Project {
		return nil, 0, false
	}
	verb := last(o, "delete_action")
	fail := func(err error) (any, int, bool) {
		return offlineResult(verb, doc{"scope": doc{"client": "t3code"}}, "blocked", false, false, err.Error())
	}
	allowed := strings.Fields("client t3code_bindings t3code_root record_id operation_id out delete_action format json progress clients_closed yes platform timeout verify_timeout")
	for name, values := range o {
		if !slices.Contains(allowed, name) || name != "record_id" && len(values) > 1 {
			return fail(errors.New("t3code_database_only_scope_invalid"))
		}
	}
	if platform := last(o, "platform"); platform != "" && platform != "windows" {
		return fail(errors.New("t3code_database_windows_required"))
	}
	if verb == "run" && (last(o, "yes") != "true" || last(o, "clients_closed") != "true") {
		return fail(errors.New("t3code_run_requires_yes_and_closed_clients"))
	}
	ids, err := t3IDs(o["record_id"])
	if err != nil {
		return fail(err)
	}
	id := last(o, "operation_id")
	if id == "" {
		var random [12]byte
		if _, err = rand.Read(random[:]); err != nil {
			return fail(err)
		}
		id = "t3code-db-" + hex.EncodeToString(random[:])
	}
	path, err := legacy.PlanLocation(id, last(o, "out"))
	if err != nil {
		return fail(err)
	}
	canonical, err := legacy.PlanLocation(id, "")
	if err != nil {
		return fail(err)
	}
	if !outsideRoot(path, m.root) || !outsideRoot(canonical, m.root) {
		return fail(errors.New("t3code_plan_overlaps_profile"))
	}
	objects, err := t3Snapshot(m, false)
	if err != nil {
		return fail(err)
	}
	w := doc{"profile": m.root, "binding": m.schema, "owner": m.owner, "runtimes": m.runtimes, "manifest": m.path, "selected": ids, "objects": objects}
	im, err := prepareT3Image(filepath.Join(t3Data(m.root), t3DB), ids, w)
	if err != nil {
		return fail(err)
	}
	w["image"] = im.proof
	p := doc{"schema_version": t3OfflineSchema, "document_type": "operation_plan", "command": "delete", "subcommand": "plan", "operation_id": id, "plan_path": path,
		"scope": doc{"client": "t3code", "record_ids": ids, "binding_schema": m.schema}, "actions": []doc{t3Action(w)}, "counts": doc{"action_count": 1, "batch_count": 1},
		"proof": w, "approved_directory_metadata": []string{m.root, t3Data(m.root)}, "goal_status": "ready", "goal_satisfied": false, "modified": false, "mutation_started": false, "blockers": []doc{}}
	h, err := legacy.PlanHash(p)
	if err != nil {
		return fail(err)
	}
	p["plan_sha256"] = h
	child, err := t3Child(p)
	if err != nil {
		return fail(err)
	}
	if err = t3View(p, false); err != nil {
		return fail(err)
	}
	if err = publishOfflinePlan(canonical, path, m.root, p, child); err != nil {
		return fail(err)
	}
	if verb == "plan" {
		return p, 0, true
	}
	return offlineOperate(verb, p, options{"operation_id": {id}, "authorized_plan_sha256": {h}, "clients_closed": {"true"}})
}

func stageT3File(tx *hostfs.FileTransaction, path string, before doc, data []byte) (err error) {
	f, err := tx.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	state, _, err := offlineHeld(f, false, false, 512<<20)
	if err != nil {
		return err
	}
	if !sameJSON(state, before) {
		return errors.New("t3code_held_database_changed")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err = f.Truncate(int64(len(data))); err != nil {
		return err
	}
	if err = stageOfflineBytes(f, data); err != nil {
		return err
	}
	written, _, err := offlineHeld(f, false, true, 512<<20)
	if err != nil {
		return err
	}
	if written["sha256"] != sha(data) || written["bytes"] != strconv.Itoa(len(data)) || written["file_id"] != before["file_id"] {
		return errors.New("t3code_staged_image_changed")
	}
	return nil
}

func t3Transaction(p doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	return t3Commit(p, tx, mark, nil)
}

func t3HoldInput(path string, share uint32, want doc) (*os.File, error) {
	file, err := offlineHandle(path, windows.GENERIC_READ, share, false)
	if err != nil {
		return nil, fmt.Errorf("t3code_lease_%s: %w", filepath.Base(path), err)
	}
	got, _, err := offlineHeld(file, false, false, 768<<20)
	if err != nil || !sameJSON(got, want) {
		file.Close()
		return nil, errors.New("t3code_held_owner_or_runtime_changed")
	}
	return file, nil
}

func t3Commit(p doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint, runNative func() error) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "blocked"}
	w := obj(p["proof"])
	root := text(w["profile"])
	dir := t3Data(root)
	ids, err := t3IDs(w["selected"])
	if err != nil {
		return r, err
	}
	m, err := t3Binding(w)
	if err != nil {
		return r, err
	}
	joint := m.schema == t3Joint
	if joint != (runNative != nil) {
		return r, errors.New("t3code_joint_native_callback_required")
	}
	writers := m.runtimes
	if joint && t3Engine(w) == "codex" {
		// parseExplicit appends a Codex executable for each native store.
		// Only T3 writers are excluded while the native engine executes.
		writers = writers[:len(writers)-len(m.stores)]
	}
	cachePath := text(m.webCache["database"])
	if cachePath != "" {
		writers = append(slices.Clone(writers), text(m.webCache["browser_binary"]))
	}
	if err = offlineClosed("t3code", root, writers); err != nil {
		return r, err
	}
	receipt, body, err := offlineMarker(p)
	if err != nil {
		return r, err
	}
	fences := map[string]bool{root: true, filepath.Dir(m.path): true, filepath.Dir(receipt): true}
	if cachePath != "" {
		fences[filepath.Dir(cachePath)] = true
		fences[filepath.Dir(text(m.webCache["browser_binary"]))] = true
	}
	if joint {
		fences[text(w["native_root"])] = true
		if path := text(w["pi_agent_dir"]); path != "" {
			fences[path] = true
		}
	}
	for _, bin := range m.runtimes {
		fences[filepath.Dir(bin)] = true
	}
	for _, path := range sorted(fences) {
		release, e := hostfs.FenceDirectory(path)
		if e != nil {
			return r, e
		}
		defer release()
	}
	im, err := prepareT3Image(filepath.Join(dir, t3DB), ids, w)
	if err != nil {
		return r, err
	}
	if !sameJSON(im.proof, w["image"]) {
		return r, errors.New("t3code_rehearsed_image_changed")
	}
	var cache t3Image
	if cachePath != "" {
		cache, err = prepareT3Cache(m, ids)
		if err != nil || !sameJSON(cache.proof, w["web_cache_image"]) {
			return r, errors.New("t3code_rehearsed_web_cache_changed")
		}
	}
	if err = t3View(p, false); err != nil {
		return r, err
	}
	// Reject a busy owner before touching the directory. Reacquire the
	// exclusive handle under the membership lease for the actual commit.
	owner, err := offlineHandle(filepath.Join(dir, t3Owner), windows.GENERIC_READ, 0, false)
	if err != nil {
		return r, err
	}
	if err = owner.Close(); err != nil {
		return r, err
	}
	// Enlist the directory first. Holding a child handle before this point
	// prevents NTFS from excluding new backup names. The owner itself must
	// be an ordinary, non-sharing handle visible to the product's SQLite.
	aid := text(t3Action(w)["action_id"])
	if err = freezeOfflineDirectory(tx, w, dir, aid, mark); err != nil {
		return r, err
	}
	objects := obj(w["objects"])
	layout, err := t3FileSet(root, joint)
	if err != nil {
		return r, err
	}
	for path := range layout {
		if objects[path] == nil {
			return r, errors.New("t3code_new_recovery_source")
		}
	}
	// The AGY writer verifies the approved image under its own zero-share
	// handle. Even a shared reader here would prevent that acquisition.
	var nativeImage string
	if joint && t3Engine(w) == "antigravity" {
		nativeImage = text(w["antigravity_bin"])
	}
	for _, path := range sorted(objects) {
		want := obj(objects[path])
		if want["directory"] == true {
			got, _, e := offlineStat(path, true, path == root || path == dir || path == filepath.Dir(cachePath), 0)
			if e != nil || !sameJSON(got, want) {
				return r, errors.New("t3code_directory_lease_changed")
			}
			continue
		}
		if t3ImageMember(dir, path) || path == nativeImage || path == cachePath {
			continue
		}
		share := uint32(windows.FILE_SHARE_READ)
		if path == filepath.Join(dir, t3Owner) || slices.Contains(writers, path) {
			share = 0
		}
		file, e := t3HoldInput(path, share, want)
		if e != nil {
			return r, e
		}
		defer file.Close()
	}
	if cachePath != "" {
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			if err = tx.Reserve(cachePath + suffix); err != nil {
				return r, err
			}
		}
		if err = stageT3File(tx, cachePath, obj(objects[cachePath]), cache.data); err != nil {
			return r, fmt.Errorf("t3code_web_cache_stage: %w", err)
		}
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		path := filepath.Join(dir, t3DB+suffix)
		if objects[path] == nil {
			continue
		}
		var value []byte
		if suffix == "" {
			value = im.data
		}
		if err = stageT3File(tx, path, obj(objects[path]), value); err != nil {
			return r, fmt.Errorf("t3code_stage_%s: %w", filepath.Base(path), err)
		}
	}
	if err = offlineClosed("t3code", root, writers); err != nil {
		return r, err
	}
	if m.schema == t3Project {
		if err = missingT3Workspace(text(im.proof["workspace_root"])); err != nil {
			return r, err
		}
	}
	if err = stageOfflineProof(tx, receipt, body); err != nil {
		return r, fmt.Errorf("t3code_stage_receipt: %w", err)
	}
	if joint {
		// The replacement image, sidecars and receipts are invisible until
		// mutation_observed commits this transaction. Native failure rolls
		// them all back while preserving the original frontend references.
		if err = runNative(); err != nil {
			return r, err
		}
		if nativeImage != "" {
			// Reacquire the same physical image through the frontend commit.
			file, e := t3HoldInput(nativeImage, 0, obj(objects[nativeImage]))
			if e != nil {
				return r, fmt.Errorf("t3code_joint_native_runtime_changed: %w", e)
			}
			defer file.Close()
		}
		if err = offlineClosed("t3code", root, writers); err != nil {
			return r, err
		}
		check, e := t3FileSet(root, true)
		if e != nil || !sameJSON(layout, check) {
			return r, errors.New("t3code_joint_recovery_sources_changed")
		}
	}
	if err = mark(aid, "mutation_observed", true); err != nil {
		return r, err
	}
	r.Modified = true
	r.Goal, r.ScanComplete, r.Verified = "complete", true, []string{aid}
	return r, nil
}
