package remote

import (
	"errors"
	"fmt"
	"maps"
)

func jointPlanMatches(q, env object) bool {
	if q["record_id"] != env["record_id"] || !sameRoot(str(q["codex_bin"]), str(sessionMap(env["codex_runtime"])["path"])) {
		return false
	}
	if q["client"] == "native" {
		return q["cindy_task"] == env["cindy_task"]
	}
	return q["client"] == "orca" || sameRoot(str(q["bindings"]), str(env["bindings"]))
}

func jointCommitment(reply object) object {
	env := object{}
	for _, key := range []string{"protocol", "offline_joint", "owner", "destination", "execution_host", "operation_id", "plan_sha256", "record_id", "scope", "cindy_task", "authority", "workspace_id", "bindings", "native_ids", "native_root", "codex_runtime"} {
		if has(reply, key) {
			env[key] = reply[key]
		}
	}
	return env
}

func jointBound(q, reply object) bool {
	identity := sessionMap(reply["owner"])
	env := jointCommitment(reply)
	scope := sessionMap(env["scope"])
	if reply["offline_joint"] != jointGuard || reply["protocol"] != protocol || digest(env) != reply["approval"] ||
		identity["client"] != q["client"] || identity["store_id"] != q["owner"] || !sameRoot(str(q["root"]), str(identity["root"])) ||
		q["destination"] != reply["destination"] || !printable(str(env["execution_host"])) ||
		!hashPattern.MatchString(str(env["plan_sha256"])) || !opPattern.MatchString(str(env["operation_id"])) ||
		scope["client"] != q["client"] || digest(scope["record_ids"]) != digest([]any{env["record_id"]}) ||
		len(sessionItems(env, "native_ids")) == 0 || !hashPattern.MatchString(str(sessionMap(env["codex_runtime"])["sha256"])) {
		return false
	}
	if q["verb"] == "plan" {
		return jointPlanMatches(q, env) && reply["goal_status"] == "ready"
	}
	result := sessionMap(reply["result"])
	if reply["approval"] != q["approval"] || reply["operation_id"] != q["operation_id"] || result["operation_id"] != q["operation_id"] ||
		result["plan_sha256"] != reply["plan_sha256"] || result["goal_status"] != reply["goal_status"] || digest(result["scope"]) != digest(scope) {
		return false
	}
	batches := sessionItems(result, "batches")
	count := 2
	if q["client"] == "native" {
		count = 1
	}
	if len(batches) != count {
		return false
	}
	for i, raw := range batches {
		b := sessionMap(raw)
		if b["child_operation_id"] != fmt.Sprintf("%s-%d", q["operation_id"], i+1) {
			return false
		}
		if result["goal_status"] == "complete" && (b["status"] != "complete" || count == 2 && (b["modified"] != true || b["mutation_started"] != true)) {
			return false
		}
		if result["goal_status"] == "ready" && (b["status"] != "pending" || b["mutation_started"] == true || b["modified"] == true) {
			return false
		}
	}
	return result["goal_status"] != "complete" || result["modified"] == true && result["mutation_started"] == true && result["goal_satisfied"] == true
}

func jointExchange(q object, via transport, controller string) (object, int) {
	if err := validate(q, false); err != nil {
		return refused(q, err.Error()), 1
	}
	if q["verb"] == "plan" {
		probe := object{"protocol": protocol, "verb": "doctor", "client": q["client"], "root": q["root"], "destination": q["destination"]}
		hello, rc := exchange(probe, via, false)
		identity := sessionMap(hello["owner"])
		if rc != 0 || hello["diagnostic"] != diagnostic || hello["offline_joint"] != jointGuard || hello["goal_status"] != "complete" ||
			identity["store_id"] != q["owner"] || !sameRoot(str(q["root"]), str(identity["root"])) || !versionPattern.MatchString(str(hello["manager_version"])) {
			return stopBeforeDispatch(q, nil, "remote_joint_capability_unverified")
		}
		reply, rc := exchange(q, via, false)
		if rc == 0 && (!jointBound(q, reply) || reply["execution_host"] != hello["execution_host"]) {
			return connectionFailure(q)
		}
		return reply, rc
	}
	check := maps.Clone(q)
	delete(check, "clients_closed")
	check["verb"] = "status"
	status, rc := exchange(check, via, false)
	if !jointBound(check, status) {
		// A missing or mismatched observation cannot establish non-dispatch.
		return stopBeforeDispatch(q, object{"goal_status": "unknown"}, "remote_joint_history_unverified")
	}
	if q["verb"] == "status" {
		return status, rc
	}
	fact := sessionMap(status["result"])
	if q["verb"] == "apply" && q["clients_closed"] != true {
		return stopBeforeDispatch(q, status, "clients_closed_ack_required")
	}
	if q["verb"] == "verify" || fact["modified"] == true || fact["mutation_started"] == true || fact["goal_status"] == "unknown" {
		check["verb"] = "verify"
	} else if rc != 0 || status["goal_status"] != "ready" || fact["modified"] != false || fact["mutation_started"] != false {
		return stopBeforeDispatch(q, status, "remote_joint_preflight_unverified")
	} else {
		check["verb"], check["clients_closed"] = "apply", true
	}
	send := func() (object, int) {
		reply, code := exchange(check, via, false)
		if !jointBound(check, reply) || has(check, "controller_approval") && check["controller_approval"] != reply["controller_approval"] {
			if check["verb"] == "apply" {
				return connectionFailure(check)
			}
			return stopBeforeDispatch(q, status, "remote_joint_verification_unavailable")
		}
		now := sessionMap(reply["result"])
		if reason := historyRegression(fact, now); reason != "" {
			if check["verb"] == "apply" {
				return connectionFailure(check)
			}
			return stopBeforeDispatch(q, status, "remote_joint_"+reason)
		}
		return reply, code
	}
	if check["verb"] == "apply" && oneOf(str(q["client"]), "native", "orca") {
		var result object
		var code int
		err := controllerGate(controller, status, func(hash string) error {
			if has(status, "controller_approval") && status["controller_approval"] != hash {
				return errors.New("remote_controller_pin_changed")
			}
			check["controller_approval"] = hash
			result, code = send()
			return nil
		})
		if result != nil {
			return result, code
		}
		if err != nil {
			return stopBeforeDispatch(q, status, err.Error())
		}
		return stopBeforeDispatch(q, status, "remote_controller_missing")
	}
	return send()
}
