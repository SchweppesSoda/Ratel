package frontrecords

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

var errOfficeScope = errors.New("office_desktop_scope_unverified")

// Use the same qualified IDs and stored creator keys as records. A login,
// matching title, project or UUID alone never establishes the owner.
func officeSelection(o options) (doc, error) {
	if len(o["qwenwork_root"]) != 1 || len(o["qwenwork_sdk_root"]) != 1 || len(o["record_id"]) == 0 || len(o["record_id"]) > 128 {
		return nil, errOfficeScope
	}
	profile, err := legacy.PhysicalPath(last(o, "qwenwork_root"))
	if err != nil {
		return nil, err
	}
	sdk, err := legacy.PhysicalPath(last(o, "qwenwork_sdk_root"))
	if err != nil || !outsideRoot(sdk, profile) || !outsideRoot(profile, sdk) {
		return nil, errOfficeScope
	}
	if filepath.Clean(last(o, "qwenwork_root")) != profile || filepath.Clean(last(o, "qwenwork_sdk_root")) != sdk {
		return nil, errOfficeScope
	}
	sources, err := officeSourceSet(profile)
	if err != nil || sources["data/agents.db"] == nil || !allowedFields(sources, "data/agents.db", "identity-isolation.flag") {
		return nil, errOfficeScope
	}
	raw, code := Run([]string{"records"}, o)
	report := obj(raw)
	targets, _ := report["targets"].([]doc)
	if code != 0 || len(targets) != len(o["record_id"]) {
		return nil, errOfficeScope
	}
	db := filepath.Join(profile, "data", "agents.db")
	rows := []any{}
	var owner, appRoot string
	ids := []string{}
	seen := map[string]bool{}
	for _, t := range targets {
		m := obj(t["record_metadata"])
		id := text(t["record_id"])
		if !slices.Contains(o["record_id"], id) && !slices.Contains(o["record_id"], text(obj(t["record_key"])["value"])) {
			return nil, errors.New("office_exact_record_id_required")
		}
		children, _ := m["sub_chats"].([]doc)
		if len(rows) == 0 {
			owner = text(m["owner_sha256"])
			appRoot = text(m["identity_app_data"])
		}
		if owner == "" || appRoot == "" || m["owner_sha256"] != owner || m["identity_app_data"] != appRoot ||
			m["session_namespace"] != "standard" || m["database_path"] != db || m["deleted_at"] != nil || len(children) != 1 ||
			children[0]["stream_active"] == true || children[0]["mode"] != "agent" || !officeID.MatchString(id) || seen[id] {
			return nil, errOfficeScope
		}
		seen[id] = true
		sub := text(children[0]["id"])
		sid := text(children[0]["session_id"])
		cwd := text(obj(t["project_key"])["value"])
		if !sdkID.MatchString(sid) || hostfs.Local(cwd) == "" {
			return nil, errOfficeScope
		}
		artifacts, _ := m["sdk_artifacts"].([]doc)
		path := filepath.Join(sdk, "projects", officeProjectName(cwd), sid+".jsonl")
		if len(artifacts) != 1 || artifacts[0]["kind"] != "file" || artifacts[0]["path"] != path {
			return nil, errors.New("office_sdk_ownership_unverified")
		}
		if err := officeTranscript(path, sid, cwd); err != nil {
			return nil, err
		}
		rows = append(rows, doc{"chat_id": id, "sub_chat_id": sub, "sdk_session_id": sid, "transcript": path})
		ids = append(ids, id)
	}
	w := doc{"profile": profile, "sdk": sdk, "native": db, "app_root": appRoot, "content": filepath.Join(appRoot, "host-content.db"),
		"owner_sha256": owner, "selected": ids, "sessions": rows}
	if err := officeCheckPeers(profile); err != nil {
		return nil, err
	}
	if err := officeBindServices(w); err != nil {
		return nil, err
	}
	return w, nil
}

// Read the SDK's own session and cwd claims only for a deletion plan.
// A file copied or renamed into the right bucket must not gain authority.
func officeTranscript(path, sid, cwd string) error {
	invalid := errors.New("office_sdk_transcript_owner_unverified")
	raw, err := ordinaryBytes(path, 64<<20)
	if err != nil {
		return invalid
	}
	scan := bufio.NewScanner(bytes.NewReader(raw))
	scan.Buffer(nil, 8<<20)
	matched := false
	for scan.Scan() {
		if len(bytes.TrimSpace(scan.Bytes())) == 0 {
			continue
		}
		item, err := hostfs.DecodeJSON(scan.Bytes())
		row := obj(item)
		if err != nil || row == nil || row["sessionId"] != sid || row["cwd"] != nil && row["cwd"] != cwd {
			return invalid
		}
		matched = matched || row["cwd"] == cwd
	}
	if scan.Err() != nil || !matched {
		return invalid
	}
	return nil
}

// A second channel profile can point at the same SDK. Require an unambiguous
// local source until the peer is included in a multi-profile approval.
func officeCheckPeers(profile string) error {
	parents := []string{filepath.Dir(profile)}
	if base := os.Getenv("APPDATA"); hostfs.Local(base) != "" {
		parents = append(parents, base)
	}
	for _, parent := range parents {
		for _, name := range []string{"QwenWorkCN", "QwenWorkCNDev", "QwenWorkCNCanary"} {
			dir := filepath.Join(parent, name)
			if !strings.EqualFold(dir, profile) && hostfs.NewProbe().Entry(dir).Status != "missing" {
				return errors.New("office_shared_profile_unverified")
			}
		}
	}
	return nil
}

func officeBindServices(w doc) error {
	rows := array(w["sessions"])
	profile, db := text(w["profile"]), text(w["native"])
	err := native.ReadOnlySQLite(profile, db, func(ctx context.Context, tx *sql.Tx) error {
		for _, raw := range rows {
			row := obj(raw)
			var key, cwd string
			var version int64
			const selectChat = `SELECT c.identity_key,c.worktree_path,coalesce(c.version,0) FROM chats c
             JOIN sub_chats sc ON sc.chat_id=c.id WHERE c.id=? AND sc.id=? AND sc.session_id=? AND c.deleted_at IS NULL
             AND c.session_namespace='standard' AND c.source_chat_id IS NULL AND c.chat_type='task'
             AND (c.ext IS NULL OR json_valid(c.ext) AND json_extract(c.ext,'$.agentExecutionOwner') IS NULL
               AND json_extract(c.ext,'$.fork') IS NULL AND json_extract(c.ext,'$.isCronChat') IS NULL)
             AND (SELECT count(*) FROM sub_chats WHERE lower(session_id)=lower(sc.session_id))=1
             AND (SELECT count(*) FROM sub_chats WHERE chat_id=c.id)=1`
			err := tx.QueryRowContext(ctx, selectChat, row["chat_id"], row["sub_chat_id"], row["sdk_session_id"]).Scan(&key, &cwd, &version)
			if err != nil || officeOwner(key) != w["owner_sha256"] || version < 0 || version >= 1<<53-1 || hostfs.Local(cwd) == "" ||
				officeProjectName(cwd) != filepath.Base(filepath.Dir(text(row["transcript"]))) {
				return errOfficeScope
			}
			row["version"] = version
			if err := officeDependencies(ctx, tx, row); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	root := text(w["app_root"])
	probe := hostfs.NewProbe()
	var appDB string
	for _, dir := range probe.Children(root, "Office app owner", 256) {
		entry := probe.Inspect(dir, "Office app owner", "")
		if entry.Info == nil {
			return errOfficeApp
		}
		if !entry.Info.IsDir() {
			continue
		}
		path := filepath.Join(dir, "host", "agent.db")
		if probe.Entry(path).Status == "missing" {
			continue
		}
		if appDB != "" {
			return errors.New("office_multiple_app_databases_unverified")
		}
		appDB = path
	}
	if appDB == "" || len(probe.Issues) != 0 {
		return errOfficeApp
	}
	w["app"] = appDB
	return native.ReadOnlySQLite(root, appDB, func(ctx context.Context, tx *sql.Tx) error {
		var app string
		if err := tx.QueryRowContext(ctx, "SELECT app_id FROM app_agent_metadata WHERE (SELECT count(*) FROM app_agent_metadata)=1").Scan(&app); err != nil ||
			!simpleOwner.MatchString(app) || officeAppFolder(app) != filepath.Base(filepath.Dir(filepath.Dir(appDB))) {
			return errOfficeApp
		}
		w["app_id"] = app
		for _, raw := range rows {
			row := obj(raw)
			var sid, installation, contribution string
			var revision int64
			const binding = `SELECT b.session_id,b.installation_id,b.contribution_id,s.revision
              FROM agent_session_native_bindings b JOIN agent_sessions s ON b.session_id=s.id
              WHERE b.chat_id=? AND b.sub_chat_id=? AND b.creation_status='accepted' AND s.kind='desk'
              AND json_valid(s.state_json) AND json_valid(b.metadata_json)
              AND (SELECT count(*) FROM agent_session_native_bindings x WHERE x.chat_id=b.chat_id OR x.sub_chat_id=b.sub_chat_id OR x.session_id=b.session_id)=1
              AND (SELECT count(*) FROM agent_sessions WHERE id=b.session_id)=1`
			err := tx.QueryRowContext(ctx, binding, row["chat_id"], row["sub_chat_id"]).Scan(&sid, &installation, &contribution, &revision)
			if err != nil || !officeID.MatchString(sid) || strings.HasPrefix(sid, "native_") || installation == "" || contribution == "" || revision < 1 || revision >= 1<<53 {
				return errOfficeApp
			}
			row["desk_session_id"], row["revision"] = sid, revision
			row["creator_sha256"] = sha(python([]string{app, installation, contribution}, true))
			var linked bool
			const forks = `SELECT EXISTS(
				SELECT 1 FROM agent_response_forks WHERE source_session_id=?1 OR target_session_id=?1 OR target_chat_id=?2 OR target_sub_chat_id=?3
				UNION ALL SELECT 1 FROM agent_sessions WHERE parent_chat_id=?2
				UNION ALL SELECT 1 FROM desk_input_admissions WHERE session_id=?1 AND submission_status IN ('prepared','uncertain'))`
			if err := tx.QueryRowContext(ctx, forks, sid, row["chat_id"], row["sub_chat_id"]).Scan(&linked); err != nil || linked {
				return errors.New("office_desk_restore_reference_unverified")
			}
		}
		return nil
	})
}

// These references can independently restore the chat, continue a task or
// claim the same SDK history. Keep them outside a local Desk approval.
func officeDependencies(ctx context.Context, tx *sql.Tx, row doc) error {
	const refs = `SELECT EXISTS(
      SELECT 1 FROM chats WHERE source_chat_id=?1 OR (json_valid(ext) AND json_extract(ext,'$.fork.sourceChatId')=?1)
      UNION ALL SELECT 1 FROM rc_session_mappings WHERE chat_id=?1 OR sub_chat_id=?2
      UNION ALL SELECT 1 FROM task_run_logs WHERE chat_id=?1 OR sub_chat_id=?2
      UNION ALL SELECT 1 FROM scheduled_tasks WHERE source_chat_id=?1 OR source_sub_chat_id=?2
      UNION ALL SELECT 1 FROM data_import_records WHERE target_id IN (?1,?2,?3) OR source_id IN (?1,?2,?3)
      UNION ALL SELECT 1 FROM acp_workspace_map WHERE session_id IN (?1,?2,?3)
      UNION ALL SELECT 1 FROM cloud_entity_mapping WHERE local_entity_id IN (?1,?2,?3) OR previous_local_entity_id IN (?1,?2,?3)
      UNION ALL SELECT 1 FROM desktop_metadata_v2_entity_mapping WHERE local_entity_id IN (?1,?2,?3) OR previous_local_entity_id IN (?1,?2,?3)
      UNION ALL SELECT 1 FROM agent_turn_inputs WHERE (chat_id=?1 OR sub_chat_id=?2) AND state NOT IN ('completed','cancelled','failed')
      UNION ALL SELECT 1 FROM identity_claim_jobs WHERE state NOT IN ('published','completed')
      UNION ALL SELECT 1 FROM app_settings WHERE key='sidebarTaskLayout' AND (instr(value,?1)>0 OR instr(value,?2)>0)
    )`
	var found bool
	if err := tx.QueryRowContext(ctx, refs, row["chat_id"], row["sub_chat_id"], row["sdk_session_id"]).Scan(&found); err != nil || found {
		return errors.New("office_restore_reference_unverified")
	}
	return nil
}

// Include all members and empty directories in the approved namespaces.
// Only ordinary files with one link and a single NTFS stream qualify.
func officeSnapshot(w doc) (doc, error) {
	root, sdk := text(w["profile"]), text(w["sdk"])
	objects := doc{}
	var total int64
	add := func(path string, dir bool) error {
		v, n, e := offlineStat(path, dir, dir, 512<<20)
		total += n
		if e != nil || total > 1<<30 || len(objects) > 4096 {
			return errors.New("office_physical_store_unverified")
		}
		objects[path] = v
		return nil
	}
	if err := officeCheckPeers(root); err != nil {
		return nil, err
	}
	appRoot, e := officeAppRoot(root, sdk, text(w["owner_sha256"]))
	if e != nil || appRoot != w["app_root"] {
		return nil, errOfficeScope
	}
	for _, dir := range []string{root, sdk} {
		parent := filepath.Dir(dir)
		if parent == dir || parent == root || parent == sdk {
			return nil, errOfficeScope
		}
		if err := add(parent, true); err != nil {
			return nil, err
		}
		if err := add(dir, true); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"Local Storage", "Partitions", "identity-claim", "identity-transition", "IndexedDB", "Session Storage", "shell-outputs", "sandbox", "sensitive-vault"} {
		if hostfs.NewProbe().Entry(filepath.Join(root, name)).Status != "missing" {
			return nil, errors.New("office_profile_restore_source_unverified")
		}
	}
	for _, name := range []string{"app-data", "qwapp-identities", "identity-data", "file-history", "tmp", "logs/sessions", "drafts", "shell-outputs", "sensitive-vault"} {
		if hostfs.NewProbe().Entry(filepath.Join(sdk, name)).Status != "missing" {
			return nil, errors.New("office_sdk_restore_source_unverified")
		}
	}
	flag := filepath.Join(root, "identity-isolation.flag")
	if hostfs.NewProbe().Entry(flag).Status != "missing" {
		if err := add(flag, false); err != nil {
			return nil, err
		}
	}
	dirs := []string{filepath.Join(root, "data"), filepath.Join(sdk, "projects")}
	for _, rel := range []string{"identities", "v2"} {
		path := filepath.Join(sdk, rel)
		if hostfs.NewProbe().Entry(path).Status != "missing" {
			dirs = append(dirs, path)
		}
	}
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = add(path, entry.IsDir()); err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			for _, kind := range []string{"native", "app", "content"} {
				db := text(w[kind])
				if path == db || path == db+"-wal" || path == db+"-shm" {
					return nil
				}
			}
			if filepath.Dir(filepath.Dir(path)) == filepath.Join(sdk, "projects") && strings.HasSuffix(path, ".jsonl") && sdkID.MatchString(strings.TrimSuffix(filepath.Base(path), ".jsonl")) {
				for _, raw := range array(w["sessions"]) {
					row := obj(raw)
					if strings.EqualFold(filepath.Base(path), text(row["sdk_session_id"])+".jsonl") && path != row["transcript"] {
						return errors.New("office_duplicate_transcript")
					}
				}
				return nil
			}
			return errors.New("office_unknown_store_member")
		})
		if err != nil {
			return nil, err
		}
	}
	for _, kind := range []string{"native", "app", "content"} {
		if objects[text(w[kind])] == nil {
			return nil, errOfficeScope
		}
	}
	return objects, nil
}

func officeExpected(w doc, completed int) doc {
	objects := obj(w["objects"])
	out := doc{}
	for path, v := range objects {
		out[path] = v
	}
	if completed > 0 {
		for _, raw := range array(w["sessions"]) {
			delete(out, text(obj(raw)["transcript"]))
		}
	}
	for i := 1; i < completed; i++ {
		for path, v := range obj(obj(w["images"])[officeRoles[i]]) {
			before := obj(out[path])
			after := doc{}
			for k, item := range before {
				if k != "written" && k != "changed" {
					after[k] = item
				}
			}
			after["sha256"] = obj(v)["sha256"]
			after["bytes"] = fmt.Sprint(obj(v)["bytes"])
			out[path] = after
		}
	}
	return out
}

func officeView(w doc, completed int) error {
	current, err := officeSnapshot(w)
	if err != nil {
		return err
	}
	return officeMatch(w, completed, current)
}

func officeMatch(w doc, completed int, current doc) error {
	expected := officeExpected(w, completed)
	for path, v := range current {
		if obj(expected[path]) == nil {
			return errors.New("office_new_store_member")
		}
		if obj(expected[path])["changed"] == nil {
			actual := obj(v)
			if actual["changed"] != nil {
				obj(expected[path])["changed"] = actual["changed"]
				obj(expected[path])["written"] = actual["written"]
			}
		}
	}
	if !sameJSON(current, expected) {
		return errors.New("office_frozen_members_or_contents_changed")
	}
	return nil
}
