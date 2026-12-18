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
	if result, code, handled := projectOperation(cmd, verb, o); handled {
		return result, code, true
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
	if verb == "run" && len(o["cindy_migration_backups"])+len(o["cindy_orphans"]) != 0 {
		return fail("", "", errors.New("review the exact Cindy orphan or migration backup plan and apply it by hash"))
	}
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
		result, rc, handled := fail("", "", e)
		r, _ := result.(doc)
		var review *frontendReview
		if client == "native" && verb == "plan" && r["preflight_stage"] == "frontend_protection" && errors.As(e, &review) {
			request := rejectedSelection(o)
			request["frontend_scope_sha256"] = review.scopeDigest()
			r["request_evidence"] = request
		}
		return result, rc, handled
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
		return jointResult(p, verb, readChildFact(nil), readChildFact(nil), unproven)
	}
	provider := a.Providers[engines[0]]
	if provider.Frontend != nil {
		a = *provider.Frontend
	}
	nativeStep := func(step string) childFact {
		if provider.Step != nil {
			raw, err := provider.Step(step, p, timeout)
			fact := readChildFact(raw)
			if err != nil {
				if fact.goal != "blocked" || fact.started || fact.modified {
					fact.goal = "unknown"
				}
				if len(fact.blockers) == 0 {
					fact.blockers = []any{doc{"blocker_code": "joint_native_unverified", "scope": "child:" + id + "-1", "message": err.Error()}}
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
		return readChildFact(result.(doc))
	}
	native := nativeStep("status")
	frontVerb := verb
	verifiedNative := verb == "verify" && n.proof.frontend.client == "native" && native.started && n.owner["thread_delete_requests"] != nil
	if verifiedNative {
		native = nativeStep("verify").withHistory(native)
	}
	if verb == "verify" && n.proof.frontend.client == "native" && (native.goal == "ready" && !native.started && !native.modified || verifiedNative && native.goal == "completed_with_residuals") {
		frontVerb = "verify_before"
	}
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
		if native.goal != "ready" && native.goal != "complete" {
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
					releaseSources, releaseHome, err = guardJointTransaction(&n.proof, tx)
					defer func() {
						if releaseHome != nil {
							releaseHome()
						}
					}()
				}
				if err != nil {
					return fmt.Errorf("cannot exclude independent frontend sources: %w", err)
				}
				if native.goal != "complete" {
					native = nativeStep("apply")
					if native.goal != "complete" {
						return errors.New("native deletion lacks confirmed completion")
					}
				}
				native = nativeStep("verify").withHistory(native)
				if native.goal != "complete" {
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
	if verb == "verify" && !verifiedNative || verb == "apply" && !called && native.goal == "complete" {
		native = nativeStep("verify").withHistory(native)
	}
	return jointResult(p, verb, native, readChildFact(front), err)
}

// childFact separates a fresh postcondition from cumulative journal facts.
// Validate before merging: a previous write cannot supply a missing proof
// for the current read, or turn an unknown outcome into a retryable one.
type childFact struct {
	goal                        string
	modified, started, previous bool
	beforeVerified              bool
	blockers                    []any
}

func readChildFact(raw doc) childFact {
	f := childFact{beforeVerified: raw["desktop_before_verified"] == true, goal: str(raw["goal_status"]), modified: raw["modified"] == true, started: raw["mutation_started"] == true, previous: raw["previously_completed"] == true}
	invalid := false
	for _, k := range []string{"modified", "mutation_started", "previously_completed"} {
		if v, present := raw[k]; present {
			if _, ok := v.(bool); !ok {
				invalid = true
			}
		}
	}
	switch v := raw["blockers"].(type) {
	case nil:
		_, invalidNull := raw["blockers"]
		invalid = invalid || invalidNull
	case []doc:
		for _, issue := range v {
			f.blockers = append(f.blockers, issue)
		}
	case []any:
		f.blockers = append(f.blockers, v...)
	default:
		invalid = true
	}
	for _, v := range f.blockers {
		issue, _ := v.(doc)
		if str(issue["blocker_code"]) == "" {
			invalid = true
		}
	}
	switch f.goal {
	case "complete":
		invalid = invalid || !f.started || !f.modified || len(f.blockers) > 0
	case "ready":
		invalid = invalid || raw["modified"] != false || raw["mutation_started"] != false || f.previous
		if len(f.blockers) > 0 {
			f.goal = "blocked"
		}
	case "unknown", "blocked", "completed_with_residuals":
	default:
		invalid = true
	}
	if invalid {
		f.goal = "unknown"
		f.blockers = append(f.blockers, doc{"blocker_code": "joint_child_evidence_invalid", "scope": "operation", "message": "Inconsistent child status, mutation evidence or blockers."})
	}
	return f
}

func (f childFact) withHistory(prior childFact) childFact {
	if f.goal != "complete" && (prior.previous || prior.goal == "complete") {
		f.previous = true
	}
	f.modified = f.modified || prior.modified
	f.started = f.started || prior.started
	if f.goal == "ready" && (f.previous || f.modified || f.started || prior.goal == "unknown") {
		f.goal = "unknown"
	}
	return f
}

func (f childFact) batch(raw doc) doc {
	b := shallow(raw)
	b["status"], b["modified"], b["mutation_started"] = f.goal, f.modified, f.started
	if f.goal == "ready" {
		b["status"] = "pending"
	}
	if f.previous {
		b["previously_completed"] = true
	}
	return b
}

func jointResult(p doc, verb string, native, front childFact, err error) (any, int, bool) {
	cmd := "operation"
	if verb == "apply" {
		cmd = "delete"
	}
	d := doc{"schema_version": "larj.operation-result.v1", "document_type": "operation_result", "command": cmd, "subcommand": verb,
		"operation_id": p["operation_id"], "plan_sha256": p["plan_sha256"], "plan_path": p["plan_path"], "scope": p["scope"],
		"counts": p["counts"], "related_stores": p["related_stores"], "modified": native.modified || front.modified,
		"mutation_started": native.started || front.started}
	batches := []doc{}
	blocks := []any{}
	raw := p["child_batches"].([]any)
	for i, f := range []childFact{native, front} {
		batches = append(batches, f.batch(raw[i].(doc)))
		blocks = append(blocks, f.blockers...)
	}
	if err != nil && len(blocks) == 0 {
		blocks = append(blocks, doc{"blocker_code": "joint_frontend_unverified", "scope": "operation", "message": err.Error()})
	}
	first, second := native.goal, front.goal
	goal, rc := "unknown", 1
	scope, _ := p["scope"].(doc)
	switch {
	case first == "completed_with_residuals" && second == first && native.started && native.modified && front.beforeVerified && err == nil && len(blocks) == 0 && scope["client"] == "native":
		goal, rc = first, 3
	case second == "completed_with_residuals" && err == nil && !native.started && !native.modified && (verb == "verify" && first == "completed_with_residuals" || verb == "status" && first == "ready"):
		goal, rc = "completed_with_residuals", 3
	case first == "complete" && second == "complete" && err == nil:
		goal, rc = "complete", 0
	case d["mutation_started"] == true || d["modified"] == true || first == "unknown" || second == "unknown":
		if len(blocks) == 0 {
			blocks = append(blocks, doc{"blocker_code": "joint_recovery_required", "scope": "operation", "message": "both original child batches require confirmation"})
		}
	case first == "ready" && second == "ready" && verb == "status" && err == nil:
		goal, rc = "ready", 0
	case first == "completed_with_residuals" && second == "ready" && verb == "verify" && err == nil && len(blocks) == 0:
		goal, rc = first, 3
	default:
		goal, rc = "blocked", 3
	}
	d["goal_status"], d["goal_satisfied"], d["batches"], d["blockers"] = goal, goal == "complete", batches, blocks
	return d, rc, true
}
