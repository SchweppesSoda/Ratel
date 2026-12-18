package native

import (
	"errors"
	"os"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Without a plan path, adopt only a validated compact receipt whose sole verified
// action matches the deterministic legacy-index action of this physical home.
func aggregateBareReceipt(words []string, o options) (any, int, bool) {
	if len(words) != 2 || (words[0] != "agent" && words[0] != "operation") || (words[1] != "status" && words[1] != "verify") || val(o, "plan") != "" {
		return nil, 0, false
	}
	id := val(o, "operation_id")
	if !strings.HasPrefix(id, "purge-") {
		return nil, 0, false
	}
	root := val(o, "operation_home")
	if root == "" {
		root = val(o, "codex_home")
	}
	if root == "" {
		root = os.Getenv("CODEX_HOME")
	}
	if hostfs.Local(root) == "" {
		return nil, 0, false
	}
	physical, e := legacy.PhysicalPath(root)
	if e != nil {
		return nil, 0, false
	}
	for _, hint := range []string{val(o, "operation_home"), val(o, "codex_home")} {
		if hint != "" && legacy.PathSpelling(hint) != legacy.PathSpelling(physical) {
			return nil, 0, false
		}
	}
	j, e := legacy.LookupBatch(physical, id)
	if e != nil || j.Locked || j.Receipt == nil {
		return nil, 0, false
	}
	receipt := j.Receipt
	rows, ok := receipt["action_statuses"].([]any)
	if !ok || len(rows) != 1 {
		return nil, 0, false
	}
	action := aggObject(rows[0])
	aid := aggregateActionID("storage-" + sha([]byte(physical))[:16])
	if action["action_id"] != aid {
		return nil, 0, false
	}
	original := str(receipt["plan_sha256"])
	verb := words[1]
	unavailable := func(err error) (any, int, bool) {
		return doc{"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "command": words[0], "mode": "agent", "subcommand": verb, "operation_id": id, "plan_sha256": original, "receipt_sha256": receipt["receipt_sha256"], "goal_status": "unknown", "goal_satisfied": false, "phase": "recovery_required", "modified": receipt["modified"], "mutation_started": receipt["mutation_started"], "blockers": []doc{{"blocker_code": "legacy_index_verification_unavailable", "scope": "operation", "remediation": err.Error()}}}, 1, true
	}
	if e = nativeOptions(o, "operation_id operation_home verify_timeout"); e != nil {
		return unavailable(e)
	}
	if len(o["appdata"]) != 0 || len(o["platform"]) != 0 {
		return unavailable(errors.New("extra protection selectors do not identify the original receipt"))
	}
	projection := shallow(receipt)
	projection["command"], projection["subcommand"] = words[0], verb
	if verb == "status" {
		if receipt["goal_status"] == "complete" {
			return projection, 0, true
		}
		return projection, 1, true
	}
	witness, expected := str(receipt["legacy_index_evidence_sha256"]), str(receipt["legacy_index_expected_sha256"])
	if witness == "" || expected == "" || receipt["goal_status"] != "complete" || receipt["mutation_started"] != true || receipt["modified"] != true || action["status"] != "verified" {
		return unavailable(errors.New("the original receipt lacks the physical index end-state or native evidence needed for a fresh verification"))
	}
	e = legacy.WithApprovedReceipt(physical, id, original, receipt, func() error {
		_, err := aggregateVerify(physical, nil, doc{"action_id": aid, "impact": doc{"legacy_expected_sha256": expected}}, nil, nil, witness)
		return err
	})
	if e != nil {
		return unavailable(e)
	}
	projection["fresh_native_verification"] = true
	return projection, 0, true
}
