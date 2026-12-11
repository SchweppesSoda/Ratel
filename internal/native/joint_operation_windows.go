package native

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// JointOperation owns explicit local frontend bindings and the exact IDs
// issued by this writer. Old offline and online plans keep their own routes.
func JointOperation(words []string, o options, adapters map[string]JointAdapter) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	cmd, verb := words[0], val(o, "delete_action")
	if cmd == "operation" && len(words) == 2 {
		verb = words[1]
	}
	if cmd == "delete" && (verb == "plan" || verb == "run") {
		client := val(o, "client")
		a, ok := adapters[client]
		engine := val(o, "engine")
		_, supported := a.Providers[engine]
		if !ok || len(o["record_id"]) == 0 || len(o["engine"]) != 1 || !supported && engine != "codex" || engine == "codex" && val(o, "codex_bin") == "" ||
			len(o[client+"_only"])+len(o[client+"_controller_only"])+len(o[client+"_executor_only"]) != 0 {
			return nil, 0, false
		}
		switch client {
		case "orca":
			if val(o, "orca_root") == "" || len(o["orca_remote_plan"]) != 0 {
				return nil, 0, false
			}
		case "native":
			if !desktopCandidate(o) {
				return nil, 0, false
			}
		case "cindy":
			if val(o, "cindy_root") == "" || val(o, "cindy_db") == "" || engine == "codex" && val(o, "cindy_codex_home") == "" {
				return nil, 0, false
			}
		default:
			if val(o, client+"_bindings") == "" {
				return nil, 0, false
			}
		}
		return planJoint(o, verb, client, a)
	}
	if !(cmd == "delete" && verb == "apply" || cmd == "operation" && (verb == "status" || verb == "verify")) {
		return nil, 0, false
	}
	id := val(o, "operation_id")
	for client, a := range adapters {
		suffix, match := strings.CutPrefix(id, "joint-"+client+"-")
		if !match || len(suffix) != 24 {
			continue
		}
		if _, err := hex.DecodeString(suffix); err != nil {
			continue
		}
		p, n, e := readJoint(id, client, val(o, "plan"), a.Providers)
		if e != nil {
			return nativeParentFailure(cmd, verb, id, "", "joint_parent_binding_invalid", e)
		}
		if e = checkJointOptions(o, verb, p); e != nil {
			return nativeParentFailure(cmd, verb, id, str(p["plan_sha256"]), "joint_authorization_mismatch", e)
		}
		return executeJoint(p, n, a, verb, o["timeout"])
	}
	return nil, 0, false
}

func checkJointOptions(o options, verb string, p doc) error {
	allowed := "operation_id plan"
	if verb == "apply" {
		selection := p["selection"].(doc)
		allowed += " delete_action clients_closed authorized_plan_sha256 timeout"
		for key := range selection {
			allowed += " " + key
		}
		if val(o, "authorized_plan_sha256") != p["plan_sha256"] || val(o, "clients_closed") != "true" {
			return errors.New("supply the exact joint plan SHA-256 and confirm --clients-closed")
		}
		for key, want := range selection {
			if len(o[key]) > 0 && canonical(o[key]) != canonical(want) {
				return fmt.Errorf("the reviewed %s selection differs", key)
			}
		}
		if _, e := rpcDeadline(o); e != nil {
			return e
		}
	} else if verb == "verify" {
		allowed += " verify_timeout"
	}
	return nativeParentOptions(o, allowed)
}

func planJoint(o options, verb, client string, a JointAdapter) (any, int, bool) {
	fail := func(id, h string, e error) (any, int, bool) {
		return nativeParentFailure("delete", verb, id, h, "joint_plan_unqualified", e)
	}
	allowed := "delete_action client record_id engine out " + jointFields(client, val(o, "engine"))
	if verb == "run" {
		allowed += " yes clients_closed timeout"
		if val(o, "yes") != "true" || val(o, "clients_closed") != "true" {
			return fail("", "", errors.New("confirm --yes and --clients-closed"))
		}
		if _, e := rpcDeadline(o); e != nil {
			return fail("", "", e)
		}
	}
	if e := nativeParentOptions(o, allowed); e != nil {
		return fail("", "", e)
	}
	plan, e := newJoint(o, client, a)
	if e != nil {
		return fail("", "", e)
	}
	id, h := str(plan["operation_id"]), str(plan["plan_sha256"])
	p, n, e := readJoint(id, client, val(o, "out"), a.Providers)
	if e != nil || p["plan_sha256"] != h {
		return fail(id, h, errors.New("cannot reopen the published joint approval"))
	}
	if verb == "plan" {
		p["command"], p["subcommand"], p["goal_satisfied"] = "delete", "plan", false
		return p, 0, true
	}
	path, e := legacy.PlanLocation(id, val(o, "out"))
	if e != nil {
		return fail(id, h, e)
	}
	dst := nativeRunReceiptPath(path)
	if e = jointOutput(dst, p["frontend"].(doc)); e != nil {
		return fail(id, h, e)
	}
	dir, e := newRunReceipt(dst)
	if e != nil {
		return fail(id, h, e)
	}
	result, rc, _ := executeJoint(p, n, a, "apply", o["timeout"])
	return publishRunReceipt(p, result.(doc), rc, dst, dir)
}

// Never pass public flags or the outer hash through to a child command.
// The sole authority to enter native apply lives inside the frontend lease.
func executeJointPair(p doc, n nativeParent, a JointAdapter, verb string, timeout []string) (any, int, bool) {
	id := str(p["operation_id"])
	scope := p["scope"].(doc)
	engines, err := jointIDs(scope["engines"])
	if err != nil || len(engines) != 1 {
		return jointResult(p, verb, doc{"goal_status": "unknown"}, doc{"goal_status": "unknown"}, unproven)
	}
	provider := a.Providers[engines[0]]
	if provider.Frontend != nil {
		a = *provider.Frontend
	}
	nativeStep := func(step string) doc {
		if provider.Step != nil {
			fact, err := provider.Step(step, p, timeout)
			if fact == nil {
				fact = doc{}
			}
			if err != nil || str(fact["goal_status"]) == "" {
				if err == nil {
					err = unproven
				}
				if fact["goal_status"] != "blocked" || fact["mutation_started"] == true || fact["modified"] == true {
					fact["goal_status"] = "unknown"
				}
				if !jointBlocked(fact) {
					fact["blockers"] = []doc{{"blocker_code": "joint_native_unverified", "scope": "child:" + id + "-1", "message": err.Error()}}
				}
			}
			return fact
		}
		args := options{"operation_id": {id}}
		cmd := "operation"
		if step == "apply" {
			cmd = "delete"
			args["clients_closed"] = []string{"true"}
			args["authorized_plan_sha256"] = []string{str(n.doc["plan_sha256"])}
			args["timeout"] = timeout
		}
		result, _, _ := n.command(cmd, step, args)
		return result.(doc)
	}
	native := nativeStep("status")
	frontVerb := verb
	var callback JointCommit
	var releaseSources, releaseNative func()
	defer func() {
		if releaseNative != nil {
			releaseNative()
		}
		if releaseSources != nil {
			releaseSources()
		}
	}()
	called := false
	if verb == "apply" {
		if jointBlocked(native) || native["goal_status"] != "complete" && (native["goal_status"] != "ready" || native["mutation_started"] == true || native["modified"] == true) {
			frontVerb = "status"
		} else {
			callback = func(tx *hostfs.FileTransaction, seal func() error) error {
				if called {
					return errors.New("repeated native callback")
				}
				if (tx == nil) != (seal == nil) {
					return errors.New("incomplete embedded transaction")
				}
				called = true
				var err error
				var releaseHome func()
				if provider.Step != nil {
					releaseSources, err = guardProviderSources(p)
				} else {
					releaseSources, releaseHome, err = guardJointTransaction(n.proof, tx)
					defer func() {
						if releaseHome != nil {
							releaseHome()
						}
					}()
				}
				if err != nil {
					return fmt.Errorf("cannot exclude independent frontend sources: %w", err)
				}
				if native["goal_status"] != "complete" {
					native = nativeStep("apply")
					if jointBlocked(native) || native["goal_status"] != "complete" {
						return errors.New("native deletion lacks confirmed completion")
					}
				}
				native = mergeNativeFacts(native, nativeStep("verify"))
				if jointBlocked(native) || native["goal_status"] != "complete" || native["mutation_started"] != true || native["modified"] != true {
					return errors.New("native child verification failed")
				}
				if seal != nil {
					if releaseHome != nil {
						releaseHome()
						releaseHome = nil
					}
					if err = seal(); err != nil {
						return err
					}
					if provider.Step == nil {
						owner, e := ownerID(n.proof.root)
						if e != nil || canonical(owner) != canonical(n.proof.store) {
							return unproven
						}
					}
				}
				if provider.Hold != nil {
					releaseNative, err = provider.Hold(p)
					if err != nil {
						return err
					}
					if releaseNative == nil {
						return unproven
					}
				}
				return nil
			}
		}
	}
	var front doc
	if a.FrontTx != nil {
		front, err = a.FrontTx(frontVerb, p, callback)
	} else {
		var run func() error
		if callback != nil {
			run = func() error { return callback(nil, nil) }
		}
		front, err = a.Front(frontVerb, p, run)
	}
	if front == nil {
		front = doc{"goal_status": "unknown"}
	}
	if verb == "verify" || verb == "apply" && !called && native["goal_status"] == "complete" {
		native = mergeNativeFacts(native, nativeStep("verify"))
	}
	return jointResult(p, verb, native, front, err)
}

func jointBlocked(fact doc) bool {
	switch blocks := fact["blockers"].(type) {
	case nil:
		return false
	case []any:
		return len(blocks) > 0
	case []doc:
		return len(blocks) > 0
	default:
		return true
	}
}

func mergeNativeFacts(previous, current doc) doc {
	if current["goal_status"] != "complete" && (previous["previously_completed"] == true ||
		previous["goal_status"] == "complete" && previous["modified"] == true && previous["mutation_started"] == true && !jointBlocked(previous)) {
		current["previously_completed"] = true
	}
	for _, k := range []string{"modified", "mutation_started"} {
		current[k] = current[k] == true || previous[k] == true
	}
	return current
}

func jointResult(p doc, verb string, native, front doc, err error) (any, int, bool) {
	cmd := "operation"
	if verb == "apply" {
		cmd = "delete"
	}
	d := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": cmd, "subcommand": verb,
		"operation_id": p["operation_id"], "plan_sha256": p["plan_sha256"], "plan_path": p["plan_path"], "scope": p["scope"],
		"counts": p["counts"], "related_stores": p["related_stores"], "modified": native["modified"] == true || front["modified"] == true,
		"mutation_started": native["mutation_started"] == true || front["mutation_started"] == true}
	batches := []doc{}
	blocks := []any{}
	raw := p["child_batches"].([]any)
	for i, fact := range []doc{native, front} {
		b := shallow(raw[i].(doc))
		b["status"] = fact["goal_status"]
		if fact["previously_completed"] == true {
			b["previously_completed"] = true
		}
		if b["status"] == "ready" {
			b["status"] = "pending"
		}
		b["modified"], b["mutation_started"] = fact["modified"] == true, fact["mutation_started"] == true
		batches = append(batches, b)
		switch v := fact["blockers"].(type) {
		case []any:
			blocks = append(blocks, v...)
		case []doc:
			for _, item := range v {
				blocks = append(blocks, item)
			}
		}
	}
	if err != nil && len(blocks) == 0 {
		blocks = append(blocks, doc{"blocker_code": "joint_frontend_unverified", "scope": "operation", "message": err.Error()})
	}
	first, second := str(native["goal_status"]), str(front["goal_status"])
	goal, rc := "unknown", 1
	switch {
	case first == "complete" && second == "complete" && err == nil && len(blocks) == 0 && native["mutation_started"] == true && front["mutation_started"] == true && native["modified"] == true && front["modified"] == true:
		goal, rc = "complete", 0
	case d["mutation_started"] == true || d["modified"] == true || first == "unknown" || second == "unknown":
		if len(blocks) == 0 {
			blocks = append(blocks, doc{"blocker_code": "joint_recovery_required", "scope": "operation", "message": "both original child batches require confirmation"})
		}
	case first == "ready" && second == "ready" && verb == "status" && err == nil && !jointBlocked(native) && !jointBlocked(front):
		goal, rc = "ready", 0
	case first == "completed_with_residuals" && second == "ready" && verb == "verify":
		goal, rc = first, 3
	default:
		goal, rc = "blocked", 3
	}
	d["goal_status"], d["goal_satisfied"], d["batches"], d["blockers"] = goal, goal == "complete", batches, blocks
	return d, rc, true
}
