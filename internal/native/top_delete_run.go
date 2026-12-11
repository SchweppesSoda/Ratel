package native

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func nativeRunReceiptPath(plan string) string {
	return strings.TrimSuffix(plan, filepath.Ext(plan)) + ".run.json"
}

func newRunReceipt(path string) (hostfs.IdentityInfo, error) {
	var empty hostfs.IdentityInfo
	if hostfs.Local(path) == "" {
		return empty, errors.New("the run receipt requires a local destination")
	}
	dir := filepath.Dir(path)
	info, e := observed(dir, "dir")
	if e != nil {
		return empty, e
	}
	parent, ok := hostfs.Identity(dir, info)
	if !ok {
		return empty, unproven
	}
	if _, e = os.Lstat(path); e == nil {
		return empty, errors.New("the run receipt already exists")
	} else if !errors.Is(e, os.ErrNotExist) {
		return empty, e
	}
	return parent, nil
}

// The native run verb authorizes one exact selection with an explicit closure
// acknowledgement. It first publishes the same immutable parent reviewed by
// plan/apply. A later process can recover the original ID if the run exits.
func runTopDelete(o options) (any, int, bool) {
	failure := func(id, hash, code string, e error) (any, int, bool) {
		value, rc, handled := nativeParentFailure("delete", "run", id, hash, code, e)
		d := value.(doc)
		d["scope"] = doc{"client": "native", "projects": []string{}, "all_projects": false, "record_ids": append([]string{}, o["record_id"]...), "engines": append([]string{}, o["engine"]...)}
		d["counts"] = doc{}
		return d, rc, handled
	}
	if e := nativeParentOptions(o, "delete_action client codex_home codex_bin record_id engine yes clients_closed out timeout"); e != nil {
		return failure("unaccepted", "", "invalid_operation_scope", e)
	}
	if val(o, "clients_closed") != "true" {
		return failure("unaccepted", "", "clients_closed_ack_required", errors.New("clients_closed_ack_required"))
	}
	if _, e := rpcDeadline(o); e != nil {
		return failure("unaccepted", "", "invalid_timeout", e)
	}
	if requested := val(o, "out"); requested != "" {
		abs, e := filepath.Abs(requested)
		if e != nil {
			return failure("unaccepted", "", "operation_backend_failed", e)
		}
		if _, e = newRunReceipt(nativeRunReceiptPath(abs)); e != nil {
			return failure("unaccepted", "", "operation_backend_failed", e)
		}
	}
	planOpts := options{"delete_action": {"plan"}, "client": {"native"}, "codex_home": o["codex_home"], "codex_bin": o["codex_bin"], "record_id": o["record_id"], "engine": o["engine"], "out": o["out"]}
	result, code, _ := newTopDelete(planOpts)
	preview := result.(doc)
	if code != 0 {
		preview["subcommand"] = "run"
		return preview, code, true
	}
	id, h, path := str(preview["operation_id"]), str(preview["plan_sha256"]), str(preview["plan_path"])
	d, e := legacy.ReadPlan(path)
	if e != nil || d["operation_id"] != id || d["plan_sha256"] != h {
		return failure(id, h, "native_parent_binding_invalid", errors.New("cannot re-open the exact published parent approval"))
	}
	n, e := parentOf(d)
	if e != nil {
		return failure(id, h, "native_parent_binding_invalid", e)
	}
	destination := nativeRunReceiptPath(path)
	parent, e := newRunReceipt(destination)
	if e != nil {
		return failure(id, h, "operation_backend_failed", e)
	}
	args := options{"operation_id": {id}, "plan": {path}, "authorized_plan_sha256": {h}, "clients_closed": {"true"}, "timeout": o["timeout"]}
	value, code, _ := n.command("delete", "apply", args)
	resultDoc := value.(doc)
	// The product can delete the exact record and lose its reply. An original
	// child journal permits a metadata-only cold check, never another RPC.
	if resultDoc["mutation_started"] == true {
		fresh, rc, _ := n.command("operation", "verify", options{"operation_id": {id}, "plan": {path}})
		check := fresh.(doc)
		check["modified"] = check["modified"] == true || resultDoc["modified"] == true
		check["mutation_started"] = true
		resultDoc, code = check, rc
	}
	return publishRunReceipt(d, resultDoc, code, destination, parent)
}

func publishRunReceipt(d, resultDoc doc, code int, destination string, parent hostfs.IdentityInfo) (any, int, bool) {
	id, h, path := str(d["operation_id"]), str(d["plan_sha256"]), str(d["plan_path"])
	resultDoc["command"], resultDoc["subcommand"], resultDoc["scope"] = "delete", "run", d["scope"]
	resultDoc["run_operation_id"] = id
	resultDoc["rounds"] = []doc{{"operation_id": id, "plan_path": path, "plan_sha256": h, "goal_status": resultDoc["goal_status"]}}
	manifest := shallow(resultDoc)
	delete(manifest, "command")
	delete(manifest, "subcommand")
	// Another process can claim the receipt after preflight. PublishNew keeps
	// that file intact; the durable child still records any completed write.
	published, e := hostfs.PublishNew(destination, parent, []byte(canonical(manifest)+"\n"))
	if e != nil {
		resultDoc["goal_status"], resultDoc["goal_satisfied"] = "unknown", false
		resultDoc["expected_run_receipt_path"] = destination
		resultDoc["run_receipt_published"] = published
		resultDoc["blockers"] = []doc{{"blocker_code": "run_receipt_publication_unverified", "scope": "operation", "severity": "error", "retryable": true, "message": e.Error()}}
		return resultDoc, 1, true
	}
	resultDoc["run_receipt_path"] = destination
	return resultDoc, code, true
}
