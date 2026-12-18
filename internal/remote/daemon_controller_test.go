package remote

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDaemonControllerUsesOriginalStatus(t *testing.T) {
	hash := strings.Repeat("1", 64)
	owner := object{"client": "paseo", "store_id": hash, "root": "/profile"}
	for _, tc := range []struct {
		name, verb, scope string
		previous, foreign bool
		want              []string
	}{
		{"online", "apply", "paseo_daemon_delete", false, false, []string{"status"}},
		{"joint history", "verify", "bound_frontend_and_native", true, false, []string{"status"}},
		{"foreign history", "apply", "bound_frontend_and_native", true, true, []string{"status"}},
		{"provider", "apply", "bound_provider_only", false, false, []string{"status", "apply"}},
		{"provider retry", "apply", "bound_provider_only", true, false, []string{"status", "verify"}},
		{"lost verification", "apply", "bound_provider_only", true, false, []string{"status", "verify"}},
		{"missing batch", "verify", "bound_provider_only", true, false, []string{"status", "verify"}},
		{"different provider", "apply", "bound_provider_only", false, false, []string{"status", "apply"}},
		{"completed child in ready parent", "apply", "bound_provider_only", false, false, []string{"status"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := map[string][]string{"client": {"paseo"}, "root": {"/profile"}, "ssh_host": {"test-alias"},
				"owner": {hash}, "operation_id": {"original-id"}, "approval": {hash}, "clients_closed": {"true"}}
			verbs := []string{}
			via := func(host, cmd string, body []byte, _ time.Duration, _ int) (int, []byte, error) {
				q, err := decode(body)
				if err != nil || cmd != "ratel remote-worker" || host != "test-alias" || q["approval"] != hash {
					t.Fatal("wrong binding", q, err)
				}
				verbs = append(verbs, str(q["verb"]))
				status := "ready"
				rc := 0
				if tc.previous {
					status, rc = "unknown", 1
				}
				if q["verb"] != "status" {
					status, rc = "complete", 0
					if tc.name == "lost verification" {
						return 1, nil, io.ErrUnexpectedEOF
					}
				}
				started := tc.previous || status == "complete"
				batch := object{"status": "pending", "child_operation_id": "original-id-1"}
				if started || tc.name == "completed child in ready parent" {
					batch["status"] = "complete"
				}
				fact := object{"operation_id": "original-id", "plan_sha256": hash, "goal_status": status,
					"mutation_started": started, "modified": started, "batches": []object{batch}}
				reply := object{"protocol": protocol, "destination": host, "owner": owner, "operation_id": q["operation_id"],
					"approval": hash, "plan_sha256": hash, "goal_status": status, "result": fact, "request_sha256": digest(q), "completion_scope": tc.scope}
				if tc.foreign {
					reply["approval"] = strings.Repeat("2", 64)
				}
				if tc.scope == "bound_provider_only" {
					reply["daemon_record_action"], reply["daemon_record_id"] = "none", "frontend-id"
					reply["provider_owner"] = object{"root": "/provider", "client": "pi", "store_id": hash}
					reply["scope"] = object{"client": "pi", "record_ids": []string{"native-id"}}
					reply["native_ids"], reply["record_id"] = []string{"native-id"}, "native-id"
				}
				if q["verb"] != "status" {
					switch tc.name {
					case "different provider":
						sessionMap(reply["provider_owner"])["store_id"] = strings.Repeat("3", 64)
					case "missing batch":
						delete(fact, "batches")
					}
				}
				b, err := canonical(reply)
				return rc, b, err
			}
			reply, rc := run([]string{"remote", tc.verb}, opts, via, io.Discard)
			if !slices.Equal(verbs, tc.want) {
				t.Fatal(verbs, reply)
			}
			fact := sessionMap(reply["result"])
			switch tc.name {
			case "provider", "provider retry":
				if rc != 0 || reply["goal_status"] != "complete" {
					t.Fatal("valid completion lost", reply)
				}
			case "lost verification", "missing batch", "different provider":
				if rc == 0 || reply["goal_status"] != "unknown" || (tc.name == "different provider" && has(reply, "mutation_request_dispatched")) {
					t.Fatal("unverified completion or dispatch", reply)
				}
			}
			if tc.foreign && fact != nil {
				t.Fatal("accepted evidence from a different approval")
			}
			if tc.previous && !tc.foreign && (fact["modified"] != true || fact["mutation_started"] != true || len(sessionItems(fact, "batches")) != 1) {
				t.Fatal("lost previous mutation facts", reply)
			}
			if len(verbs) == 1 && reply["mutation_request_dispatched"] != false {
				t.Fatal("dispatch not excluded", reply)
			}
		})
	}
}
