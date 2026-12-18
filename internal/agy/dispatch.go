package agy

import (
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func dispatch(command, verb string, p object, o map[string][]string) (any, int, bool) {
	a, e := bindApproved(p)
	reject := func(err error) (any, int, bool) {
		v, c, h := opFailure(arg(o, "operation_id"), err)
		d := obj(v)
		d["command"], d["subcommand"] = command, verb
		d["scope"] = object{"client": nil, "projects": []string{}, "all_projects": false, "record_ids": []string{}, "engines": []string{}}
		return d, c, h
	}
	if e != nil {
		return reject(e)
	}
	if e = a.options(o, verb); e != nil {
		return reject(e)
	}
	if verb == "apply" {
		if arg(o, "clients_closed") != "true" {
			return reject(failure("clients_closed_ack_required"))
		}
		if arg(o, "authorized_plan_sha256") != a.hash {
			return reject(failure("approved_plan_hash_required"))
		}
	}
	j, e := legacy.LookupBatch(a.root, a.id)
	if e != nil {
		modified, started, _ := legacy.InterruptedFacts(a.root, a.id, a.hash)
		m, s := legacy.ContendedBatchFacts(a.root, a.id, a.hash)
		modified, started = modified || m, started || s
		return publicOp(command, verb, a.view(verb, "unknown", "antigravity_cli_journal_unavailable", modified, started))
	}
	modified, started := j.MutationFacts()
	if j.Plan == nil {
		if j.Receipt == nil || asText(j.Receipt["plan_sha256"]) != a.hash {
			return reject(failure("accepted_plan_changed"))
		}
	} else if !equal(j.Plan, p) {
		return reject(failure("accepted_plan_changed"))
	}
	if j.Locked {
		return publicOp(command, verb, a.view(verb, "unknown", "antigravity_cli_apply_lock_present", modified, started))
	}
	if j.Receipt != nil {
		goal := asText(j.Receipt["goal_status"])
		why := ""
		fresh := false
		if verb == "verify" {
			err := legacy.WithApprovedReceipt(a.root, a.id, a.hash, j.Receipt, func() error {
				if err := a.guards(o); err != nil {
					return err
				}
				n, err := a.physicalRemaining()
				if err != nil {
					return err
				}
				if j.Receipt["mutation_started"] != true || n != 0 {
					return failure("frozen_residuals_require_recovery")
				}
				return nil
			})
			if err != nil {
				goal, why = "unknown", reason(err)
			} else {
				goal, fresh = "complete", true
			}
		}
		result := a.view(verb, goal, why, modified, started)
		result["retained_completion_receipt"] = true
		result["receipt_sha256"] = j.Receipt["receipt_sha256"]
		if fresh {
			result["fresh_native_verification"] = true
		}
		return publicOp(command, verb, result)
	}
	if p["joint_frontend"] != nil && !modified && !started && j.Result == nil && j.State["phase"] == "preflight" && verb != "apply" {
		return publicOp(command, verb, a.view(verb, "ready", "", false, false))
	}
	if verb == "status" {
		if j.Result != nil {
			return publicOp(command, verb, j.Result)
		}
		return publicOp(command, verb, a.view(verb, "unknown", "antigravity_cli_not_applied", modified, started))
	}
	var out object
	if verb == "verify" {
		out, e = legacy.VerifyBatch(a.root, p, func(fresh legacy.BatchJournal) (legacy.BatchResult, error) {
			attempted := fresh.State["mutation_started"] == true
			if err := a.guards(o); err != nil {
				return a.batch(err, true), nil
			}
			n, err := a.physicalRemaining()
			if err != nil {
				return a.batch(err, true), nil
			}
			if n != 0 || !attempted {
				return a.batch(failure("frozen_residuals_require_recovery"), attempted), nil
			}
			if err = discardRecovery(a); err != nil {
				return a.batch(err, true), nil
			}
			return a.batch(nil, true), nil
		})
	} else {
		out, e = legacy.ExecuteBatch(a.root, p, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
			attempted := false
			report := func(stage string, change bool) error {
				if err := mark(a.action, stage, change); err != nil {
					return err
				}
				if stage == "mutation_started" {
					attempted = true
				}
				return nil
			}
			err := applyNative(a, o, report)
			return a.batch(err, attempted), nil
		})
	}
	if e != nil {
		m, s, _ := legacy.InterruptedFacts(a.root, a.id, a.hash)
		return publicOp(command, verb, a.view(verb, "unknown", "antigravity_cli_recovery_required", modified || m, started || s))
	}
	return publicOp(command, verb, out)
}
