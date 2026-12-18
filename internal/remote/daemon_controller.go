package remote

import "maps"

// Frozen Python workers can dispatch both desktop RPCs through the same apply
// frame used for a provider-only operation. Read the original binding first.
func daemonWriteBlocker(q, reply object) string {
	switch reply["completion_scope"] {
	case "t3_soft_delete":
		return "t3code_cascade_scope_unfrozen"
	case "paseo_daemon_delete":
		return "paseo_daemon_conditional_delete_unavailable"
	case "bound_frontend_and_native":
		return "remote_frontend_and_native_commit_unverified"
	case "bound_provider_only":
		provider, scope := sessionMap(reply["provider_owner"]), sessionMap(reply["scope"])
		engine := str(provider["client"])
		ids, selected := sessionItems(reply, "native_ids"), sessionItems(scope, "record_ids")
		if reply["daemon_record_action"] == "none" && str(reply["daemon_record_id"]) != "" &&
			(q["verb"] != "plan" || q["provider_only"] == true && q["record_id"] == reply["daemon_record_id"]) &&
			hashPattern.MatchString(str(provider["store_id"])) && str(provider["root"]) != "" &&
			oneOf(engine, "pi", "claude") && scope["client"] == engine && len(ids) == 1 && len(selected) == 1 &&
			str(ids[0]) != "" && str(ids[0]) == str(reply["record_id"]) && str(selected[0]) == str(ids[0]) {
			return ""
		}
	}
	return "remote_daemon_scope_unverified"
}

func daemonResultBound(q, reply object) bool {
	owner, fact := sessionMap(reply["owner"]), sessionMap(reply["result"])
	return owner["client"] == q["client"] && owner["store_id"] == q["owner"] && sameRoot(str(q["root"]), str(owner["root"])) &&
		reply["approval"] == q["approval"] && fact["operation_id"] == q["operation_id"] &&
		hashPattern.MatchString(str(fact["plan_sha256"])) && (!has(reply, "plan_sha256") || reply["plan_sha256"] == fact["plan_sha256"])
}

func daemonExchange(q object, via transport) (object, int) {
	if !oneOf(str(q["verb"]), "apply", "verify") {
		reply, rc := exchange(q, via, false)
		if q["verb"] == "plan" && rc == 0 && reply["goal_status"] == "ready" {
			if reason := daemonWriteBlocker(q, reply); reason != "" {
				reply["execution_supported"], reply["write_blocker"] = false, reason
			}
		}
		return reply, rc
	}
	if err := validate(q, false); err != nil {
		return refused(q, err.Error()), 1
	}
	check := maps.Clone(q)
	check["verb"] = "status"
	delete(check, "clients_closed")
	status, rc := exchange(check, via, false)
	fact := sessionMap(status["result"])
	if !daemonResultBound(q, status) {
		// Even an error reply can carry a result for another owner or approval.
		delete(status, "result")
		reason := str(status["error"])
		if reason == "" {
			reason = "remote_daemon_status_unverified"
			status["goal_status"] = "unknown"
		}
		return stopBeforeDispatch(q, status, reason)
	}
	if reason := daemonWriteBlocker(q, status); reason != "" {
		return stopBeforeDispatch(q, status, reason)
	}
	if q["verb"] == "apply" && q["clients_closed"] != true {
		return stopBeforeDispatch(q, status, "clients_closed_ack_required")
	}
	if q["verb"] == "verify" || fact["modified"] == true || fact["mutation_started"] == true {
		check["verb"] = "verify"
	} else if rc != 0 || status["plan_sha256"] != fact["plan_sha256"] || status["goal_status"] != "ready" || !pendingOperation(fact) {
		return stopBeforeDispatch(q, status, "remote_provider_preflight_unverified")
	} else {
		check["verb"], check["clients_closed"] = "apply", true
	}
	reply, code := exchange(check, via, false)
	if !daemonResultBound(q, reply) || !operationReplyMatches(q, fact, reply, code) ||
		daemonWriteBlocker(q, reply) != "" || digest(reply["provider_owner"]) != digest(status["provider_owner"]) ||
		reply["daemon_record_id"] != status["daemon_record_id"] || reply["record_id"] != status["record_id"] {
		if check["verb"] == "apply" {
			return connectionFailure(check)
		}
		return stopBeforeDispatch(q, status, "remote_provider_verification_unavailable")
	}
	return reply, code
}
