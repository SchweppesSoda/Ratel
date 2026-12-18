package frontrecords

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const deletionPreview = "ratel.integrated-session-preview.v1"

func integratedClient(client string) bool { return client == "workbuddy" || client == "qwenwork" }

func previewBlock(code, message string) doc {
	return doc{"blocker_code": code, "scope": "operation", "severity": "error", "retryable": false, "message": message}
}

func fileIdentity(path, kind string) ([]any, bool) {
	v := hostfs.NewProbe().Inspect(path, "session store", kind)
	if v.Info == nil {
		return nil, false
	}
	id, ok := hostfs.Identity(path, v.Info)
	if !ok || kind == "file" && id.Links != 1 {
		return nil, false
	}
	return []any{id.Device, json.Number(id.File)}, true
}

func selectedScopes(client string, opts options) ([]doc, []doc) {
	if offlineClient(client) {
		return boundScopes(client, opts, nil)
	}
	report, code := Run([]string{"records"}, opts)
	d, _ := report.(doc)
	blocks := []doc{}
	for _, key := range []string{"blockers", "errors"} {
		values, _ := d[key].([]doc)
		for _, v := range values {
			if k := text(v["blocker_code"]); k != "" {
				blocks = append(blocks, previewBlock(k, text(v["message"])))
			} else if message := text(v["message"]); message != "" {
				blocks = append(blocks, previewBlock(client+"_inventory_incomplete", message))
			}
		}
	}
	if code != 0 && len(blocks) == 0 {
		blocks = append(blocks, previewBlock(client+"_selection_unverified", "The requested selection could not be resolved."))
	}
	targets, _ := d["targets"].([]doc)
	scopes := []doc{}
	for _, target := range targets {
		record, _ := target["record_key"].(doc)
		store, _ := record["store"].(doc)
		root := text(store["path"])
		metadata, _ := target["record_metadata"].(doc)
		db := filepath.Join(root, "workbuddy.db")
		if client == "qwenwork" {
			db = filepath.Join(root, "data", "agents.db")
			if source := text(metadata["database_path"]); source != "" {
				db = source
			}
		}
		rootID, rootOK := fileIdentity(root, "dir")
		dbID, dbOK := fileIdentity(db, "file")
		if !rootOK || !dbOK {
			blocks = append(blocks, previewBlock(client+"_store_identity_unverified", "The profile or database identity could not be observed."))
			continue
		}
		row := doc{"record_id": target["record_id"], "root": root, "root_identity": rootID, "database": db, "database_identity": dbID, "classification": target["classification"], "record_kind": record["kind"]}
		switch client {
		case "workbuddy":
			// Bind only the selected record's metadata and unresolved ownership.
			// An in-place account change can leave every count and path intact.
			row["record_metadata_sha256"] = buddyHash(metadata)
			row["blocker_codes"] = target["blocker_codes"]
			if session, ok := metadata["session"].(doc); ok {
				row["session_user_id"] = session["user_id"]
			}
			row["mutation_kind"] = metadata["mutation_kind"]
			row["artifact_count"] = metadata["artifact_count"]
			row["artifact_directories"] = metadata["artifact_directories"]
			row["artifacts"] = metadata["artifacts"]
			row["ui_reference_count"] = metadata["ui_reference_count"]
			for _, k := range []string{"turn_interruption_count", "model_switch_event_count", "relation_keys_sha256", "space_history", "startup_merge"} {
				if v, ok := metadata[k]; ok {
					row[k] = v
				}
			}
			row["ui_sources"] = []doc{}
			refs, _ := target["references"].([]doc)
			for _, ref := range refs {
				row["ui_sources"] = append(row["ui_sources"].([]doc), doc{"path": ref["source"], "locator": ref["source_locator"]})
			}
		case "qwenwork":
			row["deleted_at"] = metadata["deleted_at"]
			row["sdk_root"] = metadata["sdk_root"]
			row["sdk_artifacts"] = metadata["sdk_artifacts"]
			row["cloud_reference_count"] = metadata["cloud_reference_count"]
			row["sub_chats"] = metadata["sub_chats"]
			row["message_count"] = metadata["message_count"]
			if metadata["database_path"] != nil {
				row["account_binding"] = metadata["account_binding"]
				row["physical_sources"] = metadata["physical_sources"]
				if metadata["metadata_contract"] != nil {
					row["chat_scope_sha256"] = metadata["chat_scope_sha256"]
					if dirs, ok := metadata["app_data_candidates"].([]string); ok {
						row["app_data_candidates"] = dirs
					}
				}
				row["turn_input_count"] = metadata["turn_input_count"]
			}
		}
		if codes, ok := target["blocker_codes"].([]string); ok {
			for _, code := range codes {
				blocks = append(blocks, previewBlock(code, "The selected record has an unresolved dependency."))
			}
		}
		scopes = append(scopes, row)
	}
	if client == "qwenwork" && last(opts, "qwenwork_sdk_root") != "" {
		if err := observeOfficeApps(last(opts, "qwenwork_sdk_root"), scopes); err != nil {
			return nil, append(blocks, previewBlock("office_app_bindings_unverified", "The selected desktop and app binding observations could not be verified."))
		}
		for _, row := range scopes {
			bindings, _ := row["app_bindings"].([]doc)
			for _, b := range bindings {
				if row["deleted_at"] != nil && b["creation_status"] == "accepted" {
					blocks = append(blocks, previewBlock("office_app_binding_still_accepted", "The native chat is marked deleted but a matching app binding is still accepted."))
					break
				}
			}
		}
	}
	return scopes, blocks
}

func deletePreview(opts options) (any, int, bool) {
	return deletePreviewWithOfflineReason(opts, "")
}

func deletePreviewWithOfflineReason(opts options, qualification string) (any, int, bool) {
	client := last(opts, "client")
	verb := last(opts, "delete_action")
	d := doc{"schema_version": deletionPreview, "document_type": "deletion_preview", "command": "delete", "subcommand": verb, "scope": doc{"client": client}, "actions": []doc{}, "child_batches": []doc{}, "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false}
	deny := func(code, message string) (any, int, bool) {
		d["blockers"] = []doc{previewBlock(code, message)}
		return d, 1, true
	}
	allowed := strings.Fields("client delete_action record_id thread_id project all_projects engine platform format progress json out appdata")
	allowed = append(allowed, client+"_root")
	if offlineClient(client) {
		allowed = append(allowed, client+"_bindings")
	}
	if verb == "run" {
		allowed = append(allowed, "yes", "clients_closed", "timeout", "verify_timeout")
	}
	if client == "qwenwork" {
		allowed = append(allowed, "qwenwork_sdk_root")
	}
	for key, v := range opts {
		if len(v) > 0 && !slices.Contains(allowed, key) {
			return deny("integrated_selection_unverified", "The preview cannot resolve --"+strings.ReplaceAll(key, "_", "-")+".")
		}
	}
	if len(opts["record_id"])+len(opts["thread_id"])+len(opts["project"])+len(opts["all_projects"]) == 0 {
		return deny("integrated_selection_required", "Supply a record or project selector.")
	}
	var scopes, blockers []doc
	var binding *explicitManifest
	if offlineClient(client) {
		var err error
		if binding, err = bindingForPreview(client, opts); err != nil {
			return deny(client+"_bound_selection_unverified", err.Error())
		}
		scopes, blockers = boundScopes(client, opts, binding)
	} else {
		scopes, blockers = selectedScopes(client, opts)
	}
	if qualification != "" {
		blockers = append(blockers, previewBlock(client+"_offline_scope_unqualified", qualification))
	}
	if len(scopes) == 0 && len(blockers) == 0 {
		blockers = append(blockers, previewBlock(client+"_selection_empty", "The selection has no matching local record."))
	}
	if len(scopes) != 0 {
		if offlineClient(client) {
			blockers = append(blockers, previewBlock(client+"_offline_writer_unverified", "The frontend and its referenced native stores need an uninterrupted, physically bound writer and a recoverable order of commits."))
		} else if client == "workbuddy" {
			blockers = append(blockers, previewBlock("workbuddy_writer_closure_unverified", "The observed database, recorded artifacts and UI references require a single qualified writer census and recoverable after-state."))
		} else {
			blockers = append(blockers, previewBlock("office_writer_closure_unverified", "The selected chat references a profile, its SDK and possible Chromium drafts. Ownership and the two ordered batches must be verified together."))
		}
	}
	d["scope"] = doc{"client": client, "record_ids": stringList(opts["record_id"]), "thread_ids": stringList(opts["thread_id"]), "projects": stringList(opts["project"]), "all_projects": last(opts, "all_projects") == "true", "engines": stringList(opts["engine"])}
	d["observed_targets"], d["blockers"] = scopes, blockers
	if len(scopes) == 0 {
		return d, 1, true
	}
	var roots, excluded []string
	var e error
	if offlineClient(client) {
		roots = []string{binding.root}
		if binding.path != "" {
			d["binding_manifest"] = binding.path
		} else {
			d["binding_discovery"] = true
		}
		excluded = append(excluded, binding.desktops...)
		for _, store := range binding.stores {
			excluded = append(excluded, store.root)
			if store.agent != "" {
				excluded = append(excluded, store.agent)
			}
		}
	} else {
		roots, e = profiles(client, opts)
	}
	if e != nil {
		return deny("integrated_store_identity_unverified", e.Error())
	}
	d["profile_roots"] = roots
	if sdk := last(opts, "qwenwork_sdk_root"); sdk != "" {
		d["sdk_root"] = sdk
	}
	if offlineClient(client) {
		again, blocks := boundScopes(client, opts, nil)
		if len(blocks) != 0 || !sameJSON(scopes, again) {
			return deny("binding_observation_changed", "The bound selection changed while preparing its preview.")
		}
	} else {
		for _, row := range scopes {
			dir, ok := fileIdentity(text(row["root"]), "dir")
			db, exists := fileIdentity(text(row["database"]), "file")
			if !ok || !exists || !slicesEqualID(dir, row["root_identity"].([]any)) || !slicesEqualID(db, row["database_identity"].([]any)) {
				return deny("integrated_store_identity_changed", "The selected physical store changed during observation.")
			}
		}
	}
	var nonce [12]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return deny("preview_id_unavailable", e.Error())
	}
	id := client + "-preview-" + hex.EncodeToString(nonce[:])
	d["operation_id"] = id
	path, e := legacy.PlanLocation(id, last(opts, "out"))
	if e != nil {
		return deny("preview_export_failed", e.Error())
	}
	excluded = append(excluded, roots...)
	for _, row := range scopes {
		if sdk := text(row["sdk_root"]); sdk != "" {
			excluded = append(excluded, sdk)
		}
	}
	for _, root := range excluded {
		if r, e := filepath.Rel(root, path); e == nil && (r == "." || filepath.IsLocal(r)) {
			return deny("preview_overlaps_session_store", "The output must be outside the observed profile and SDK directories.")
		}
	}
	d["plan_path"] = path
	d["plan_sha256"], e = legacy.PlanHash(d)
	if e == nil {
		e = legacy.SavePlan(path, d)
	}
	if e != nil {
		return deny("preview_export_failed", e.Error())
	}
	return d, 1, true
}

// DeleteOperation projects local dependencies for the same selectors as records.
// Preview files contain no dispatchable actions and cannot authorize a joined cleanup.
func DeleteOperation(words []string, opts options) (any, int, bool) {
	if result, code, handled := boundOfflineWrite(words, opts); handled {
		return result, code, true
	}
	c := last(opts, "client")
	if len(words) == 1 && words[0] == "delete" && (integratedClient(c) || offlineClient(c)) && (last(opts, "delete_action") == "plan" || last(opts, "delete_action") == "run") {
		return deletePreview(opts)
	}
	verb := ""
	if len(words) == 1 && words[0] == "delete" && last(opts, "delete_action") == "apply" {
		verb = "apply"
	}
	if len(words) == 2 && words[0] == "operation" && (words[1] == "verify" || words[1] == "status") {
		verb = words[1]
	}
	if verb == "" {
		return nil, 0, false
	}
	id, path := last(opts, "operation_id"), last(opts, "plan")
	if path == "" {
		if !strings.HasPrefix(id, "workbuddy-") && !strings.HasPrefix(id, "qwenwork-") && !strings.HasPrefix(id, "paseo-") && !strings.HasPrefix(id, "t3code-") {
			return nil, 0, false
		}
		var err error
		path, err = legacy.PlanLocation(id, "")
		if err != nil {
			return nil, 0, false
		}
	}
	p, err := legacy.ReadPlan(path)
	if err != nil {
		return nil, 0, false
	}
	scope, _ := p["scope"].(doc)
	client := text(scope["client"])
	if !integratedClient(client) && !offlineClient(client) {
		return nil, 0, false
	}
	if p["schema_version"] != deletionPreview {
		if offlineClient(client) {
			return offlineHistory(p, opts, verb, path)
		}
		return historicalObservation(p, opts, verb)
	}
	d := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": words[0], "subcommand": verb, "operation_id": p["operation_id"], "plan_sha256": p["plan_sha256"], "scope": scope, "modified": false, "mutation_started": false, "goal_satisfied": false, "goal_status": "blocked", "blockers": p["blockers"]}
	if id != "" && id != p["operation_id"] || verb == "apply" && last(opts, "authorized_plan_sha256") != p["plan_sha256"] {
		d["blockers"] = []doc{previewBlock("preview_approval_mismatch", "The operation ID or supplied digest differs from the preview.")}
	} else if verb == "verify" {
		view, err := previewSelection(p, scope)
		if err == nil {
			current, _ := selectedScopes(text(scope["client"]), view)
			d["current_targets"] = current
			approved, _ := legacy.CanonicalJSON(p["observed_targets"])
			observed, _ := legacy.CanonicalJSON(current)
			if len(current) != 0 && string(approved) == string(observed) {
				d["preview_revalidated"] = true
				return d, 3, true
			}
		}
		d["goal_status"] = "unknown"
		d["blockers"] = []doc{previewBlock("integrated_preview_changed", "The current selection could not reproduce the original physical observation.")}
		return d, 1, true
	}
	return d, 3, true
}

func previewSelection(p, scope doc) (options, error) {
	client := text(scope["client"])
	out := options{"client": {client}}
	fields := map[string]any{client + "_root": p["profile_roots"], "record_id": scope["record_ids"], "thread_id": scope["thread_ids"], "project": scope["projects"], "engine": scope["engines"]}
	for k, raw := range fields {
		items, ok := raw.([]any)
		if !ok || len(items) > 256 || k == client+"_root" && len(items) == 0 {
			return nil, errors.New("invalid preview selectors")
		}
		for _, item := range items {
			s := text(item)
			if s == "" || k == client+"_root" && hostfs.Local(s) == "" {
				return nil, errors.New("invalid preview selection")
			}
			out[k] = append(out[k], s)
		}
	}
	if scope["all_projects"] == true {
		out["all_projects"] = []string{"true"}
	}
	if sdk := text(p["sdk_root"]); sdk != "" {
		if client != "qwenwork" || hostfs.Local(sdk) == "" {
			return nil, errors.New("invalid preview SDK root")
		}
		out["qwenwork_sdk_root"] = []string{sdk}
	}
	if offlineClient(client) && p["binding_discovery"] != true {
		path := text(p["binding_manifest"])
		if hostfs.Local(path) == "" {
			return nil, errors.New("invalid binding manifest")
		}
		out[client+"_bindings"] = []string{path}
	}
	return out, nil
}

func historyActions(p doc, client string) ([]doc, error) {
	items, ok := p["actions"].([]any)
	if p["schema_version"] != "larj.operation-plan.v1" || p["document_type"] != "operation_plan" || !ok || len(items) == 0 || len(items) > 256 {
		return nil, errors.New("unverified historical action set")
	}
	batches, _ := p["child_batches"].([]any)
	if len(batches) == 0 || len(batches) > len(items) {
		return nil, errors.New("unverified historical batches")
	}
	storeRoots := map[string]string{}
	stores, _ := p["storages"].([]any)
	for _, raw := range stores {
		store, _ := raw.(doc)
		id, path := text(store["storage_id"]), text(store["path"])
		if id == "" || hostfs.Local(path) == "" || storeRoots[id] != "" {
			return nil, errors.New("invalid original physical stores")
		}
		storeRoots[id] = path
	}
	byAction := map[string]doc{}
	for _, raw := range batches {
		b, ok := raw.(doc)
		if !ok {
			return nil, errors.New("invalid batch")
		}
		if _, err := legacy.ChildDocument(p, b); err != nil {
			return nil, err
		}
		ids, _ := b["action_ids"].([]any)
		for _, key := range ids {
			aid := text(key)
			if aid == "" || byAction[aid] != nil {
				return nil, errors.New("ambiguous action binding")
			}
			byAction[aid] = b
		}
	}
	if len(byAction) != len(items) {
		return nil, errors.New("incomplete historical action binding")
	}
	result := []doc{}
	for _, raw := range items {
		a, _ := raw.(doc)
		impact, _ := a["impact"].(doc)
		payload, _ := impact["external_action_payload"].(doc)
		key := "workbuddy_session_evidence"
		switch text(a["kind"]) {
		case "delete_workbuddy_session", "remove_workbuddy_ui_reference":
			if client != "workbuddy" {
				return nil, errors.New("unexpected WorkBuddy action")
			}
		case "delete_office_artifacts", "delete_office_frontend":
			if client != "qwenwork" {
				return nil, errors.New("unexpected Office action")
			}
			key = "office_session_evidence"
		default:
			return nil, errors.New("unsupported historical action")
		}
		ev, _ := payload[key].(doc)
		aid := text(a["action_id"])
		binding, _ := a["binding"].(doc)
		batch := byAction[aid]
		target, _ := a["target"].(doc)
		sid, kind := text(batch["storage_id"]), text(a["kind"])
		root := storeRoots[sid]
		if ev == nil || batch == nil || sid == "" || root == "" || text(binding["action_id"]) != aid || text(binding["storage_id"]) != sid || text(target["storage_id"]) != sid || text(binding["kind"]) != kind || text(batch["mutation_family"]) != kind || text(batch["location"]) != root || text(impact["external_storage_root"]) != root || !slices.Equal(python(binding["impact"], true), python(impact, true)) {
			return nil, errors.New("unverified historical evidence")
		}
		if client == "workbuddy" {
			if text(ev["root"]) != root || text(ev["session_id"]) == "" || text(ev["session_id"]) != text(target["thread_id"]) {
				return nil, errors.New("original WorkBuddy store mismatch")
			}
		} else {
			profile, sdk := text(ev["profile_root"]), text(ev["sdk_root"])
			if text(ev["client"]) != client || !slices.ContainsFunc(stores, func(v any) bool {
				s, _ := v.(doc)
				return text(s["path"]) == profile && s["label"] == "qwenwork profile"
			}) || kind == "delete_office_frontend" && root != profile || kind == "delete_office_artifacts" && (root != sdk || text(ev["role"]) != "sdk") {
				return nil, errors.New("original Office profile or SDK mismatch")
			}
		}
		delete(byAction, aid)
		result = append(result, ev)
	}
	return result, nil
}
