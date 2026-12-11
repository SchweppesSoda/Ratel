package legacy

import "errors"

// ObserveEmptyBatch journals an explicit no-action native plan and its fresh
// observation. This path has no dispatcher and cannot mark a mutation.
func ObserveEmptyBatch(root string, p doc, verb string, observe func() (BatchResult, error)) (doc, error) {
	if observe == nil || !has(verb, "apply", "verify") || p["schema_version"] != "larj.agent-plan.v1" || p["operation"] != "purge" || obj(p["native_empty_scope"]) == nil || !hashOK(p, "plan_sha256") {
		return nil, errors.New("invalid no-action plan")
	}
	auth := obj(p["authorization"])
	roots, blocks := list(auth["root_actions"]), list(auth["blockers"])
	if roots == nil || len(roots) != 0 || blocks == nil || auth["authorization_required"] != false || auth["mutation_kind"] != nil {
		return nil, errors.New("approved plan is not a no-action observation")
	}
	s, e := locate(root)
	if e != nil {
		return nil, e
	}
	var result doc
	run := func() error {
		var j *journal
		var err error
		id := text(p["operation_id"])
		if !operationID(id) {
			return errors.New("invalid operation ID")
		}
		if verb == "apply" {
			j, err = s.accepted(p)
		} else {
			j, err = s.loadBatch(id)
		}
		if err != nil {
			return err
		}
		owner := j.plan
		if owner == nil {
			owner = j.receipt
		}
		if j.locked || owner["plan_sha256"] != p["plan_sha256"] {
			return errors.New("no-action journal lock or approval changed")
		}
		changed, started := j.facts()
		if changed || started {
			return errors.New("a no-action journal contains prior mutation evidence")
		}
		r := BatchResult{}
		if len(blocks) > 0 {
			r.Goal = "blocked"
			for _, b := range blocks {
				if obj(b) == nil {
					return errors.New("invalid plan blocker")
				}
				r.Blockers = append(r.Blockers, obj(b))
			}
		} else {
			r, err = observe()
		}
		if err != nil {
			r.Goal = "unknown"
			r.Blockers = append(r.Blockers, blocker("verification_scan_incomplete", "operation", err.Error()))
		}
		if r.Modified || len(r.Verified) > 0 {
			return errors.New("a no-action plan cannot record native changes")
		}
		if j.receipt != nil {
			result = copyDoc(j.receipt)
			result["subcommand"], result["goal_status"], result["goal_satisfied"], result["blockers"] = verb, r.Goal, r.Goal == "complete", r.Blockers
			result["fresh_native_verification"] = r.Goal == "complete"
			return nil
		}
		if j.state == nil || len(j.events) == 0 {
			return errors.New("no-action journal is incomplete")
		}
		result, err = j.finishBatch(r, verb, map[string]bool{}, (*journal).appendCheckpoint)
		return err
	}
	if verb == "apply" {
		e = s.withMutationGate(run)
	} else {
		e = s.locked(func(held bool) error {
			if !held {
				return errors.New("no accepted observation journal")
			}
			return run()
		})
	}
	return result, e
}
