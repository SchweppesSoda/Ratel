package frontrecords

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

const offlineSchema = "ratel.paseo-offline-registry.v1"

func paseoApprovedDirectories(root string) []doc {
	return []doc{
		{"path": root, "reason": "create and release the held paseo.pid startup lease"},
		{"path": filepath.Join(root, "agents"), "reason": "remove the approved registry entry under exclusive membership"},
	}
}

func offlineChild(p doc) (doc, error) {
	if p["schema_version"] == t3OfflineSchema {
		return t3Child(p)
	}
	w := obj(p["proof"])
	id := text(p["operation_id"])
	root := text(w["profile"])
	sid := text(w["selected"])
	if id == "" || hostfs.Local(root) == "" || hostfs.Local(text(w["native"])) == "" || hostfs.Local(text(w["manifest"])) == "" || !offlineUUID.MatchString(sid) || filepath.Join(root, "agents") != text(w["registry"]) {
		return nil, errors.New("paseo_offline_invalid_plan")
	}
	scope := obj(p["scope"])
	if scope["client"] != "paseo" || !sameJSON(scope["record_ids"], []string{sid}) ||
		!sameJSON(p["approved_directory_metadata"], paseoApprovedDirectories(root)) || p["startup_lease"] != filepath.Join(root, "paseo.pid") {
		return nil, errors.New("paseo_offline_scope_changed")
	}
	child := doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": id + "-1", "mutation_family": "delete_paseo_frontend", "writer": "paseo_offline_registry", "target": doc{"codex_home": root, "storage_id": "storage-" + sha([]byte(root))[:16]}, "scope": scope, "actions": []doc{{"action_id": "paseo-registry:" + sid, "kind": "delete_paseo_frontend", "record_id": sid, "parent_sha256": p["plan_sha256"]}}, "authorization": doc{"blockers": []doc{}}}
	h, e := legacy.PlanHash(child)
	child["plan_sha256"] = h
	return child, e
}
func offlineResult(verb string, p doc, goal string, modified, started bool, reason string) (any, int, bool) {
	id := text(p["operation_id"])
	out := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": "operation", "subcommand": verb, "operation_id": id, "plan_sha256": p["plan_sha256"], "scope": p["scope"], "modified": modified, "mutation_started": started, "goal_status": goal, "goal_satisfied": goal == "complete", "blockers": []doc{}}
	if verb == "apply" || verb == "run" || verb == "plan" {
		out["command"] = "delete"
	}
	if reason != "" {
		client := text(obj(p["scope"])["client"])
		if suffix, ok := strings.CutPrefix(reason, "paseo_offline_"); ok {
			reason = client + "_offline_" + suffix
		}
		out["blockers"] = []doc{previewBlock(client+"_offline_"+map[string]string{"apply": "approval_or_lease_failed", "run": "execution_failed", "plan": "plan_unavailable", "verify": "verification_unavailable", "status": "history_unavailable"}[verb], reason)}
	}
	switch goal {
	case "ready", "complete":
		return out, 0, true
	case "unknown":
		return out, 1, true
	default:
		return out, 3, true
	}
}
func offlineView(p doc, after bool) error {
	if p["schema_version"] == t3OfflineSchema {
		return t3View(p, after)
	}
	w := obj(p["proof"])
	o := options{"client": {"paseo"}, "paseo_bindings": {text(w["manifest"])}}
	v, e := offlineWitness(o, text(w["selected"]), after)
	if e != nil {
		return e
	}
	original := w
	if after {
		original = offlineAfter(w)
	}
	if !sameJSON(v, original) {
		return errors.New("paseo_offline_frozen_file_or_owner_changed")
	}
	return nil
}
func offlinePlan(o options) (doc, error) {
	var empty doc
	if len(o["record_id"]) != 1 || len(o["engine"]) > 1 || len(o["engine"]) == 1 && last(o, "engine") != "codex" {
		return empty, errors.New("paseo_offline_exact_record_required")
	}
	allowed := strings.Fields("client paseo_bindings paseo_root engine record_id operation_id out delete_action format json progress clients_closed yes platform")
	for k := range o {
		if !slices.Contains(allowed, k) {
			return empty, errors.New("paseo_offline_selector_unqualified")
		}
	}
	if plat := last(o, "platform"); plat != "" && plat != "windows" {
		return empty, errors.New("paseo_offline_windows_required")
	}
	sid := last(o, "record_id")
	w, e := offlineWitness(o, sid, false)
	if e != nil {
		return empty, e
	}
	root := text(w["profile"])
	if hostfs.NewProbe().Entry(filepath.Join(root, "paseo.pid")).Status != "missing" {
		return empty, errors.New("paseo_offline_existing_pid_record")
	}
	id := last(o, "operation_id")
	if id == "" {
		var r [12]byte
		if _, e := rand.Read(r[:]); e != nil {
			return nil, e
		}
		id = "paseo-bound-" + hex.EncodeToString(r[:])
	}
	path, e := legacy.PlanLocation(id, last(o, "out"))
	if e != nil {
		return nil, e
	}
	canonical, e := legacy.PlanLocation(id, "")
	if e != nil {
		return nil, e
	}
	for _, p := range []string{path, canonical} {
		if !outsideRoot(p, root) || !outsideRoot(p, text(w["native"])) {
			return nil, errors.New("paseo_offline_plan_overlaps_store")
		}
	}
	out := doc{"schema_version": offlineSchema, "document_type": "operation_plan", "command": "delete", "subcommand": "plan", "operation_id": id, "plan_path": path, "scope": doc{"client": "paseo", "record_ids": []string{sid}}, "actions": []doc{{"action_id": "paseo-registry:" + sid, "kind": "delete_paseo_frontend", "path": filepath.Join(root, "agents", sid+".json")}}, "counts": doc{"action_count": 1, "batch_count": 1}, "proof": w, "goal_status": "ready", "goal_satisfied": false, "modified": false, "mutation_started": false, "blockers": []doc{}}
	out["approved_directory_metadata"] = paseoApprovedDirectories(root)
	out["startup_lease"] = filepath.Join(root, "paseo.pid")
	h, e := legacy.PlanHash(out)
	if e != nil {
		return nil, e
	}
	out["plan_sha256"] = h
	ch, e := offlineChild(out)
	if e != nil {
		return nil, e
	}
	if e = offlineView(out, false); e != nil {
		return nil, e
	}
	if e = publishOfflinePlan(canonical, path, root, out, ch); e != nil {
		return nil, &offlinePublication{e}
	}
	return out, nil
}

func offlineTransaction(p doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	return paseoTransaction(p, tx, mark, nil)
}

func paseoTransaction(p doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint, runNative func() error) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "blocked"}
	w := obj(p["proof"])
	root, sid := text(w["profile"]), text(w["selected"])
	nativeRoot, dir := text(w["native"]), text(w["registry"])
	target := filepath.Join(dir, sid+".json")
	bins := []string{}
	raw := w["runtimes"]
	if v, ok := raw.([]string); ok {
		bins = v
	} else {
		for _, v := range array(raw) {
			bins = append(bins, text(v))
		}
	}
	view := offlineView
	if runNative != nil {
		view = paseoJointView
	}
	if e := view(p, false); e != nil {
		return r, e
	}
	if e := offlineClosed("paseo", root, bins); e != nil {
		return r, e
	}
	fences := map[string]bool{root: true, nativeRoot: true, filepath.Dir(text(w["manifest"])): true}
	if runNative != nil {
		for _, key := range []string{"pi_agent_dir", "cli_user_home"} {
			if home := text(w[key]); home != "" {
				fences[home] = true
			}
		}
		for _, key := range []string{"claude_bin", "pi_bin", "antigravity_bin"} {
			if bin := text(w[key]); bin != "" {
				fences[filepath.Dir(bin)] = true
			}
		}
	}
	for _, b := range bins {
		fences[filepath.Dir(b)] = true
	}
	receipt, body, e := offlineMarker(p)
	if e != nil {
		return r, e
	}
	fences[filepath.Dir(receipt)] = true
	for _, path := range sorted(fences) {
		release, e := hostfs.FenceDirectory(path)
		if e != nil {
			return r, e
		}
		defer release()
	}
	source, e := hostfs.StartFileTransaction()
	if e != nil {
		return r, e
	}
	defer source.Close()
	if hostfs.NewProbe().Entry(filepath.Join(root, "paseo.pid")).Status != "missing" {
		return r, errors.New("paseo_offline_existing_pid_record")
	}
	aid := "paseo-registry:" + sid
	if e = freezeOfflineDirectory(tx, w, dir, aid, mark); e != nil {
		return r, e
	}
	for _, name := range offlineMissing {
		if e = source.Reserve(filepath.Join(root, name)); e != nil {
			return r, fmt.Errorf("paseo_offline_missing_source_changed: %w", e)
		}
	}
	objects := obj(w["objects"])
	if path := filepath.Join(root, "config.json"); runNative != nil && objects[path] == nil {
		if e = source.Reserve(path); e != nil {
			return r, errors.New("paseo_joint_config_changed")
		}
	}
	if e = view(p, false); e != nil {
		return r, fmt.Errorf("paseo_offline_held_view: %w", e)
	}
	for _, path := range sorted(objects) {
		want := obj(objects[path])
		// The AGY executor opens the approved image with zero sharing.
		// Its pinned identity is rechecked after that lease is released.
		if want["directory"] == true || path == target || runNative != nil && path == w["antigravity_bin"] {
			continue
		}
		share := uint32(windows.FILE_SHARE_READ)
		if slices.Contains(bins, path) {
			share = 0
		}
		f, e := offlineHandle(path, windows.GENERIC_READ, share, false)
		if e != nil {
			return r, fmt.Errorf("paseo_offline_file_lease: %w", e)
		}
		defer f.Close()
		got, _, e := offlineHeld(f, false, false, 768<<20)
		if e != nil || !sameJSON(got, want) {
			return r, errors.New("paseo_offline_held_bytes_or_identity_changed")
		}
	}
	selected, e := tx.Open(target, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
	if e != nil {
		return r, e
	}
	defer selected.Close()
	selectedState, _, e := offlineHeld(selected, false, false, 4<<20)
	if e != nil || !sameJSON(selectedState, objects[target]) {
		return r, errors.New("paseo_offline_selected_file_changed")
	}
	pid, e := offlinePID(root)
	if e != nil {
		return r, e
	}
	defer pid.Close()
	if e = offlineClosed("paseo", root, bins); e != nil {
		return r, e
	}
	if runNative != nil {
		if e = runNative(); e != nil {
			return r, e
		}
		if bin := text(w["antigravity_bin"]); bin != "" {
			heldBin, err := offlineHandle(bin, windows.GENERIC_READ, 0, false)
			if err != nil {
				return r, errors.New("paseo_joint_native_runtime_changed")
			}
			defer heldBin.Close()
			state, _, err := offlineHeld(heldBin, false, false, 768<<20)
			if err != nil || !sameJSON(state, objects[bin]) {
				return r, errors.New("paseo_joint_native_runtime_changed")
			}
		}
		current, _, err := offlineHeld(selected, false, false, 4<<20)
		if err != nil || !sameJSON(current, objects[target]) {
			return r, errors.New("paseo_joint_selected_file_changed")
		}
		if e = offlineClosed("paseo", root, bins); e != nil {
			return r, e
		}
		if hostfs.NewProbe().Entry(text(w["absent_desktop_replica"])).Status != "missing" {
			return r, errors.New("paseo_joint_desktop_replica_changed")
		}
		held, _, err := offlineStat(nativeRoot, true, true, 0)
		if err != nil || !sameJSON(held, objects[nativeRoot]) {
			return r, errors.New("paseo_joint_native_root_changed")
		}
	}
	if e = selected.Close(); e != nil {
		return r, e
	}
	if e = tx.Remove(target); e != nil {
		return r, e
	}
	if e = stageOfflineProof(tx, receipt, body); e != nil {
		return r, e
	}
	if e = mark(aid, "mutation_observed", true); e != nil {
		return r, e
	}
	r.Modified = true
	// Only the explicitly approved Paseo profile has temporary name leases.
	source.Close()
	r.Goal = "complete"
	r.ScanComplete = true
	r.Verified = []string{aid}
	return r, nil
}

type offlineRunner struct {
	joint       bool
	view        func(doc, bool) error
	transaction func(doc, *hostfs.FileTransaction, legacy.Checkpoint) (legacy.BatchResult, error)
}

func (runner offlineRunner) write(p doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	defer tx.Close()
	r, e := runner.transaction(p, tx, mark)
	if e != nil {
		return r, e
	}
	commit, e := offlineCommitted(p)
	if e != nil || !commit {
		r.Goal = "unknown"
		r.ScanComplete = false
		r.Verified = nil
		return r, errors.New("paseo_offline_commit_receipt_unverified")
	}
	if e = runner.view(p, true); e != nil {
		r.Goal = "unknown"
		r.ScanComplete = false
		r.Verified = nil
		return r, e
	}
	return r, mark(r.Verified[0], "verified", false)
}

func offlineOperate(verb string, p doc, o options) (any, int, bool) {
	ch, e := offlineChild(p)
	if e != nil {
		return offlineResult(verb, p, "blocked", false, false, e.Error())
	}
	runner := offlineRunner{view: offlineView, transaction: offlineTransaction}
	if p["schema_version"] == t3OfflineSchema {
		runner.transaction = t3Transaction
	}
	return runner.operate(verb, p, ch, o)
}

// A joint plan is published by its parent coordinator. The frontend's journal
// is created only on authorized apply, never by a status or verification read.
func jointOfflineFront(verb string, p, ch doc, view func(doc, bool) error,
	transaction func(doc, *hostfs.FileTransaction, legacy.Checkpoint) (legacy.BatchResult, error)) (doc, error) {
	runner := offlineRunner{joint: true, view: view, transaction: transaction}
	result, _, _ := runner.operate(verb, p, ch, nil)
	out := obj(result)
	if blocks, ok := out["blockers"].([]doc); ok && len(blocks) > 0 {
		return out, errors.New(text(blocks[0]["message"]))
	}
	return out, nil
}

func (runner offlineRunner) operate(verb string, p, ch doc, o options) (any, int, bool) {
	w := obj(p["proof"])
	root := text(w["profile"])
	previouslyCompleted := false
	fail := func(goal string, m, s bool, e error) (any, int, bool) {
		result, rc, handled := offlineResult(verb, p, goal, m, s, e.Error())
		if previouslyCompleted && goal == "unknown" {
			obj(result)["previously_completed"] = true
		}
		return result, rc, handled
	}
	id := text(p["operation_id"])
	cid := text(ch["operation_id"])
	j, e := legacy.LookupBatch(root, cid)
	if runner.joint && errors.Is(e, os.ErrNotExist) {
		commit, err := offlineCommitted(p)
		if commit || err != nil {
			return fail("unknown", commit, commit, errors.New("paseo_offline_commit_journal_incomplete"))
		}
		if err := runner.view(p, false); err != nil {
			return fail("blocked", false, false, err)
		}
		if verb != "apply" {
			return offlineResult(verb, p, "ready", false, false, "")
		}
		if err := legacy.AcceptBatch(root, ch); err != nil {
			return fail("blocked", false, false, err)
		}
		j, e = legacy.LookupBatch(root, cid)
	}
	if e != nil {
		m, s, err := legacy.InterruptedFacts(root, cid, text(ch["plan_sha256"]))
		if runner.joint && err != nil {
			changed, attempted := legacy.ContendedBatchFacts(root, cid, text(ch["plan_sha256"]))
			m, s = m || changed, s || attempted
		}
		commit, _ := offlineCommitted(p)
		return fail("unknown", m || commit, s || commit, e)
	}
	binding := j.Plan
	if binding == nil {
		binding = j.Receipt
	}
	if binding == nil || binding["plan_sha256"] != ch["plan_sha256"] {
		return fail("blocked", false, false, errors.New("paseo_offline_immutable_approval_mismatch"))
	}
	dirs := offlineDirectories(p)
	aid := text(ch["actions"].([]doc)[0]["action_id"])
	m, s := false, false
	goal := "ready"
	for _, part := range []doc{j.State, j.Result, j.Receipt} {
		m = m || part["modified"] == true
		s = s || part["mutation_started"] == true
		if m || s || part["goal_status"] == "blocked" {
			if g := text(part["goal_status"]); g != "" {
				goal = g
			}
		}
	}
	// Only an interrupted, unfinished lease may need a fresh clock check.
	// After a recorded outcome, later directory edits belong to other work.
	if j.Locked && j.State["phase"] == "executing" && j.DirectoryClockChanged(aid, dirs) {
		m = true
	}
	commit, ce := offlineCommitted(p)
	if ce != nil {
		return fail("unknown", m || commit, s || commit, ce)
	}
	if commit && !s {
		return fail("unknown", true, true, errors.New("paseo_offline_commit_journal_incomplete"))
	}
	// Reopening a product may change its frozen image. The original paired
	// commit evidence and completed child result still describe that batch.
	if runner.joint && commit {
		result := j.Result
		satisfied := result["goal_satisfied"] == true
		if j.Receipt != nil {
			// LookupBatch validates the compact receipt schema and digest.
			result = j.Receipt
			satisfied = result["exact_goal_satisfied"] == true && result["full_scope_satisfied"] == true
		}
		previouslyCompleted = satisfied && result["operation_id"] == cid && result["plan_sha256"] == ch["plan_sha256"] &&
			result["goal_status"] == "complete" && result["modified"] == true && result["mutation_started"] == true
	}
	m = m || commit
	if invalid := last(o, "paseo_offline_invalid"); invalid != "" {
		return fail("blocked", m, s, errors.New(invalid))
	}
	if asked := last(o, "operation_id"); !runner.joint && (verb == "apply" && asked == "" || asked != "" && asked != id) {
		return fail("blocked", m, s, errors.New("paseo_offline_operation_id_mismatch"))
	}
	if verb == "apply" || verb == "run" {
		if !runner.joint && (last(o, "authorized_plan_sha256") != p["plan_sha256"] || last(o, "clients_closed") != "true") {
			return fail("blocked", m, s, errors.New("paseo_offline_exact_hash_and_closed_clients_required"))
		}
		if !m && !s && !j.Locked {
			tx, e := hostfs.StartFileTransaction()
			if e != nil {
				return fail("blocked", false, false, e)
			}
			defer tx.Close()
			result, e := legacy.ExecuteOfflineGroup(root, ch, tx, dirs, func(cp legacy.Checkpoint) (legacy.BatchResult, error) {
				return runner.write(p, tx, cp)
			})
			if e != nil {
				commit, _ := offlineCommitted(p)
				modified, started, _ := legacy.InterruptedFacts(root, cid, text(ch["plan_sha256"]))
				if interrupted, err := legacy.LookupBatch(root, cid); err == nil && interrupted.Locked &&
					interrupted.Plan["plan_sha256"] == ch["plan_sha256"] && interrupted.State["phase"] == "executing" {
					modified = modified || interrupted.DirectoryClockChanged(aid, dirs)
				}
				return fail("unknown", m || modified || commit, s || started || commit, e)
			}
			m, s = result["modified"] == true, result["mutation_started"] == true
			goal = text(result["goal_status"])
			if !s && !m && goal != "complete" {
				msg := "paseo_offline_preflight_failed"
				for _, b := range array(result["blockers"]) {
					if v := text(obj(b)["message"]); v != "" {
						msg = v
						break
					}
				}
				if bs, ok := result["blockers"].([]doc); ok && len(bs) > 0 {
					msg = text(bs[0]["message"])
				}
				return fail("blocked", m, s, errors.New(msg))
			}
			commit, ce = offlineCommitted(p)
			if ce != nil {
				return fail("unknown", m, s, ce)
			}
		}
	}
	if verb == "status" && goal == "blocked" && !m && !s {
		return fail("blocked", false, false, errors.New("paseo_offline_previous_preflight_blocked"))
	}
	// Check what remains under the original approval without replaying an
	// interrupted lease. An intact frontend is not a commit receipt.
	if runner.joint && verb == "verify" && !commit && (j.Locked || m || s) {
		if e := runner.view(p, false); e != nil {
			return fail("unknown", m, s, e)
		}
		return fail("unknown", m, s, errors.New("paseo_offline_approved_frontend_still_present"))
	}
	if j.Locked && !commit {
		return fail("unknown", m, s, errors.New("paseo_offline_unresolved_attempt"))
	}
	if !runner.joint && verb == "status" && goal == "complete" && m && s {
		return offlineResult(verb, p, "complete", m, s, "")
	}
	if commit && s {
		if e := runner.view(p, true); e == nil {
			return offlineResult(verb, p, "complete", true, true, "")
		} else {
			return fail("unknown", true, true, e)
		}
	}
	if m || s {
		return fail("unknown", m, s, errors.New("paseo_offline_attempt_without_commit_proof"))
	}
	if e := runner.view(p, false); e != nil {
		return fail("unknown", false, false, e)
	}
	return offlineResult(verb, p, "ready", false, false, "")
}
func boundOfflineWrite(words []string, o options) (any, int, bool) {
	v := last(o, "delete_action")
	if len(words) == 1 && words[0] == "delete" && (v == "plan" || v == "run") {
		client := last(o, "client")
		switch {
		case client == "workbuddy":
			return buddyPlan(o)
		case client == "qwenwork" && len(o["qwenwork_sdk_root"]) > 0:
			return officePlan(o)
		case client == "t3code" && len(o["t3code_bindings"]) > 0:
			return t3DatabasePlan(o)
		case client != "paseo" || len(o["paseo_bindings"]) == 0:
			return nil, 0, false
		}
		if v == "run" && (last(o, "clients_closed") != "true" || last(o, "yes") != "true") {
			return offlineResult("run", doc{"scope": doc{"client": "paseo"}}, "blocked", false, false, "paseo_offline_run_requires_yes_and_closed_clients")
		}
		p, e := offlinePlan(o)
		if e != nil {
			var publication *offlinePublication
			if errors.As(e, &publication) {
				return offlineResult(v, doc{"scope": doc{"client": "paseo"}}, "blocked", false, false, publication.Error())
			}
			return deletePreviewWithOfflineReason(o, e.Error())
		}
		if v == "plan" {
			return p, 0, true
		}
		opts := options{}
		for k, vs := range o {
			opts[k] = vs
		}
		opts["authorized_plan_sha256"] = []string{text(p["plan_sha256"])}
		return offlineOperate("run", p, opts)
	}
	if len(words) == 1 && words[0] == "delete" && last(o, "delete_action") == "apply" {
		v = "apply"
	} else if len(words) == 2 && words[0] == "operation" && (words[1] == "status" || words[1] == "verify") {
		v = words[1]
	} else {
		return nil, 0, false
	}
	path := last(o, "plan")
	if path == "" {
		var e error
		path, e = legacy.PlanLocation(last(o, "operation_id"), "")
		if e != nil {
			return nil, 0, false
		}
	}
	p, e := legacy.ReadPlan(path)
	if e == nil && p["schema_version"] == buddyOfflineSchema {
		return buddyOperate(v, p, path, o)
	}
	if e == nil && p["schema_version"] == officeSchemaOffline {
		return officeOperate(v, p, o, path)
	}
	if e != nil || p["schema_version"] != offlineSchema && p["schema_version"] != t3OfflineSchema {
		return nil, 0, false
	}
	canonical, err := legacy.PlanLocation(text(p["operation_id"]), "")
	if err != nil {
		return offlineResult(v, p, "blocked", false, false, "paseo_offline_plan_location_invalid")
	}
	stored, err := legacy.ReadPlan(canonical)
	if err != nil || !sameJSON(stored, p) {
		return offlineResult(v, p, "blocked", false, false, "paseo_offline_original_plan_changed")
	}
	checked := options{}
	for k, vs := range o {
		checked[k] = vs
	}
	supplied, suppliedErr := filepath.Abs(path)
	if suppliedErr != nil || !strings.EqualFold(supplied, canonical) && !strings.EqualFold(supplied, text(p["plan_path"])) {
		checked["paseo_offline_invalid"] = []string{"paseo_offline_plan_location_changed"}
	}
	allowed := strings.Fields("operation_id plan authorized_plan_sha256 clients_closed yes delete_action progress format json timeout verify_timeout")
	for k := range o {
		if !slices.Contains(allowed, k) {
			checked["paseo_offline_invalid"] = []string{"paseo_offline_recovery_selector_unqualified"}
		}
	}
	o = checked
	return offlineOperate(v, p, o)
}
