package remote

import (
	"errors"
	"maps"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/orcarecords"
)

const jointGuard = "ratel.remote-offline-codex.v1"

type JointOperation func([]string, map[string][]string) (any, int, bool)

func jointPath(path string) string {
	return filepath.Join(filepath.Dir(path), "remote-bindings", filepath.Base(path))
}

func cindyApproval(q object) bool {
	path, e := legacy.PlanLocation(str(q["operation_id"]), "")
	if e != nil {
		return false
	}
	env, e := loadEnvelope(jointPath(path))
	return e == nil && env["offline_joint"] == jointGuard
}

func localJointStep(call JointOperation, client, verb string, opts map[string][]string) (object, int) {
	words := []string{"operation", verb}
	if verb == "plan" || verb == "apply" {
		words = []string{"delete"}
		opts["delete_action"] = []string{verb}
	}
	if client == "native" {
		return nativeLocal(words, opts)
	}
	if call != nil {
		v, code, ok := call(words, opts)
		if ok {
			return sessionMap(v), code
		}
	}
	return object{"error": "remote_joint_coordinator_unavailable", "goal_status": "blocked"}, 1
}

// Keep the public commitment small. The executor retains the full plan including
// survivor proofs, dependency closure, runtime image, and both child commitments.
func jointEnvelope(q, identity, p object, hostname string, task string) (object, error) {
	invalid := errors.New("remote_joint_plan_invalid")
	client := str(q["client"])
	scope := sessionMap(p["scope"])
	ids := sessionItems(scope, "record_ids")
	if scope["client"] != client || len(ids) != 1 || str(ids[0]) == "" || p["goal_status"] != "ready" {
		return nil, invalid
	}
	env := object{"protocol": protocol, "offline_joint": jointGuard, "owner": identity, "destination": q["destination"], "execution_host": hostname,
		"operation_id": p["operation_id"], "plan_sha256": p["plan_sha256"], "record_id": ids[0], "scope": scope}
	n := p
	if client == "native" {
		if !taskPattern.MatchString(task) || identity["cindy_ssh_provider"] != "codex" {
			return nil, invalid
		}
		if _, _, e := nativeCoverage(p, identity, []string{str(ids[0])}); e != nil {
			return nil, e
		}
		env["cindy_task"] = task
		env["native_ids"] = ids
		env["native_root"] = identity["root"]
	} else {
		f := sessionMap(p["frontend"])
		n = sessionMap(p["native_plan"])
		if f["profile"] != identity["root"] || len(sessionItems(p, "child_batches")) != 2 || len(sessionItems(scope, "native_ids")) == 0 ||
			digest(scope["native_ids"]) != digest(f["native_ids"]) || digest(scope["engines"]) != digest([]string{"codex"}) {
			return nil, invalid
		}
		env["native_ids"], env["native_root"] = scope["native_ids"], f["native_root"]
		if client == "orca" {
			authority, e := orcarecords.ExecutorAuthority(f)
			if e != nil {
				return nil, e
			}
			env["authority"], env["workspace_id"] = authority, f["workspace_id"]
		} else {
			paths := sessionItems(sessionMap(p["selection"]), client+"_bindings")
			if len(paths) != 1 {
				return nil, invalid
			}
			env["bindings"] = paths[0]
		}
	}
	runtime := sessionMap(sessionMap(n["native_parent_writer"])["runtime"])
	if !hashPattern.MatchString(str(runtime["sha256"])) || str(runtime["path"]) == "" {
		return nil, invalid
	}
	env["codex_runtime"] = runtime
	return env, nil
}

func jointWorker(q, identity object, hostname string, call JointOperation) (object, int) {
	verb, client := str(q["verb"]), str(q["client"])
	id, task := str(q["operation_id"]), str(q["cindy_task"])
	if verb == "plan" {
		opts := map[string][]string{"client": {client}, "codex_bin": {str(q["codex_bin"])}, "record_id": {str(q["record_id"])}}
		if client == "native" {
			if identity["cindy_ssh_provider"] != "codex" {
				return refused(q, "cindy_ssh_provider_unverified"), 1
			}
			opts["codex_home"] = []string{str(identity["root"])}
		} else {
			opts["engine"] = []string{"codex"}
			opts[client+"_root"] = []string{str(identity["root"])}
			if q["bindings"] != nil {
				opts[client+"_bindings"] = []string{str(q["bindings"])}
			}
		}
		result, rc := localJointStep(call, client, verb, opts)
		if rc != 0 || result["goal_status"] != "ready" {
			r := refused(q, "remote_joint_plan_blocked")
			r["result"] = result
			return r, 1
		}
		id = str(result["operation_id"])
	}
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		return refused(q, "remote_joint_plan_invalid"), 1
	}
	p, e := legacy.ReadPlan(path)
	if e != nil || p["operation_id"] != id || p["plan_path"] != path {
		return refused(q, "remote_joint_plan_invalid"), 1
	}
	name := jointPath(path)
	if verb != "plan" {
		stored, err := loadEnvelope(name)
		if err != nil || digest(stored) != q["approval"] {
			return refused(q, "remote_plan_approval_mismatch"), 1
		}
		task = str(stored["cindy_task"])
	}
	env, e := jointEnvelope(q, identity, p, hostname, task)
	if e != nil || !sessionOwnerMatches(q, identity, hostname) {
		return refused(q, "remote_joint_binding_changed"), 1
	}
	approval := digest(env)
	out := maps.Clone(env)
	out["approval"], out["goal_status"] = approval, "ready"
	if verb == "plan" {
		if !jointPlanMatches(q, env) || publishEnvelope(name, env) != nil {
			return refused(q, "remote_joint_publication_failed"), 1
		}
		out["actions"], out["child_batches"], out["storages"] = p["actions"], p["child_batches"], p["storages"]
		return out, 0
	}
	if approval != q["approval"] {
		return refused(q, "remote_joint_binding_changed"), 1
	}
	paired := oneOf(client, "native", "orca")
	pin := name + ".controller"
	if paired {
		frozen, err := loadEnvelope(pin)
		if err == nil && frozen["approval"] == approval {
			out["controller_approval"] = frozen["controller_approval"]
		}
	}
	step := func(action string) (object, int) {
		opts := map[string][]string{"operation_id": {id}, "plan": {path}}
		if action == "apply" {
			opts["authorized_plan_sha256"] = []string{str(p["plan_sha256"])}
			opts["clients_closed"] = []string{"true"}
		}
		return localJointStep(call, client, action, opts)
	}
	status, rc := step("status")
	if status["operation_id"] != id || status["plan_sha256"] != p["plan_sha256"] {
		return nativeWireFailure(out, status, "remote_joint_history_unverified", true)
	}
	result := status
	if verb == "apply" {
		if q["clients_closed"] != true || paired && (!has(q, "controller_approval") || has(out, "controller_approval") && q["controller_approval"] != out["controller_approval"]) {
			return nativeWireFailure(out, status, "remote_joint_approval_required", false)
		}
		if status["modified"] == true || status["mutation_started"] == true || status["goal_status"] == "unknown" {
			verb = "verify"
		} else if rc != 0 || status["goal_status"] != "ready" || status["modified"] != false || status["mutation_started"] != false {
			return nativeWireFailure(out, status, "remote_joint_not_ready", false)
		} else if paired && !has(out, "controller_approval") {
			if publishEnvelope(pin, object{"approval": approval, "controller_approval": q["controller_approval"]}) != nil {
				return nativeWireFailure(out, status, "remote_joint_controller_pin_unverified", true)
			}
			out["controller_approval"] = q["controller_approval"]
		}
	}
	if verb != "status" {
		result, rc = step(verb)
		if verb == "apply" && rc == 0 {
			status = result
			result, rc = step("verify")
		}
		for _, key := range []string{"modified", "mutation_started"} {
			if status[key] == true {
				result[key] = true
			}
		}
		if !sessionOwnerMatches(q, identity, hostname) || result["plan_sha256"] != p["plan_sha256"] || result["operation_id"] != id {
			return nativeWireFailure(out, status, "remote_joint_result_unverified", true)
		}
	}
	out["goal_status"], out["result"] = result["goal_status"], result
	return out, rc
}
