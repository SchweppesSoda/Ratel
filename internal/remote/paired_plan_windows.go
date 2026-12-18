package remote

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const controllerSchema = "ratel.ssh-controller.v1"

type options = map[string][]string

func value(o options, k string) string {
	if len(o[k]) != 1 {
		return ""
	}
	return o[k][0]
}

func controllerOptions(o options, fields string) bool {
	names := strings.Fields("json progress format " + fields)
	for key, values := range o {
		if len(values) > 1 || len(values) == 1 && !slices.Contains(names, key) {
			return false
		}
	}
	return true
}

func pairedRequest(env object, verb string) object {
	identity := sessionMap(env["owner"])
	return object{"protocol": protocol, "offline_joint": jointGuard, "verb": verb, "client": identity["client"],
		"root": identity["root"], "owner": identity["store_id"], "operation_id": env["operation_id"],
		"approval": digest(env), "destination": env["destination"]}
}

func controllerBlocked(reason string) (any, int, bool) {
	return object{"goal_status": "blocked", "error": reason, "modified": false, "mutation_started": false}, 3, true
}

func newController(o options, via transport) (any, int, bool) {
	client := value(o, "client")
	fields := "delete_action client record_id out " + client + "_remote_plan " + client + "_root"
	if client == "cindy" {
		fields += " cindy_db"
	}
	if !oneOf(client, "cindy", "orca") || !controllerOptions(o, fields) || value(o, "record_id") == "" {
		return controllerBlocked("remote_controller_exact_selection_required")
	}
	path, e := filepath.Abs(value(o, client+"_remote_plan"))
	if e != nil {
		return controllerBlocked("remote_controller_import_invalid")
	}
	raw, e := safeFileData(path, maxReply)
	if e != nil {
		return controllerBlocked("remote_controller_import_invalid")
	}
	preview, e := decode(raw)
	env := jointCommitment(preview)
	if e != nil || env["offline_joint"] != jointGuard || preview["approval"] != digest(env) || preview["goal_status"] != "ready" || env["destination"] == localOwner {
		return controllerBlocked("remote_controller_import_unverified")
	}
	root := value(o, client+"_root")
	sel := object{"client": client, "root": root, "record_id": value(o, "record_id")}
	if client == "cindy" {
		db := value(o, "cindy_db")
		if root == "" {
			root = filepath.Dir(db)
			sel["root"] = root
		}
		sel["database"] = db
	}
	frozen, _, e := pairedSnapshot(sel, env)
	if e != nil {
		return controllerBlocked(e.Error())
	}
	q := pairedRequest(env, "status")
	status, rc := jointExchange(q, via, "")
	if rc != 0 || status["goal_status"] != "ready" || has(status, "controller_approval") || digest(jointCommitment(status)) != digest(env) {
		return controllerBlocked("remote_controller_executor_not_ready")
	}
	var nonce [12]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return controllerBlocked("remote_controller_nonce_failed")
	}
	id := "ssh-" + client + "-" + hex.EncodeToString(nonce[:])
	path, e = legacy.PlanLocation(id, "")
	if e != nil {
		return controllerBlocked(e.Error())
	}
	export, e := legacy.PlanLocation(id, value(o, "out"))
	if e != nil {
		return controllerBlocked(e.Error())
	}
	for _, dst := range []string{path, export} {
		rel, e := filepath.Rel(root, dst)
		if e == nil && (rel == "." || filepath.IsLocal(rel)) {
			return controllerBlocked("remote_controller_plan_overlaps_profile")
		}
	}
	name := "delete_frontend_session"
	aid := client + ":" + value(o, "record_id")
	plan := object{"schema_version": controllerSchema, "document_type": "operation_plan", "goal_status": "ready",
		"operation_id": id, "plan_path": path, "selection": sel, "controller": frozen, "executor": env, "executor_approval": digest(env),
		"actions": []object{{"action_id": aid, "kind": name, "record_id": sel["record_id"]}},
		"child_batches": []object{{"child_operation_id": env["operation_id"], "approval": digest(env), "destination": env["destination"]},
			{"storage_id": "storage-" + pairedHash([]byte(root))[:16], "child_operation_id": id + "-2", "location": root, "mutation_family": name, "action_ids": []string{aid}, "depends_on": []any{env["operation_id"]}}}}
	plan["plan_sha256"], e = legacy.PlanHash(plan)
	if e != nil {
		return controllerBlocked(e.Error())
	}
	if e = legacy.PublishOfflinePlan(path, export, plan, nil); e != nil {
		return controllerBlocked(e.Error())
	}
	return plan, 0, true
}

func readControllerPlan(path string) (object, error) {
	plan, e := legacy.ReadPlan(path)
	if e != nil || plan["schema_version"] != controllerSchema {
		return nil, changedController
	}
	id := str(plan["operation_id"])
	defaultPath, e := legacy.PlanLocation(id, "")
	if e != nil || defaultPath != plan["plan_path"] {
		return nil, changedController
	}
	original, e := legacy.ReadPlan(defaultPath)
	if e != nil || digest(original) != digest(plan) || digest(plan["executor"]) != plan["executor_approval"] {
		return nil, changedController
	}
	return plan, nil
}

func controllerGate(path string, status object, send func(string) error) error {
	if path == "" {
		return errors.New("remote_controller_plan_required")
	}
	plan, e := readControllerPlan(path)
	if e != nil || digest(plan["executor"]) != digest(jointCommitment(status)) {
		return changedController
	}
	// A worker that went back to ready cannot invalidate a completion
	// already witnessed on this controller. Never dispatch through it.
	if _, err := os.Lstat(jointPath(str(plan["plan_path"])) + ".verified"); !errors.Is(err, os.ErrNotExist) {
		return errors.New("remote_controller_history_conflict")
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return e
	}
	defer tx.Close()
	return withPairedFiles(plan, tx, nil, func() error { return send(str(plan["plan_sha256"])) })
}

// ControllerOperation reserves the paired plan namespace. Only approved local
// images may be written, never an action or a path copied from an SSH reply.
func ControllerOperation(words []string, o options) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	verb := value(o, "delete_action")
	if words[0] == "operation" && len(words) == 2 {
		verb = words[1]
	} else if words[0] != "delete" {
		return nil, 0, false
	}
	if oneOf(verb, "plan", "run") && (len(o["cindy_remote_plan"]) > 0 || len(o["orca_remote_plan"]) > 0) {
		if verb != "plan" {
			return controllerBlocked("remote_controller_separate_approval_required")
		}
		return newController(o, ssh)
	}
	id := value(o, "operation_id")
	if !strings.HasPrefix(id, "ssh-orca-") && !strings.HasPrefix(id, "ssh-cindy-") {
		return nil, 0, false
	}
	fields := "operation_id plan"
	if verb == "apply" {
		fields += " delete_action authorized_plan_sha256 clients_closed"
	}
	if !oneOf(verb, "apply", "status", "verify") || !controllerOptions(o, fields) {
		return controllerBlocked("remote_controller_invalid_options")
	}
	path, e := legacy.PlanLocation(id, value(o, "plan"))
	if e != nil {
		return controllerBlocked(e.Error())
	}
	plan, e := readControllerPlan(path)
	if e != nil || plan["operation_id"] != id || verb == "apply" && (value(o, "authorized_plan_sha256") != plan["plan_sha256"] || value(o, "clients_closed") != "true") {
		return controllerBlocked("remote_controller_approval_mismatch")
	}
	return controllerStep(plan, verb, ssh)
}

func controllerStep(plan object, verb string, via transport) (any, int, bool) {
	env := sessionMap(plan["executor"])
	scope := sessionMap(plan["controller"])
	dirs := sessionItems(scope, "directories")
	verify := func() error { return pairedAfter(plan) }
	var remote object
	confirm := func() error {
		action := "verify"
		if verb == "status" {
			action = "status"
		}
		reply, rc := jointExchange(pairedRequest(env, action), via, "")
		// jointExchange returns the bound status as a partial result if the
		// subsequent verify disconnects. Keep it for reporting only.
		if remote == nil && reply["mutation_request_dispatched"] == false {
			remote = reply
		}
		if !jointBound(pairedRequest(env, action), reply) {
			return errors.New("remote_original_completion_unverified")
		}
		if remote == nil || remote["goal_status"] != "complete" {
			remote = reply
		}
		if rc != 0 || reply["goal_status"] != "complete" || reply["controller_approval"] != plan["plan_sha256"] {
			return errors.New("remote_original_completion_unverified")
		}
		return nil
	}
	// No plan import or preceding apply response is a completion receipt.
	remoteErr := confirm()
	// Preserve the original verified batches for reporting when a later
	// connection fails. A cached result can never satisfy the write gate.
	archive := jointPath(str(plan["plan_path"])) + ".verified"
	if remoteErr == nil && verb != "status" {
		prior, err := loadEnvelope(archive)
		if err != nil {
			if err = publishEnvelope(archive, remote); err != nil {
				prior, err = loadEnvelope(archive)
			} else {
				prior = remote
			}
		}
		if err != nil || !controllerReceipt(plan, prior) {
			remoteErr = errors.New("remote_controller_receipt_unavailable")
		}
	}
	stage := func(tx *hostfs.FileTransaction, start func() error) error {
		return withPairedFiles(plan, tx, start, confirm)
	}
	local, e := legacy.CompanionStep(plan, 1, dirs, verb == "apply" && remoteErr == nil, verify, nil, stage)
	if e == nil && local["goal_status"] == "ready" {
		fresh, _, err := pairedSnapshot(sessionMap(plan["selection"]), env)
		if err != nil || digest(fresh) != digest(scope) {
			e = changedController
		}
	}
	fact := sessionMap(remote["result"])
	historical := false
	if remoteErr != nil {
		if prior, err := loadEnvelope(archive); err == nil && controllerReceipt(plan, prior) {
			fact = sessionMap(prior["result"])
			historical = true
		}
	}
	batches := slices.Clone(sessionItems(fact, "batches"))
	if len(batches) == 0 {
		batches = append(batches, object{"child_operation_id": env["operation_id"], "status": "unknown"})
	}
	local["child_operation_id"] = str(plan["operation_id"]) + "-2"
	local["status"] = local["goal_status"]
	if e != nil {
		local["status"] = "unknown"
	}
	batches = append(batches, local)
	r := object{"schema_version": "larj.operation-result.v1", "operation_id": plan["operation_id"], "plan_sha256": plan["plan_sha256"],
		"executor_operation_id": env["operation_id"], "batches": batches, "goal_status": "unknown", "goal_satisfied": false,
		"modified": fact["modified"] == true || local["modified"] == true, "mutation_started": fact["mutation_started"] == true || local["mutation_started"] == true}
	if historical {
		r["executor_evidence"] = "previously_verified"
	}
	if e != nil {
		r["error"] = e.Error()
		return r, 1, true
	}
	if verb == "status" && !historical && local["goal_status"] == "ready" && remote["goal_status"] == "ready" {
		r["goal_status"] = "ready"
		return r, 0, true
	}
	if remoteErr != nil {
		r["error"] = remoteErr.Error()
		return r, 1, true
	}
	if local["goal_status"] != "complete" || local["modified"] != true || local["mutation_started"] != true {
		r["error"] = "remote_controller_commit_pending"
		return r, 1, true
	}
	r["goal_status"], r["goal_satisfied"] = "complete", true
	return r, 0, true
}

func controllerReceipt(plan, reply object) bool {
	req := pairedRequest(sessionMap(plan["executor"]), "verify")
	return reply["request_sha256"] == digest(req) && reply["controller_approval"] == plan["plan_sha256"] &&
		reply["goal_status"] == "complete" && jointBound(req, reply)
}
