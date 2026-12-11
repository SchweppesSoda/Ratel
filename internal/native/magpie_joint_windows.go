package native

import (
	"errors"
	"fmt"

	"github.com/SchweppesSoda/Ratel/internal/magpie"
)

func freezeMagpie(selection options, f doc, n nativeParent, outputs []string) (doc, error) {
	return magpie.FreezeCompanion(val(selection, "magpie_bindings"), n.doc, str(f["profile"]), outputs)
}

func attachMagpie(p doc, selection options, evidence doc) error {
	if len(selection["magpie_bindings"]) == 0 && evidence == nil {
		return nil
	}
	if evidence == nil || evidence["binding_path"] != val(selection, "magpie_bindings") || evidence["schema_version"] != "ratel.magpie-companion.v1" {
		return errors.New("missing original Magpie binding")
	}
	id := str(p["operation_id"])
	actions := p["actions"].([]any)
	batches := p["child_batches"].([]doc)
	stores := p["storages"].([]any)
	changed := magpie.ChangedStores(evidence)
	if len(changed) == 0 {
		return errors.New("empty Magpie approval")
	}
	for i, store := range changed {
		sid, aid := magpie.StoreAction(store)
		root := str(store["root"])
		stores = append(stores, doc{"storage_id": sid, "path": root, "label": "magpie", "scan_status": "ok", "errors": []string{}})
		actions = append(actions, doc{"action_id": aid, "kind": "delete_magpie_records", "storage_id": sid, "risk": "high",
			"snapshot_fingerprint": hash(store), "target": doc{"storage_id": sid, "root": root}, "impact": store})
		batches = append(batches, doc{"batch_id": sid + ":delete_magpie_records:" + root, "child_operation_id": fmt.Sprintf("%s-%d", id, i+3),
			"storage_id": sid, "location": root, "action_ids": []string{aid}, "action_count": 1, "mutation_family": "delete_magpie_records",
			"depends_on": []string{id + "-1", id + "-2"}})
	}
	p["actions"], p["storages"], p["child_batches"], p["magpie_evidence"] = actions, stores, batches, evidence
	p["counts"] = doc{"action_count": len(actions), "batch_count": len(batches), "blocked_count": 0}
	p["related_stores"] = doc{"magpie": doc{"included": true, "scope": "explicit_profiles", "approval_sha256": hash(evidence),
		"excluded": []string{"other_profiles", "request_archives", "remote_sync_and_backups", "webview_and_os_caches"}}}
	return nil
}

// Keep the original pair's recovery paths. Preflight the optional companion
// before entering the frontend lease, then re-qualify the pair on recovery.
// No companion writer runs until both durable postconditions are satisfied.
func executeJoint(p doc, n nativeParent, a JointAdapter, verb string, timeout []string) (any, int, bool) {
	evidence, _ := p["magpie_evidence"].(doc)
	if evidence == nil {
		return executeJointPair(p, n, a, verb, timeout)
	}
	step := verb
	var holdErr error
	if verb == "apply" {
		release, e := magpie.HoldCompanion(evidence)
		if e == nil {
			defer release()
		} else {
			holdErr = e
		}
	}
	facts, err := magpie.CompanionFacts(p, false)
	err = errors.Join(holdErr, err)
	if err != nil && verb == "apply" {
		step = "status"
	}
	value, rc, _ := executeJointPair(p, n, a, step, timeout)
	result := value.(doc)
	if verb == "apply" {
		result["command"], result["subcommand"] = "delete", verb
	}
	if result["goal_status"] == "complete" && err == nil && verb == "apply" {
		facts, err = magpie.CompanionFacts(p, true)
	}
	batches := result["batches"].([]doc)
	raw := p["child_batches"].([]any)
	if len(facts) != len(raw)-2 {
		err = errors.Join(err, errors.New("missing Magpie batch observations"))
	}
	for i, fact := range facts {
		if i+2 >= len(raw) {
			break
		}
		batch := shallow(raw[i+2].(doc))
		goal := str(fact["goal_status"])
		if goal == "ready" {
			goal = "pending"
		}
		batch["status"], batch["modified"], batch["mutation_started"] = goal, fact["modified"] == true, fact["mutation_started"] == true
		result["modified"] = result["modified"] == true || batch["modified"] == true
		result["mutation_started"] = result["mutation_started"] == true || batch["mutation_started"] == true
		batches = append(batches, batch)
		if goal == "unknown" || goal == "blocked" || result["goal_status"] == "complete" && goal != "complete" {
			err = errors.Join(err, fmt.Errorf("Magpie store %d is %s", i+1, goal))
		}
		if rows, ok := fact["blockers"].([]doc); ok {
			for _, issue := range rows {
				result["blockers"] = append(result["blockers"].([]any), issue)
			}
		}
	}
	result["batches"] = batches
	if err != nil {
		result["goal_satisfied"] = false
		result["goal_status"], rc = "blocked", 3
		if result["modified"] == true || result["mutation_started"] == true || step == "verify" {
			result["goal_status"], rc = "unknown", 1
		}
		result["blockers"] = append(result["blockers"].([]any), doc{"blocker_code": "magpie_companion_unverified", "scope": "operation", "message": err.Error()})
	}
	return result, rc, true
}
