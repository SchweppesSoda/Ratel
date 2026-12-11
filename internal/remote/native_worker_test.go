package remote

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// Exercise the controller through its transport. A lost response and a read
// from a downgraded worker may never turn into a second mutation request.
func TestNativeRemotePreflightControlsDispatch(t *testing.T) {
	owner := object{"client": "native", "root": "/synthetic", "store_id": strings.Repeat("1", 64)}
	const operation = "original-op"
	env := object{"protocol": protocol, "destination": "fixture", "owner": owner, "operation_id": operation, "plan_sha256": strings.Repeat("2", 64), "codex_runtime": object{"path": "/tools/codex"}, "native_parent_writer_sha256": strings.Repeat("3", 64)}
	approval := digest(env)
	for _, tc := range []struct {
		name, goal                    string
		started, verifiedWorker, loss bool
		verbs                         []string
	}{
		{"old worker", "ready", false, false, false, []string{"status"}},
		{"unresolved before dispatch", "unknown", false, true, false, []string{"status"}},
		{"previous dispatch", "unknown", true, true, false, []string{"status", "verify"}},
		{"completed", "complete", true, true, false, []string{"status", "verify"}},
		{"lost apply result", "ready", false, true, true, []string{"status", "apply"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := object{"protocol": protocol, "destination": "fixture", "client": "native", "root": "/synthetic", "owner": owner["store_id"], "operation_id": operation, "approval": approval, "clients_closed": true, "verb": "apply"}
			var calls []string
			via := func(host, cmd string, body []byte, _ time.Duration, _ int) (int, []byte, error) {
				req, err := decode(body)
				if err != nil || req["operation_id"] != operation || req["approval"] != approval || host != "fixture" || cmd != "ratel remote-worker" {
					t.Fatal("request binding", req, err)
				}
				verb := str(req["verb"])
				calls = append(calls, verb)
				if verb == "apply" && tc.loss {
					return 1, nil, errors.New("connection lost after dispatch")
				}
				r := object{}
				for k, v := range env {
					r[k] = v
				}
				if tc.verifiedWorker {
					r["native_write_guard"] = remoteNativeGuard
				}
				r["request_sha256"], r["approval"], r["goal_status"] = digest(req), approval, tc.goal
				batch := object{"child_operation_id": operation + "-1", "status": "pending"}
				if tc.started {
					batch["status"] = "complete"
				}
				r["result"] = object{"operation_id": operation, "plan_sha256": env["plan_sha256"], "goal_status": tc.goal, "modified": tc.started, "mutation_started": tc.started, "batches": []object{batch}}
				b, err := canonical(r)
				return 0, b, err
			}
			reply, _ := nativeExchange(q, via)
			if !slices.Equal(calls, tc.verbs) || reply["operation_id"] != operation {
				t.Fatal(calls, reply)
			}
			if tc.loss && reply["goal_status"] != "unknown" {
				t.Fatal("lost apply result settled", reply)
			}
		})
	}
}

func TestNativeTreeSelectionCannotFallBackToOneRecord(t *testing.T) {
	const first = "0a82cd18-4954-4039-8e3e-8c3159532237"
	const root = "16b57b8b-c6b9-40d0-a28d-c040ccb9f4a2"
	ids := []string{first, root}
	q := object{"protocol": protocol, "destination": "fixture", "client": "native", "root": "/synthetic", "verb": "plan", "record_ids": ids,
		"owner": strings.Repeat("1", 64), "frontend_only": false, "bindings": nil, "codex_bin": "/tools/codex"}
	if err := validate(q, false); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []any{[]string{first}, []string{first, first}, []any{first, nil}, []string{root, first}, []string{first, "*"}} {
		q["record_ids"] = invalid
		if validate(q, false) == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
	q["record_ids"] = ids
	q["record_id"] = root
	if validate(q, false) == nil {
		t.Fatal("accepted mixed request")
	}
	delete(q, "record_id")
	q["client"] = "pi"
	if validate(q, false) == nil {
		t.Fatal("accepted unsupported backend")
	}
	q["client"] = "native"
	via := func(host, cmd string, body []byte, _ time.Duration, _ int) (int, []byte, error) {
		request, err := decode(body)
		if err != nil || has(request, "record_id") || !slices.Equal(nativeTreeIDs(request["record_ids"]), ids) {
			t.Fatal("unexpected tree request", request, err)
		}
		reply := object{"protocol": protocol, "destination": host, "goal_status": "ready", "request_sha256": digest(request),
			"owner": object{"client": "native", "store_id": q["owner"]}, "operation_id": "older-operation", "native_write_guard": remoteNativeGuard}
		data, err := canonical(reply)
		return 0, data, err
	}
	reply, rc := nativeExchange(q, via)
	if rc == 0 || reply["mutation_request_dispatched"] != false {
		t.Fatal("accepted old worker", reply)
	}
}

func TestRemoteTreePreflightBindsAllMembers(t *testing.T) {
	const root = "16b57b8b-c6b9-40d0-a28d-c040ccb9f4a2"
	ids := []string{"0a82cd18-4954-4039-8e3e-8c3159532237", root, "d275a54e-7c89-45f4-8c8c-0fdea687b9ad"}
	owner := object{"client": "native", "root": "/synthetic", "store_id": strings.Repeat("1", 64)}
	env := object{"protocol": protocol, "destination": "fixture", "owner": owner, "operation_id": "op", "plan_sha256": strings.Repeat("2", 64),
		"native_parent_writer_sha256": strings.Repeat("3", 64), "codex_runtime": object{"path": "/tools/codex"}, "native_write_guard": remoteTreeGuard, "native_ids": ids, "record_id": root}
	for _, test := range []struct {
		name    string
		started bool
		verbs   []string
	}{
		{"send once", false, []string{"status", "apply"}},
		{"retry", true, []string{"status", "verify"}},
		{"verify lost", true, []string{"status", "verify"}},
		{"verify missing batch", true, []string{"status", "verify"}},
		{"shrink", false, []string{"status"}},
		{"change root", false, []string{"status"}},
		{"downgrade", false, []string{"status"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := object{"protocol": protocol, "destination": "fixture", "verb": "apply", "clients_closed": true, "owner": owner["store_id"], "client": "native",
				"root": "/synthetic", "operation_id": "op", "approval": digest(env)}
			var calls []string
			via := func(host, cmd string, body []byte, _ time.Duration, _ int) (int, []byte, error) {
				req, err := decode(body)
				if err != nil || validate(req, false) != nil {
					t.Fatal("invalid request", req, err)
				}
				verb := str(req["verb"])
				calls = append(calls, verb)
				if verb != "status" && !slices.Equal(nativeTreeIDs(req["record_ids"]), ids) {
					t.Fatalf("lost selection %v", req)
				}
				r := object{"approval": q["approval"], "request_sha256": digest(req), "native_locator": root, "scope": object{"record_ids": ids}}
				for k, v := range env {
					r[k] = v
				}
				switch test.name {
				case "shrink":
					r["native_ids"] = ids[:2]
					r["scope"] = object{"record_ids": ids[:2]}
				case "change root":
					r["native_locator"], r["record_id"] = ids[0], ids[0]
				case "downgrade":
					r["native_write_guard"] = remoteNativeGuard
				}
				goal := "ready"
				started := test.started || verb != "status"
				if started {
					goal = "complete"
				}
				batch := object{"child_operation_id": "op-1", "status": "pending"}
				if started {
					batch["status"] = "complete"
				}
				r["goal_status"] = goal
				result := object{"operation_id": "op", "plan_sha256": env["plan_sha256"], "goal_status": goal, "modified": started, "mutation_started": started, "batches": []object{batch}}
				r["result"] = result
				if verb == "verify" {
					switch test.name {
					case "verify lost":
						return 1, nil, errors.New("reply lost")
					case "verify missing batch":
						delete(result, "batches")
					}
				}
				data, err := canonical(r)
				return 0, data, err
			}
			reply, rc := nativeExchange(q, via)
			success := test.name == "send once" || test.name == "retry"
			if !slices.Equal(calls, test.verbs) || (rc == 0) != success {
				t.Fatal(calls, reply)
			}
			if test.started && !success {
				r := sessionMap(reply["result"])
				if reply["goal_status"] != "unknown" || r["modified"] != true || r["mutation_started"] != true || len(sessionItems(r, "batches")) != 1 {
					t.Fatal("lost original completion evidence", reply)
				}
			}
		})
	}
}
