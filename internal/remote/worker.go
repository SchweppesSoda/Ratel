package remote

import (
	"errors"
	"io"
	"os"

	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/orcarecords"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

const managerVersion = "0.1.0"

func refused(q object, reason string) object {
	goal := "blocked"
	if str(q["verb"]) == "apply" {
		goal = "unknown"
	}
	return object{"protocol": protocol, "error": reason, "goal_status": goal}
}

// A validated remote envelope binds a physical owner independently of the CLI
// that dispatches the request. Unsupported native operations do not mutate.
func dispatch(q object, executor bool, joint JointOperation) (object, int) {
	if err := validate(q, executor); err != nil {
		return refused(q, err.Error()), 1
	}
	verb, client := str(q["verb"]), str(q["client"])
	if verb == "doctor" {
		result, rc := inspectStore(q)
		if rc == 0 && joint != nil {
			result["offline_joint"] = jointGuard
		}
		return result, rc
	}
	if executor && (!oneOf(client, "native", "claude", "pi") || has(q, "controller_approval") || verb == "plan" && !has(q, "cindy_hosted")) {
		return refused(q, "cindy_executor_only_scope_invalid"), 1
	}
	hostname, err := os.Hostname()
	if err != nil {
		return refused(q, "store_identity_unverified"), 1
	}
	identity, err := owner(q, hostname)
	if err != nil {
		return refused(q, "store_identity_unverified"), 1
	}
	if verb != "records" && q["owner"] != identity["store_id"] {
		return refused(q, "remote_owner_changed"), 1
	}
	if verb == "records" && oneOf(client, "native", "pi", "claude", "t3code", "paseo", "orca") {
		var rows []object
		if client == "native" {
			rows, err = native.RemoteRecords(str(identity["root"]))
		} else if client == "orca" {
			rows, err = orcarecords.RemoteRecords(str(identity["root"]))
			if err != nil {
				return refused(q, err.Error()), 1
			}
		} else if client == "t3code" {
			rows, err = t3Records(str(identity["root"]))
			if err != nil {
				return refused(q, "t3code_thread_projection_unavailable"), 1
			}
		} else if client == "paseo" {
			rows, err = paseoRecords(str(identity["root"]))
			if err != nil {
				return refused(q, "paseo_registry_inventory_incomplete"), 1
			}
		} else {
			rows, err = records.Remote(client, str(identity["root"]), str(identity["agent_dir"]))
		}
		if err != nil {
			return refused(q, "remote_native_inventory_incomplete"), 1
		}
		result := object{"protocol": protocol, "owner": identity, "goal_status": "complete", "records": rows}
		if client == "orca" {
			result["runtime"] = orcarecords.RuntimeObservation(str(identity["root"]))
		}
		after, err := owner(q, hostname)
		if err != nil || identity["store_id"] != after["store_id"] {
			return refused(q, "remote_owner_changed"), 1
		}
		return result, 0
	}
	if !executor && (has(q, "offline_joint") || client == "native" && verb == "status" && cindyApproval(q)) {
		return jointWorker(q, identity, hostname, joint)
	}
	if !executor && client == "native" && oneOf(verb, "plan", "apply", "status", "verify") {
		return nativeWorker(q, identity, hostname)
	}
	if !executor && oneOf(client, "pi", "claude") && oneOf(verb, "plan", "apply", "status", "verify") {
		return sessionWorker(q, identity, hostname)
	}
	return refused(q, "remote_backend_unavailable"), 1
}

func readFrame(raw []byte, local, executor bool, joint JointOperation) ([]byte, int, error) {
	if len(raw) > maxRequest {
		return nil, 1, errors.New("remote_request_too_large")
	}
	q, err := decode(raw)
	if err != nil {
		return nil, 1, err
	}
	var result object
	code := 1
	if (str(q["destination"]) == localOwner) != local {
		result = refused(q, "remote_local_owner_transport_mismatch")
	} else {
		result, code = dispatch(q, executor, joint)
	}
	result["destination"] = q["destination"]
	result["request_sha256"] = digest(q)
	if has(q, "operation_id") && !has(result, "operation_id") {
		result["operation_id"] = q["operation_id"]
	}
	encoded, err := canonical(result)
	if err != nil || len(encoded) > maxReply {
		small := refused(q, "remote_reply_too_large")
		for _, key := range []string{"request_sha256", "destination", "operation_id"} {
			if has(result, key) {
				small[key] = result[key]
			}
		}
		encoded, err = canonical(small)
		return encoded, 1, err
	}
	return encoded, code, nil
}

// Worker reads one bounded SSH request and delegates joint operations to the CLI coordinator.
func Worker(in io.Reader, out io.Writer, joint JointOperation) int {
	raw, err := io.ReadAll(io.LimitReader(in, maxRequest+1))
	var encoded []byte
	code := 1
	if err == nil {
		encoded, code, err = readFrame(raw, false, false, joint)
	}
	if err != nil {
		encoded, _ = canonical(refused(nil, err.Error()))
	}
	if _, err := out.Write(append(encoded, '\n')); err != nil {
		return 1
	}
	return code
}
