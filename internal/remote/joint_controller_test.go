package remote

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"
)

func jointFixture() (object, object) {
	id := "joint-paseo-012345678901234567890123"
	owner := object{"client": "paseo", "root": "D:/test/profile", "store_id": strings.Repeat("f", 64)}
	env := object{"protocol": protocol, "offline_joint": jointGuard, "owner": owner, "operation_id": id,
		"destination": "peer", "execution_host": "worker", "plan_sha256": strings.Repeat("a", 64),
		"record_id": "selected", "native_ids": []any{"native-id"}, "native_root": "D:/test/provider",
		"scope":    object{"client": "paseo", "record_ids": []any{"selected"}, "native_ids": []any{"native-id"}, "engines": []any{"codex"}},
		"bindings": "D:/test/bindings.json", "codex_runtime": object{"path": "D:/test/codex.exe", "sha256": strings.Repeat("b", 64)}}
	q := pairedRequest(env, "apply")
	q["clients_closed"] = true
	env["approval"] = digest(env)
	env["goal_status"] = "ready"
	env["result"] = object{"operation_id": id, "plan_sha256": env["plan_sha256"], "goal_status": "ready", "modified": false,
		"mutation_started": false, "scope": env["scope"], "batches": []any{object{"child_operation_id": id + "-1", "status": "pending"}, object{"child_operation_id": id + "-2", "status": "pending"}}}
	return q, env
}

func TestJointDispatchOnlyFromMatchingOriginalReady(t *testing.T) {
	for _, scenario := range []string{"lost", "mixed", "wrong-child", "wrong-owner", "wrong-scope", "missing-pin", "unknown", "old", "started-child", "modified-child"} {
		t.Run(scenario, func(t *testing.T) {
			q, status := jointFixture()
			fact := sessionMap(status["result"])
			first := sessionMap(sessionItems(fact, "batches")[0])
			switch scenario {
			case "mixed":
				status["goal_status"], fact["goal_status"] = "unknown", "unknown"
				fact["modified"], fact["mutation_started"] = true, true
				first["status"], first["modified"], first["mutation_started"] = "complete", true, true
			case "unknown":
				status["goal_status"], fact["goal_status"] = "unknown", "unknown"
			case "started-child":
				first["mutation_started"] = true
			case "modified-child":
				first["modified"] = true
			case "wrong-child":
				first["child_operation_id"] = "another-1"
			case "wrong-owner":
				sessionMap(status["owner"])["store_id"] = strings.Repeat("c", 64)
			case "wrong-scope":
				fact["scope"] = object{"client": "paseo"}
			case "missing-pin":
				delete(status, "approval")
			case "old":
				delete(status, "offline_joint")
			}
			var frames []string
			via := func(host, cmd string, body []byte, _ time.Duration, _ int) (int, []byte, error) {
				req, e := decode(body)
				if e != nil {
					t.Fatal(e)
				}
				frames = append(frames, str(req["verb"]))
				if req["verb"] != "status" {
					return 1, nil, errors.New("disconnect")
				}
				response := maps.Clone(status)
				response["request_sha256"] = digest(req)
				raw, _ := canonical(response)
				return 0, raw, nil
			}
			result, rc := jointExchange(q, via, "")
			want := "status"
			switch scenario {
			case "lost":
				want = "status apply"
				if result["goal_status"] != "unknown" {
					t.Fatal(result)
				}
			case "mixed", "unknown":
				want = "status verify"
				if digest(result["result"]) != digest(fact) {
					t.Fatal("lost durable facts")
				}
			}
			if rc == 0 || strings.Join(frames, " ") != want {
				t.Fatal(rc, frames, result)
			}
		})
	}
}

func TestJointBatchHistoryAfterProductReopen(t *testing.T) {
	batch := func(status string, previous bool) object {
		return object{"batches": []any{object{"child_operation_id": "same-child", "status": status, "previously_completed": previous}}}
	}
	complete := batch("complete", false)
	reopened := batch("unknown", true)
	if historyRegression(complete, reopened) != "" || historyRegression(reopened, reopened) != "" {
		t.Fatal("a fresh unknown can carry the original completion")
	}
	if historyRegression(reopened, batch("unknown", false)) == "" {
		t.Fatal("historical child completion was lost")
	}
}

func TestJointHandshakeRefusesOldWorker(t *testing.T) {
	q, _ := jointFixture()
	for _, key := range []string{"clients_closed", "operation_id", "approval"} {
		delete(q, key)
	}
	q["verb"], q["frontend_only"], q["record_id"] = "plan", false, "selected"
	q["bindings"], q["codex_bin"] = "D:/test/bindings.json", "D:/test/codex.exe"
	calls := 0
	_, rc := jointExchange(q, func(host, cmd string, raw []byte, _ time.Duration, _ int) (int, []byte, error) {
		calls++
		req, _ := decode(raw)
		if req["verb"] != "doctor" {
			t.Fatal(req)
		}
		result := object{"protocol": protocol, "diagnostic": diagnostic, "owner": object{"client": "paseo", "root": q["root"], "store_id": q["owner"]},
			"execution_host": "old", "manager_version": "0.4.0", "request_sha256": digest(req), "destination": host, "goal_status": "complete"}
		body, _ := canonical(result)
		return 0, body, nil
	}, "")
	if calls != 1 || rc == 0 {
		t.Fatal(calls, rc)
	}
}
