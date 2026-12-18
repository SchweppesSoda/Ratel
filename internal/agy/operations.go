package agy

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const mutationFamily = "delete_antigravity_cli_sessions"

func arg(o map[string][]string, name string) string {
	vs := o[name]
	if len(vs) == 0 {
		return ""
	}
	return vs[len(vs)-1]
}
func opResult(data object, code int) (any, int, bool) {
	data["schema_version"] = "larj.operation-result.v1"
	data["document_type"] = "operation_result"
	return data, code, true
}
func opFailure(id string, e error) (any, int, bool) {
	cause := e.Error()
	if !strings.HasPrefix(cause, "antigravity_cli_") {
		cause = "antigravity_cli_plan_evidence_unavailable"
	}
	var identifier any
	if id != "" {
		identifier = id
	}
	return opResult(object{"goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false, "operation_id": identifier, "blockers": []object{{"blocker_code": cause}}, "counts": object{}}, 3)
}
func newPlan(o map[string][]string) (any, int, bool) {
	fail := func(e error) (any, int, bool) { return opFailure("", e) }
	for _, k := range []string{"project", "all_projects", "paseo_only", "t3code_only", "cindy_controller_only", "orca_controller_only", "herdr_root", "orca_root", "workbuddy_root", "qwenwork_root", "include_subagents", "automation_keep", "cindy_remote_plan", "orca_remote_plan"} {
		if len(o[k]) > 0 {
			return fail(failure("exact_session_scope_required"))
		}
	}
	for _, engine := range o["engine"] {
		if engine != "antigravity" {
			return fail(failure("exact_session_scope_required"))
		}
	}
	ids := []string{}
	for _, s := range o["record_id"] {
		if !validID.MatchString(s) {
			return fail(failure("session_id_invalid"))
		}
		if !containsID(ids, s) {
			ids = append(ids, s)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return fail(failure("exact_session_scope_required"))
	}
	root := arg(o, "antigravity_root")
	if root == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return fail(e)
		}
		root = join(home, ".gemini", "antigravity-cli")
	}
	if hostfs.Local(root) == "" || hostfs.NewProbe().Inspect(root, "Antigravity", "dir").Status != "present" {
		return fail(failure("root_invalid"))
	}
	root = filepath.Clean(root)
	runtime := arg(o, "antigravity_bin")
	if runtime == "" {
		return fail(failure("explicit_runtime_required"))
	}
	if hostfs.Local(runtime) == "" {
		return fail(failure("runtime_binding_unqualified"))
	}
	for _, k := range []string{"operation_home", "codex_home"} {
		if p := arg(o, k); p != "" && legacy.PathSpelling(p) != legacy.PathSpelling(root) {
			return fail(failure("journal_requires_native_root"))
		}
	}
	guards, e := guardSources(o)
	if e != nil {
		return fail(e)
	}
	evidence, e := fileEvidence(root, runtime, ids)
	if e != nil {
		return fail(e)
	}
	// Sources qualified in sequence must still describe the same instant before
	// publishing an approval. Changes to a retained trajectory are included.
	again, e := fileEvidence(root, runtime, ids)
	if e != nil || !equal(again, evidence) {
		return fail(failure("profile_changed_before_mutation"))
	}
	other, e := guardSources(o)
	if e != nil || !equal(other, guards) {
		return fail(failure("guard_source_changed"))
	}
	id := arg(o, "operation_id")
	if id == "" {
		var token [16]byte
		if _, e = rand.Read(token[:]); e != nil {
			return fail(e)
		}
		token[6] = 0x40 | (token[6] & 15)
		token[8] = 0x80 | (token[8] & 63)
		id = fmt.Sprintf("antigravity-%x", token)
	}
	internal, e := legacy.BatchPlanLocation(root, id)
	if e != nil {
		return fail(e)
	}
	path := arg(o, "out")
	if path == "" {
		path = internal
	} else {
		path, e = filepath.Abs(path)
		if e != nil || hostfs.Local(path) == "" {
			return fail(failure("plan_path_invalid"))
		}
		if rel, err := filepath.Rel(root, path); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return fail(failure("plan_path_overlaps_native_scope"))
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return fail(failure("plan_path_exists"))
		}
	}
	scope := object{"client": "antigravity", "record_ids": ids, "projects": []string{}, "all_projects": false, "engines": []string{"antigravity"}}
	action := object{"kind": mutationFamily, "action_id": mutationFamily + ":" + id, "thread_id": ids[0], "affected_thread_ids": evidence["ids"]}
	plan := object{"schema_version": "larj.child-operation-plan.v1", "document_type": "operation_plan", "writer": "antigravity-cli", "operation_id": id, "scope": scope, "mutation_family": mutationFamily, "target": object{"codex_home": root}, "actions": []object{action}, "authorization": object{"blockers": []any{}}, "antigravity_cli_evidence": evidence, "guard_sources": guards, "plan_path": path}
	plan["plan_sha256"], e = legacy.PlanHash(plan)
	if e != nil {
		return fail(e)
	}
	if path != internal {
		if e = legacy.SavePlan(path, plan); e != nil {
			return fail(e)
		}
	}
	if e = legacy.AcceptBatch(root, plan); e != nil {
		return fail(e)
	}
	return opResult(object{"goal_status": "ready", "goal_satisfied": false, "modified": false, "mutation_started": false, "operation_id": id, "plan_sha256": plan["plan_sha256"], "plan_path": path, "scope": scope, "selected_ids": evidence["ids"], "actions": plan["actions"], "blockers": []any{}, "counts": object{"selected_session_count": len(evidence["ids"].([]string))}, "verification_scope": "qualified_local_cli_store_and_known_frontend_references"}, 0)
}

// Operation recognizes authenticated standalone native AGY planning at the
// normal user entry. A prepared plan is not proof of a completed deletion.
func Operation(words []string, o map[string][]string) (any, int, bool) {
	if len(words) > 0 && words[0] == "delete" && arg(o, "delete_action") == "plan" && arg(o, "client") == "antigravity" {
		return newPlan(o)
	}
	if len(words) == 0 {
		return nil, 0, false
	}
	verb := ""
	if words[0] == "delete" && arg(o, "delete_action") == "apply" {
		verb = "apply"
	}
	if len(words) == 2 && words[0] == "operation" && (words[1] == "status" || words[1] == "verify") {
		verb = words[1]
	}
	if verb != "" {
		p, e := acceptedPlan(o)
		if e == nil && p["writer"] == "antigravity-cli" && obj(p["scope"])["client"] == "antigravity" {
			if _, joint := p["joint_frontend"]; joint {
				return opFailure(arg(o, "operation_id"), failure("joint_parent_required"))
			}
			return dispatch(words[0], verb, p, o)
		}
		if e != nil && words[0] == "operation" && arg(o, "plan") == "" {
			return receiptByID(verb, o)
		}
	}
	return nil, 0, false
}
