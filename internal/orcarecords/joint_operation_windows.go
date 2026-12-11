package orcarecords

import (
	"errors"
	"os"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// The callback is issued only by the joint coordinator. Verification never
// invokes it, even if a crashed transaction left every before-image intact.
func OrcaJointFront(verb string, p map[string]any, runNative func() error) (map[string]any, error) {
	if !member(verb, "apply", "status", "verify") || verb == "apply" && runNative == nil {
		return nil, errors.New("orca_joint_invalid_request")
	}
	f := asControllerDoc(p["frontend"])
	root := text(f["profile"])
	sel := asControllerDoc(p["selection"])
	actions := controllerItems(f["actions"])
	timestamp, ok := integer(f["updated_at"], 1)
	if !ok || len(actions) != 2 || !controllerList(sel["orca_root"], root) || !controllerList(sel["client"], "orca") {
		return nil, errors.New("orca_joint_approval_unverified")
	}
	ch, e := legacy.JointFrontendChild(p, "orca", "orca_joint_database")
	if e != nil {
		return nil, e
	}
	cid, h := text(ch["operation_id"]), text(ch["plan_sha256"])
	aid := text(asControllerDoc(actions[0])["action_id"])
	j, e := legacy.LookupBatch(root, cid)
	m, started := false, false
	fail := func(err error) (doc, error) {
		goal := "blocked"
		if m || started || j.Locked {
			goal = "unknown"
		}
		return doc{"goal_status": goal, "modified": m, "mutation_started": started}, err
	}
	interrupted := func(err error) (doc, error) {
		a, b, _ := legacy.InterruptedFacts(root, cid, h)
		c, d := legacy.ContendedBatchFacts(root, cid, h)
		return doc{"goal_status": "unknown", "modified": m || a || c, "mutation_started": started || b || d}, err
	}
	if !errors.Is(e, os.ErrNotExist) {
		if e != nil {
			return interrupted(e)
		}
		anchor := j.Plan
		if anchor == nil {
			anchor = j.Receipt
		}
		if anchor["plan_sha256"] != h {
			return interrupted(errors.New("orca_joint_child_approval_mismatch"))
		}
		for _, fact := range []doc{j.State, j.Result, j.Receipt} {
			m = m || fact["modified"] == true
			started = started || fact["mutation_started"] == true
		}
		if j.Locked && j.State["phase"] == "executing" && j.DirectoryClockChanged(aid, f["approved_directory_metadata"]) {
			m = true
		}
		if j.MutationObserved(aid) || j.Receipt["goal_status"] == "complete" && m && started {
			if e = jointAfter(f); e != nil {
				return fail(e)
			}
			return doc{"goal_status": "complete", "modified": true, "mutation_started": true}, nil
		}
		if m || started || j.Locked {
			return fail(errors.New("orca_joint_unconfirmed_transaction"))
		}
	}
	var ids []string
	for _, id := range controllerItems(sel["record_id"]) {
		ids = append(ids, text(id))
	}
	engine, bin := "codex", ""
	if controllerList(sel["engine"], "claude") {
		engine, bin = "claude", text(f["claude_bin"])
		if !controllerList(sel["claude_bin"], bin) {
			return fail(errors.New("orca_claude_runtime_mismatch"))
		}
	}
	s, e := jointBeforeEngine(root, ids, timestamp, engine, bin)
	if e != nil {
		return fail(e)
	}
	if compact(s.proof(ids)) != compact(f) {
		return fail(errors.New("orca_joint_approved_generation_changed"))
	}
	if verb != "apply" {
		return doc{"goal_status": "ready", "modified": false, "mutation_started": false}, nil
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return fail(e)
	}
	defer tx.Close()
	r, e := legacy.ExecuteOfflineGroup(root, ch, tx, controllerItems(f["approved_directory_metadata"]), func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return s.transact(tx, f, mark, runNative)
	})
	if e != nil {
		return interrupted(e)
	}
	return r, nil
}
