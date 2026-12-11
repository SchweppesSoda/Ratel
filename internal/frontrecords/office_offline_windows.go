package frontrecords

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const officeSchemaOffline = "ratel.qwenwork-desk-offline.v1"

var officeRoles = []string{"sdk", "native", "app"}
var officeKinds = []string{"delete_office_artifacts", "soft_delete_office_chats", "delete_office_desk_bindings"}

func officeActions(w doc) []doc {
	var transcripts []string
	for _, v := range array(w["sessions"]) {
		transcripts = append(transcripts, text(obj(v)["transcript"]))
	}
	a := []doc{}
	for i, role := range officeRoles {
		action := doc{"kind": officeKinds[i], "action_id": "office:" + role, "record_ids": w["selected"]}
		if i == 0 {
			action["files"] = transcripts
		} else {
			action["database"] = w[role]
			action["content_database"] = w["content"]
			action["after"] = obj(w["images"])[role]
		}
		a = append(a, action)
	}
	return a
}

func officeBatches(id string, w doc) []doc {
	batches := []doc{}
	for i, key := range []string{"sdk", "profile", "app_root"} {
		root := text(w[key])
		b := doc{"child_operation_id": id + "-" + officeRoles[i], "storage_id": "storage-" + sha([]byte(root))[:16],
			"location": root, "mutation_family": officeKinds[i], "action_ids": []string{"office:" + officeRoles[i]}}
		if i > 0 {
			b["depends_on"] = id + "-" + officeRoles[i-1]
		}
		batches = append(batches, b)
	}
	return batches
}

func officeChildren(p doc) ([]doc, error) {
	id, w := text(p["operation_id"]), obj(p["proof"])
	actions, batches := officeActions(w), officeBatches(id, w)
	if p["schema_version"] != officeSchemaOffline || !sameJSON(p["actions"], actions) || !sameJSON(p["child_batches"], batches) ||
		!sameJSON(p["scope"], doc{"client": "qwenwork", "record_ids": w["selected"]}) || len(array(w["sessions"])) == 0 ||
		!sameJSON(p["approved_directory_metadata"], officeDirs(w)) {
		return nil, errOfficeScope
	}
	children := []doc{}
	for i, b := range batches {
		actions[i]["parent_sha256"] = p["plan_sha256"]
		child := doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": b["child_operation_id"], "parent_operation_id": id,
			"mutation_family": b["mutation_family"], "writer": "qwenwork_offline", "scope": p["scope"],
			"target":  doc{"codex_home": b["location"], "storage_id": b["storage_id"]},
			"actions": []doc{actions[i]}, "authorization": doc{"blockers": []doc{}}}
		h, e := legacy.PlanHash(child)
		if e != nil {
			return nil, e
		}
		child["plan_sha256"] = h
		children = append(children, child)
	}
	return children, nil
}

func officePrepare(o options) (doc, error) {
	allowed := strings.Fields("client qwenwork_root qwenwork_sdk_root record_id operation_id out delete_action format json progress clients_closed yes timeout verify_timeout")
	for k, v := range o {
		if !slices.Contains(allowed, k) || k != "record_id" && len(v) > 1 {
			return nil, errOfficeScope
		}
	}
	w, e := officeSelection(o)
	if e != nil {
		return nil, e
	}
	objects, e := officeSnapshot(w)
	if e != nil {
		return nil, e
	}
	w["objects"] = objects
	// Re-resolve the relations between two complete physical snapshots.
	again, e := officeSelection(o)
	if e != nil {
		return nil, e
	}
	again["objects"] = objects
	if !sameJSON(w, again) {
		return nil, errOfficeScope
	}
	now := time.Now()
	w["deleted_at"], w["content_updated_ms"] = now.Unix(), now.UnixMilli()
	images, e := officeImages(w, 1, 2)
	if e != nil {
		return nil, e
	}
	w["images"] = doc{"native": officeImageHashes(images[1]), "app": officeImageHashes(images[2])}
	if e = officeView(w, 0); e != nil {
		return nil, e
	}
	id := last(o, "operation_id")
	if id == "" {
		var bytes [12]byte
		if _, e = rand.Read(bytes[:]); e != nil {
			return nil, e
		}
		id = "qwenwork-desk-" + hex.EncodeToString(bytes[:])
	}
	canonical, e := legacy.PlanLocation(id, "")
	if e != nil {
		return nil, e
	}
	dst, e := legacy.PlanLocation(id, last(o, "out"))
	if e != nil {
		return nil, e
	}
	for _, path := range []string{canonical, dst} {
		for _, key := range []string{"profile", "sdk"} {
			if !outsideRoot(path, text(w[key])) {
				return nil, errors.New("office_approval_overlaps_store")
			}
		}
	}
	p := doc{"schema_version": officeSchemaOffline, "document_type": "operation_plan", "operation_id": id,
		"command": "delete", "subcommand": "plan", "plan_path": dst, "scope": doc{"client": "qwenwork", "record_ids": w["selected"]},
		"goal_status": "ready", "goal_satisfied": false, "modified": false, "mutation_started": false, "blockers": []doc{},
		"actions": officeActions(w), "child_batches": officeBatches(id, w), "proof": w, "approved_directory_metadata": officeDirs(w),
		"counts": doc{"action_count": 3, "batch_count": 3}, "retained": "native chat tombstones, messages, Desk session rows and shared content"}
	h, e := legacy.PlanHash(p)
	if e != nil {
		return nil, e
	}
	p["plan_sha256"] = h
	return p, nil
}

func officePlan(o options) (any, int, bool) {
	verb := last(o, "delete_action")
	fail := func(e error) (any, int, bool) {
		return offlineResult(verb, doc{"scope": doc{"client": "qwenwork"}}, "blocked", false, false, e.Error())
	}
	if verb == "run" && (last(o, "yes") != "true" || last(o, "clients_closed") != "true") {
		return fail(errors.New("office_run_requires_yes_and_closed_clients"))
	}
	p, e := officePrepare(o)
	if e != nil {
		reason := e.Error()
		if !strings.HasPrefix(reason, "office_") {
			reason = "office_original_sources_unavailable"
		}
		return deletePreviewWithOfflineReason(o, reason)
	}
	children, e := officeChildren(p)
	if e != nil {
		return fail(e)
	}
	canonical, e := legacy.PlanLocation(text(p["operation_id"]), "")
	if e != nil {
		return fail(e)
	}
	for i, ch := range children {
		root := text(obj(ch["target"])["codex_home"])
		if i == len(children)-1 {
			e = publishOfflinePlan(canonical, text(p["plan_path"]), root, p, ch)
		} else {
			e = legacy.AcceptBatch(root, ch)
		}
		if e != nil {
			return fail(e)
		}
	}
	if verb == "plan" {
		return p, 0, true
	}
	return officeOperate("run", p, options{"operation_id": {text(p["operation_id"])}, "authorized_plan_sha256": {text(p["plan_sha256"])}, "clients_closed": {"true"}}, canonical)
}

type officeProgress struct {
	batches           []doc
	complete          int
	modified, started bool
	err               error
}

func officeProof(p, ch doc, i int) (string, doc, error) {
	base, e := legacy.PlanLocation(text(p["operation_id"]), "")
	body := doc{"schema": "ratel.qwenwork-commit.v1", "operation_id": p["operation_id"], "plan_sha256": p["plan_sha256"],
		"child_id": ch["operation_id"], "child_sha256": ch["plan_sha256"], "role": officeRoles[i]}
	return base + ".office-" + officeRoles[i], body, e
}

func officeCommitted(p, ch doc, i int) (bool, error) {
	path, body, e := officeProof(p, ch, i)
	if e != nil {
		return false, e
	}
	if hostfs.NewProbe().Entry(path).Status == "missing" && hostfs.NewProbe().Entry(path+".fact").Status == "missing" {
		return false, nil
	}
	a, x := checkOfflineProof(path, body, "receipt_id")
	b, y := checkOfflineProof(path+".fact", body, "fact_id")
	if x != nil || y != nil || !sameJSON(a, b) {
		return x == nil || y == nil, errors.New("office_commit_pair_unverified")
	}
	return true, nil
}

func officeReadProgress(p doc, children []doc) officeProgress {
	state := officeProgress{}
	for i, ch := range children {
		root, id, h := text(obj(ch["target"])["codex_home"]), text(ch["operation_id"]), text(ch["plan_sha256"])
		j, e := legacy.LookupOfficeBatch(root, id)
		sealed, proofErr := officeCommitted(p, ch, i)
		m, s := sealed, sealed
		binding := j.Plan
		if binding == nil {
			binding = j.Receipt
		}
		bound := binding["plan_sha256"] == h
		if bound {
			for _, part := range []doc{j.State, j.Result, j.Receipt} {
				m = m || part["modified"] == true
				s = s || part["mutation_started"] == true
			}
			m = m || j.DirectoryClockChanged("office:"+officeRoles[i], p["approved_directory_metadata"])
		} else {
			changed, started, _ := legacy.InterruptedFacts(root, id, h)
			m, s = m || changed, s || started
			e = errors.New("office_batch_binding_or_lock_unavailable")
		}
		if e != nil {
			state.err = errors.New("office_batch_binding_or_lock_unavailable")
		}
		status := "pending"
		switch {
		case !bound || proofErr != nil:
			status = "unknown"
		case sealed && (j.MutationObserved("office:"+officeRoles[i]) || j.Receipt["goal_status"] == "complete" && j.Receipt["modified"] == true && j.Receipt["mutation_started"] == true):
			status = "complete"
			if state.complete == i {
				state.complete++
			} else {
				state.err = errors.New("office_ordered_proof_incomplete")
			}
		case e != nil || m || s || j.Locked || j.State["current_action_state"] != "not_started" || j.State["phase"] != "preflight" && j.State["phase"] != "blocked":
			status = "unknown"
		}
		if status == "unknown" {
			state.err = errors.New("office_original_attempt_unresolved")
		}
		state.modified, state.started = state.modified || m, state.started || s
		state.batches = append(state.batches, doc{"role": officeRoles[i], "child_operation_id": id, "plan_sha256": h, "status": status, "modified": m, "mutation_started": s})
	}
	return state
}

func officeOperate(verb string, p doc, o options, path string) (any, int, bool) {
	children, err := officeChildren(p)
	if err != nil {
		return offlineResult(verb, p, "unknown", false, false, err.Error())
	}
	progress := officeReadProgress(p, children)
	result := func(goal, reason string) (any, int, bool) {
		v, code, _ := offlineResult(verb, p, goal, progress.modified, progress.started, reason)
		d := obj(v)
		d["batches"] = progress.batches
		d["counts"] = doc{"batch_count": 3, "completed_batches": progress.complete}
		d["plan_path"] = p["plan_path"]
		return d, code, true
	}
	canonical, err := legacy.PlanLocation(text(p["operation_id"]), "")
	if err != nil {
		return result("unknown", "office_canonical_plan_unavailable")
	}
	saved, err := legacy.ReadPlan(canonical)
	if err != nil || !sameJSON(saved, p) {
		return result("unknown", "office_original_approval_changed")
	}
	allowed := strings.Fields("operation_id plan authorized_plan_sha256 clients_closed yes delete_action progress format json timeout verify_timeout")
	for k, values := range o {
		if !slices.Contains(allowed, k) || len(values) > 1 {
			return result("blocked", "office_recovery_scope_changed")
		}
	}
	requested, err := filepath.Abs(path)
	if err != nil || !strings.EqualFold(requested, canonical) && !strings.EqualFold(requested, text(p["plan_path"])) ||
		last(o, "operation_id") != text(p["operation_id"]) {
		return result("blocked", "office_original_id_or_path_required")
	}
	write := verb == "apply" || verb == "run"
	if write && (last(o, "authorized_plan_sha256") != p["plan_sha256"] || last(o, "clients_closed") != "true") {
		return result("blocked", "office_exact_hash_and_closed_clients_required")
	}
	for {
		if progress.err != nil {
			return result("unknown", progress.err.Error())
		}
		if err = officeView(obj(p["proof"]), progress.complete); err != nil {
			return result("unknown", err.Error())
		}
		if progress.complete == len(children) {
			return result("complete", "")
		}
		if !write {
			if progress.complete == 0 {
				return result("ready", "")
			}
			return result("unknown", "office_verified_prefix_remaining_batch_not_started")
		}
		phase := progress.complete
		e := officeDispatch(p, children, phase)
		next := officeReadProgress(p, children)
		next.modified = next.modified || progress.modified
		next.started = next.started || progress.started
		progress = next
		if e != nil || progress.complete != phase+1 {
			msg := fmt.Sprintf("office_%s_dispatch_incomplete", officeRoles[phase])
			if e != nil {
				msg = e.Error()
			}
			if progress.started || progress.modified || progress.err != nil {
				return result("unknown", msg)
			}
			return result("blocked", msg)
		}
	}
}
