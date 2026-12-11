package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
)

const t3Joint = "larj.t3code-bindings.v1"

func t3JointFiles(dir string, files map[string]bool) error {
	files[filepath.Join(dir, "settings.json")] = true
	for _, relative := range []string{"attachments", "browser-artifacts", "logs/terminals"} {
		path := filepath.Join(dir, relative)
		state := hostfs.NewProbe().Inspect(path, "T3 recovery sources", "dir")
		if state.Status == "missing" {
			continue
		}
		if state.Info == nil {
			return errors.New("t3code_joint_auxiliary_directory_unverified")
		}
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != 0 {
			return errors.New("t3code_joint_attachments_or_terminals_unqualified")
		}
		files[path] = false
	}
	return nil
}

// Codex proofs issued before the other providers already name their binary.
func t3Engine(w doc) string {
	if text(w["codex_bin"]) != "" {
		return "codex"
	}
	return text(w["engine"])
}

// Require one explicit physical store for every thread. The manifest also
// names T3's separate writers. Codex runs under its own guard.
func t3JointScope(m *explicitManifest, bin string) (doc, error) {
	bin = hostfs.Local(bin)
	if m.schema != t3Joint || len(m.desktops) != 0 || len(m.stores) == 0 {
		return nil, errors.New("t3code_joint_explicit_service_profile_required")
	}
	raw, err := ordinaryBytes(m.path, 1<<20)
	if err != nil || sha(raw) != m.digest {
		return nil, errors.New("t3code_manifest_changed")
	}
	item, err := hostfs.DecodeJSON(raw)
	if err != nil {
		return nil, errors.New("t3code_manifest_invalid")
	}
	// Windows can return a different spelling for a profile (for example,
	// when TEMP came from the environment). The child store and its proof
	// must use the very same path as the operation journal.
	for _, path := range []*string{&m.root, &m.path, &m.ownerPath} {
		declared := *path
		if *path, err = legacy.PhysicalPath(declared); err != nil {
			return nil, err
		}
		if *path != declared {
			m.sourceIdentities[*path] = m.sourceIdentities[declared]
			delete(m.sourceIdentities, declared)
		}
	}
	ids := sorted(m.stores)
	store := m.stores[ids[0]]
	root := store.root
	if !outsideRoot(root, m.root) || !outsideRoot(m.root, root) || !outsideRoot(m.path, root) || !outsideRoot(os.TempDir(), root) {
		return nil, errors.New("t3code_joint_native_store_overlaps_frontend")
	}
	for _, s := range m.stores {
		if s.engine != store.engine || s.root != root {
			return nil, errors.New("t3code_joint_native_binding_conflict")
		}
	}
	// parseExplicit appends exactly one runtime for each declared codex_binary.
	writers := len(array(obj(item)["runtime_binaries"]))
	want := writers
	if store.engine == "codex" {
		want += len(ids)
	}
	if len(m.runtimes) != want || (bin != "") != (store.engine == "codex") {
		return nil, errors.New("t3code_joint_per_thread_binary_required")
	}
	physical := map[string]string{}
	resolve := func(path string) (string, error) {
		if physical[path] == "" {
			if hostfs.NewProbe().Inspect(path, "T3 joint runtime", "file").Info == nil {
				return "", errors.New("t3code_joint_runtime_unavailable")
			}
			p, e := legacy.PhysicalPath(path)
			if e != nil {
				return "", e
			}
			physical[path] = p
		}
		return physical[path], nil
	}
	if bin != "" {
		if bin, err = resolve(bin); err != nil {
			return nil, err
		}
	}
	for i, path := range m.runtimes {
		resolved, e := resolve(path)
		if e != nil || !outsideRoot(resolved, root) || (i >= writers) != (resolved == bin) {
			return nil, errors.New("t3code_joint_runtime_binding_conflict")
		}
		m.runtimes[i] = resolved
	}
	w := doc{"profile": m.root, "binding": m.schema, "manifest": m.path, "owner": m.owner, "runtimes": m.runtimes,
		"bound_threads": ids, "native_root": root, "approved_directory_metadata": []string{m.root, t3Data(m.root)}}
	if m.webCache != nil {
		if err = qualifyT3Cache(m, root); err != nil {
			return nil, err
		}
		w["web_cache"] = m.webCache
		w["approved_directory_metadata"] = t3ApprovedDirectories(m.root, m.webCache)
	}
	if store.engine == "codex" {
		w["codex_bin"] = bin
		return w, nil
	}
	if !slices.ContainsFunc(m.runtimes, func(path string) bool { return path != m.runtimes[0] }) {
		return nil, errors.New("t3code_joint_independent_runtime_required")
	}
	w["engine"] = store.engine
	switch store.engine {
	case "claude":
		w["claude_config_dir"] = root
	case "pi":
		for _, s := range m.stores {
			if hostfs.NewProbe().Inspect(s.agent, "Pi agent directory", "dir").Info == nil {
				return nil, errors.New("t3code_joint_pi_agent_unverified")
			}
			agent, e := legacy.PhysicalPath(s.agent)
			if e != nil || w["pi_agent_dir"] != nil && w["pi_agent_dir"] != agent ||
				!outsideRoot(agent, m.root) || !outsideRoot(m.root, agent) || !outsideRoot(m.path, agent) {
				return nil, errors.New("t3code_joint_pi_agent_conflict")
			}
			w["pi_agent_dir"] = agent
		}
		ident, _, e := offlineStat(text(w["pi_agent_dir"]), true, true, 0)
		if e != nil {
			return nil, e
		}
		w["pi_agent_identity"], w["pi_session_dir"] = ident, root
	case "antigravity":
		// A managed ACP instance has a different store and recovery contract.
		bindings := doc{}
		for _, id := range ids {
			b := m.agy.rows[id]
			binary := physical[hostfs.Local(text(b["cli_binary"]))]
			if b["native_layout"] != "cli" || binary == "" || w["antigravity_bin"] != nil && w["antigravity_bin"] != binary {
				return nil, errors.New("t3code_joint_antigravity_cli_required")
			}
			w["antigravity_bin"] = binary
			bindings[id] = b
		}
		w["antigravity_root"], w["antigravity_bindings"], w["antigravity_directories"] = root, bindings, m.agy.dirs
	default:
		return nil, errors.New("t3code_joint_native_binding_conflict")
	}
	return w, nil
}

// A Pi handle is an absolute JSONL path. Resolve it to the session header
// once, then require the same path-to-ID mapping on every subsequent scan.
func t3PiSessions(w doc, handles map[string][]string, approved []string) (doc, error) {
	root := text(w["native_root"])
	rows, err := records.BindingHandles("pi", root, text(w["pi_agent_dir"]))
	if err != nil {
		return nil, err
	}
	paths, ids := map[string]string{}, map[string]bool{}
	for _, row := range rows {
		id, path := text(row["record_id"]), text(row["path"])
		if id == "" || path == "" || text(row["cwd"]) == "" || ids[id] || paths[path] != "" {
			return nil, errors.New("t3code_joint_pi_header_ambiguous")
		}
		paths[path], ids[id] = id, true
	}
	before := obj(obj(w["image"])["pi_sessions"])
	frozen := doc{}
	for _, refs := range handles {
		for i, path := range refs {
			path = hostfs.Local(path)
			id := paths[path]
			if id == "" {
				id = text(before[path])
				if id == "" || ids[id] || !slices.Contains(approved, id) || hostfs.NewProbe().Inspect(path, "Pi session", "file").Status != "missing" {
					return nil, errors.New("t3code_joint_pi_session_unverified")
				}
			}
			refs[i], frozen[path] = id, id
		}
	}
	if w["image"] != nil && !sameJSON(frozen, before) {
		return nil, errors.New("t3code_joint_pi_mapping_changed")
	}
	return frozen, nil
}

func t3JointIDs(ctx context.Context, tx *sql.Tx, ids []string, w, image doc) ([]string, error) {
	profile := text(w["profile"])
	settings := obj(obj(w["objects"])[filepath.Join(t3Data(profile), "settings.json")])
	// A recheck can follow a confirmed native batch. Only the original
	// native selection may then have lost its imported rollout.
	var approved []string
	if w["image"] != nil {
		var err error
		if approved, err = t3IDs(w["native_ids"]); err != nil {
			return nil, err
		}
	}
	provider := t3binding.JointProvider{Engine: t3Engine(w), Root: text(w["native_root"]), CodexBinary: text(w["codex_bin"]),
		AgentDir: text(w["pi_agent_dir"]), Antigravity: map[string]doc{}}
	for id, value := range obj(w["antigravity_bindings"]) {
		provider.Antigravity[id] = obj(value)
	}
	provider.Runtimes, _ = w["runtimes"].([]string)
	for _, path := range array(w["runtimes"]) {
		provider.Runtimes = append(provider.Runtimes, text(path))
	}
	var piBinary string
	provider.PiBinary = &piBinary
	handles, err := t3binding.JointReferences(ctx, tx, profile, text(settings["sha256"]), provider, approved)
	if err != nil {
		return nil, err
	}
	if !sameJSON(sorted(handles), w["bound_threads"]) {
		return nil, errors.New("t3code_joint_thread_inventory_changed")
	}
	if provider.Engine == "pi" {
		image["pi_bin"], err = legacy.PhysicalPath(piBinary)
		if err != nil || obj(w["objects"])[text(image["pi_bin"])] == nil {
			return nil, errors.New("t3code_pi_runtime_unverified")
		}
		image["pi_sessions"], err = t3PiSessions(w, handles, approved)
		if err != nil {
			return nil, err
		}
	}
	selected := map[string]bool{}
	native := map[string]bool{}
	for _, id := range ids {
		if len(handles[id]) == 0 {
			return nil, errors.New("t3code_joint_strong_handle_required")
		}
		selected[id] = true
		for _, ref := range handles[id] {
			if !offlineUUID.MatchString(ref) || ref != strings.ToLower(ref) {
				return nil, errors.New("t3code_joint_native_id_invalid")
			}
			native[ref] = true
		}
	}
	for id, refs := range handles {
		for _, ref := range refs {
			if !selected[id] && native[strings.ToLower(ref)] {
				return nil, errors.New("t3code_joint_retained_native_reference")
			}
		}
	}
	return sorted(native), nil
}

func t3JointRelations(ctx context.Context, tx *sql.Tx, tables map[string]string) error {
	for _, c := range []struct{ table, predicate, code string }{
		{v2 + "provider_threads", `status IS NULL OR status NOT IN ('idle','closed','stopped','error')
			OR json_extract(payload_json,'$.appThreadId') IS NOT thread_id
			OR json_extract(payload_json,'$.id') IS NOT provider_thread_id
			OR json_extract(payload_json,'$.providerInstanceId') IS NOT provider_instance_id
			OR json_extract(payload_json,'$.driver') IS NOT driver
			OR json_extract(payload_json,'$.status') IS NOT status
			OR json_extract(payload_json,'$.forkedFrom') IS NOT NULL
			OR coalesce(json_array_length(payload_json,'$.pendingBackgroundTasks'),0)<>0`, "t3code_joint_provider_thread_unqualified"},
		{v2 + "threads", `json_extract(payload_json,'$.id') IS NOT thread_id
			OR json_extract(payload_json,'$.projectId') IS NOT project_id
			OR json_extract(payload_json,'$.providerInstanceId') IS NOT provider_instance_id
			OR json_extract(payload_json,'$.modelSelection.instanceId') IS NOT provider_instance_id
			OR json_extract(payload_json,'$.lineage.rootThreadId') IS NOT thread_id
			OR json_extract(payload_json,'$.activeProviderThreadId') IS NOT active_provider_thread_id
			OR NOT EXISTS (SELECT 1 FROM orchestration_v2_projection_provider_threads AS p
				WHERE p.thread_id=orchestration_v2_projection_threads.thread_id
				AND p.provider_thread_id=orchestration_v2_projection_threads.active_provider_thread_id)
			OR json_extract(payload_json,'$.lineage.parentThreadId') IS NOT NULL
			OR json_extract(payload_json,'$.worktreePath') IS NOT NULL
			OR json_extract(payload_json,'$.forkedFrom') IS NOT NULL
			OR json_extract(payload_json,'$.delegatedFrom') IS NOT NULL`, "t3code_joint_thread_relationship_unqualified"},
		{"orchestration_v2_thread_launch_workflows", "1", "t3code_joint_launch_workflow_unqualified"},
		{v2 + "messages", "streaming IS NOT 0", "t3code_joint_streaming_message"},
	} {
		if _, ok := tables[c.table]; ok {
			if err := rejectT3Rows(ctx, tx, c.table, "thread_id"+t3Selected+" AND ("+c.predicate+")", c.code); err != nil {
				return err
			}
		}
	}
	for _, table := range []string{v2 + "messages", v2 + "turn_items", "orchestration_v2_events", "orchestration_events"} {
		owner := "thread_id"
		if table == "orchestration_events" {
			owner = "stream_id"
		}
		where := owner + t3Selected + ` AND EXISTS(SELECT 1 FROM json_tree(payload_json) j WHERE
			(j.key='attachments' AND (j.type!='array' OR json_array_length(j.value)>0))
			OR j.key IN ('attachmentId','htmlRender') OR j.atom='t3-code.html_render')`
		if err := rejectT3Rows(ctx, tx, table, where, "t3code_joint_attachment_reference_unqualified"); err != nil {
			return err
		}
	}
	if _, ok := tables[t3Search]; !ok {
		return nil
	}
	// The FTS5 index is contentless. Preserve each remaining rowid-to-message
	// association, including legitimately unindexed messages.
	if err := rejectT3Rows(ctx, tx, t3Search, "rowid NOT IN (SELECT rowid FROM "+v2+"messages)", "t3code_orphan_message_search"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "CREATE TEMP TABLE ratel_search AS SELECT m.rowid AS rid,m.message_id FROM "+t3Search+
		" AS f JOIN "+v2+"messages AS m ON m.rowid=f.rowid WHERE m.thread_id NOT"+t3Selected)
	return err
}

func t3CheckSearch(ctx context.Context, tx *sql.Tx) error {
	var mismatch bool
	err := tx.QueryRowContext(ctx, `WITH remaining AS (
		SELECT f.rowid AS rid,m.message_id FROM orchestration_v2_message_search AS f
		LEFT JOIN orchestration_v2_projection_messages AS m ON m.rowid=f.rowid)
		SELECT EXISTS(SELECT * FROM remaining EXCEPT SELECT * FROM temp.ratel_search)
		OR EXISTS(SELECT * FROM temp.ratel_search EXCEPT SELECT * FROM remaining)`).Scan(&mismatch)
	if err != nil || mismatch {
		return errors.New("t3code_message_search_membership_changed")
	}
	return nil
}

// T3JointPlan rehearses an exact selection against a private SQLite replica.
// The joint coordinator owns publication and the separate native approval.
func T3JointPlan(o map[string][]string) (map[string]any, error) {
	if !sameJSON(o["client"], []string{"t3code"}) || len(o["engine"]) != 1 || len(o["codex_bin"]) > 1 ||
		(last(o, "engine") == "codex") != (len(o["codex_bin"]) == 1) {
		return nil, errors.New("t3code_joint_provider_binding_required")
	}
	ids, err := t3IDs(o["record_id"])
	if err != nil {
		return nil, err
	}
	m, err := loadExplicit("t3code", o)
	if err != nil {
		return nil, err
	}
	w, err := t3JointScope(m, last(o, "codex_bin"))
	if err != nil {
		return nil, err
	}
	if t3Engine(w) != last(o, "engine") {
		return nil, errors.New("t3code_joint_native_binding_conflict")
	}
	for _, key := range []string{"claude_config_dir", "pi_agent_dir", "pi_session_dir", "antigravity_root", "antigravity_bin"} {
		if len(o[key]) == 0 {
			continue
		}
		path, e := legacy.PhysicalPath(hostfs.Local(last(o, key)))
		if e != nil || len(o[key]) != 1 || path != w[key] {
			return nil, errors.New("t3code_joint_native_option_conflict")
		}
	}
	w["objects"], err = t3Snapshot(m, false)
	if err != nil {
		return nil, err
	}
	identity, _, err := offlineStat(text(w["native_root"]), true, true, 0)
	if err != nil {
		return nil, err
	}
	w["native_identity"] = identity
	w["selected"], w["record_ids"] = ids, o["record_id"]
	im, err := prepareT3Image(filepath.Join(t3Data(m.root), t3DB), ids, w)
	if err != nil {
		return nil, err
	}
	w["image"], w["native_ids"] = im.proof, im.proof["native_ids"]
	if m.webCache != nil {
		cache, err := prepareT3Cache(m, ids)
		if err != nil {
			return nil, err
		}
		w["web_cache_image"] = cache.proof
	}
	w["actions"] = []doc{t3Action(w)}
	if err = t3View(doc{"proof": w}, false); err != nil {
		return nil, err
	}
	return w, nil
}

// T3JointFront binds the second child to the parent hash. Recovery reads the
// original frontend receipts and never asks a deleted rollout to reappear.
func T3JointFront(verb string, p map[string]any, runNative func() error) (map[string]any, error) {
	id := text(p["operation_id"])
	path, err := legacy.PlanLocation(id, "")
	if err != nil || p["plan_path"] != path || !strings.HasPrefix(id, "joint-t3code-") {
		return nil, errors.New("t3code_joint_parent_identity_unverified")
	}
	stored, err := legacy.ReadPlan(path)
	if err != nil || !sameJSON(stored, p) {
		return nil, errors.New("t3code_joint_original_approval_changed")
	}
	w := obj(p["frontend"])
	ids, err := t3IDs(w["record_ids"])
	selection := obj(p["selection"])
	if err != nil || !sameJSON(selection["client"], []string{"t3code"}) || !sameJSON(selection["engine"], []string{t3Engine(w)}) ||
		!sameJSON(selection["record_id"], w["record_ids"]) || !sameJSON(ids, w["selected"]) ||
		!sameJSON(w["native_ids"], obj(w["image"])["native_ids"]) || len(array(w["native_ids"])) == 0 ||
		verb != "status" && verb != "verify" && (verb != "apply" || runNative == nil) {
		return nil, errors.New("t3code_joint_approval_invalid")
	}
	fp := doc{"schema_version": t3OfflineSchema, "operation_id": p["operation_id"], "plan_sha256": p["plan_sha256"], "proof": w,
		"scope": doc{"client": "t3code", "record_ids": ids, "binding_schema": t3Joint}, "actions": w["actions"],
		"approved_directory_metadata": w["approved_directory_metadata"]}
	ch, err := t3ScopedChild(fp, true)
	if err != nil {
		return nil, err
	}
	return jointOfflineFront(verb, fp, ch, t3View, func(plan doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return t3Commit(plan, tx, mark, runNative)
	})
}
