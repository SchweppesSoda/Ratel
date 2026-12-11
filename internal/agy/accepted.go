package agy

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type approved struct {
	plan, evidence                            object
	root, runtime, id, hash, action, recovery string
	requested, ids                            []string
}

func obj(v any) object { o, _ := v.(map[string]any); return o }
func objectsIn(v any) ([]object, bool) {
	if a, ok := v.([]object); ok {
		return a, true
	}
	vs, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]object, 0, len(vs))
	for _, item := range vs {
		m := obj(item)
		if m == nil {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}
func texts(v any) ([]string, bool) {
	if a, ok := v.([]string); ok {
		return a, true
	}
	vs, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(vs))
	for _, item := range vs {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}
func relative(s string) bool {
	return s != "" && s != "." && fs.ValidPath(s) && !strings.ContainsAny(s, ":\\") && filepath.IsLocal(filepath.FromSlash(s))
}
func usefulIDs(v any) ([]string, bool) {
	ids, ok := texts(v)
	if !ok || len(ids) == 0 || len(ids) > rowLimit || !slices.IsSorted(ids) {
		return nil, false
	}
	for i, id := range ids {
		if !validID.MatchString(id) || i > 0 && id == ids[i-1] {
			return nil, false
		}
	}
	return ids, true
}
func bindApproved(p object) (approved, error) {
	a := approved{plan: p, evidence: obj(p["antigravity_cli_evidence"]), id: asText(p["operation_id"]), hash: asText(p["plan_sha256"])}
	a.root = asText(obj(p["target"])["codex_home"])
	a.action = mutationFamily + ":" + a.id
	if a.evidence == nil || a.id == "" || a.root == "" || hostfs.Local(a.root) == "" || a.root != asText(a.evidence["root"]) || p["schema_version"] != "larj.child-operation-plan.v1" || p["document_type"] != "operation_plan" || p["writer"] != "antigravity-cli" || p["mutation_family"] != mutationFamily {
		return a, failure("plan_invalid")
	}
	var ok bool
	a.requested, ok = usefulIDs(a.evidence["requested_ids"])
	if !ok {
		return a, failure("scope_invalid")
	}
	a.ids, ok = usefulIDs(a.evidence["ids"])
	if !ok {
		return a, failure("scope_invalid")
	}
	for _, id := range a.requested {
		if !slices.Contains(a.ids, id) {
			return a, failure("scope_invalid")
		}
	}
	scope := object{"client": "antigravity", "record_ids": a.requested, "projects": []string{}, "all_projects": false, "engines": []string{"antigravity"}}
	action := object{"kind": mutationFamily, "action_id": a.action, "thread_id": a.requested[0], "affected_thread_ids": a.ids}
	if !equal(p["scope"], scope) || !equal(p["actions"], []object{action}) || !equal(p["authorization"], object{"blockers": []any{}}) || !equal(p["target"], object{"codex_home": a.root}) || p["cindy_sessions"] != nil {
		return a, failure("scope_changed")
	}
	runtime := obj(a.evidence["runtime"])
	parent := asText(runtime["root"])
	name := asText(obj(runtime["file"])["path"])
	if hostfs.Local(parent) == "" || !relative(name) || filepath.Base(name) != name {
		return a, failure("runtime_binding_unqualified")
	}
	a.runtime = join(parent, name)
	loc, e := legacy.BatchPlanLocation(a.root, a.id)
	if e != nil {
		return a, e
	}
	a.recovery = join(filepath.Dir(loc), "native-recovery")
	return a, nil
}
func (a approved) options(o map[string][]string, verb string) error {
	always := strings.Fields("operation_id plan client record_id engine operation_home codex_home antigravity_root antigravity_bin t3code_root paseo_root json delete_action verify_timeout")
	if verb == "apply" {
		always = append(always, "authorized_plan_sha256", "clients_closed")
	}
	for k, v := range o {
		if len(v) > 0 && !slices.Contains(always, k) {
			return failure("guard_scope_changed")
		}
	}
	if arg(o, "operation_id") != a.id {
		return failure("operation_id_mismatch")
	}
	for _, part := range []struct{ key, value string }{{"operation_home", a.root}, {"codex_home", a.root}, {"antigravity_root", a.root}, {"antigravity_bin", a.runtime}} {
		if v := arg(o, part.key); v != "" && legacy.PathSpelling(v) != legacy.PathSpelling(part.value) {
			return failure("journal_binding_changed")
		}
	}
	if c := arg(o, "client"); c != "" && c != "antigravity" {
		return failure("scope_changed")
	}
	for _, set := range []struct {
		key  string
		want []string
	}{{"engine", []string{"antigravity"}}, {"record_id", a.requested}} {
		if len(o[set.key]) > 0 {
			given := slices.Clone(o[set.key])
			slices.Sort(given)
			if !slices.Equal(slices.Compact(given), set.want) {
				return failure("scope_changed")
			}
		}
	}
	return nil
}
func acceptedPlan(o map[string][]string) (object, error) {
	if path := arg(o, "plan"); path != "" {
		return legacy.ReadPlan(path)
	}
	for _, k := range []string{"operation_home", "codex_home", "antigravity_root"} {
		if root := arg(o, k); root != "" {
			p, e := legacy.BatchPlanLocation(root, arg(o, "operation_id"))
			if e != nil {
				return nil, e
			}
			return legacy.ReadPlan(p)
		}
	}
	return nil, fs.ErrNotExist
}
func (a approved) guards(o map[string][]string) error {
	options := make(map[string][]string, len(o)+2)
	for k, v := range o {
		options[k] = slices.Clone(v)
	}
	if joint := obj(a.plan["joint_frontend"]); joint != nil {
		now, err := discoverSources(nil, asText(joint["client"]), asText(joint["profile"]))
		if err != nil || !equal(now, a.plan["guard_sources"]) {
			return failure("guard_source_changed")
		}
		return nil
	}
	original, ok := objectsIn(a.plan["guard_sources"])
	if !ok {
		return failure("guard_source_changed")
	}
	for _, g := range original {
		c := asText(g["client"])
		root := asText(g["root"])
		if c != "t3code" && c != "paseo" || g["absent"] != true || hostfs.Local(root) == "" {
			return failure("guard_source_changed")
		}
		options[c+"_root"] = append(options[c+"_root"], root)
	}
	current, e := guardSources(options)
	if e != nil {
		return e
	}
	if !equal(current, a.plan["guard_sources"]) {
		return failure("guard_source_changed")
	}
	return nil
}
func agFacts(j legacy.BatchJournal) (bool, bool) {
	var modified, started bool
	for _, r := range []object{j.State, j.Result, j.Receipt} {
		modified = modified || r["modified"] == true
		started = started || r["mutation_started"] == true || r["mutation_attempted"] == true
	}
	for _, ev := range j.Events {
		started = started || ev["event"] == "mutation_started"
		if ev["event"] == "mutation_observed" && ev["modified"] == true {
			modified, started = true, true
		}
	}
	return modified, started
}
func (a approved) details() object {
	return object{"scope": a.plan["scope"], "counts": object{"selected_session_count": len(a.ids)}, "verification_scope": "qualified_local_cli_store_and_known_frontend_references"}
}
func (a approved) view(verb, goal, why string, modified, started bool) object {
	d := a.details()
	d["operation_id"], d["plan_sha256"] = a.id, a.hash
	d["modified"], d["mutation_started"] = modified, started
	d["goal_status"], d["goal_satisfied"] = goal, goal == "complete"
	d["phase"] = "blocked"
	if goal == "complete" {
		d["phase"] = "finished"
	} else if started {
		d["phase"] = "recovery_required"
	}
	verified := []string{}
	if goal == "complete" {
		verified = []string{a.action}
	}
	d["verification"] = object{"all_satisfied": goal == "complete", "verified_action_ids": verified}
	d["final_scope_verification"] = object{"all_satisfied": goal == "complete"}
	d["blockers"] = []object{}
	if why != "" {
		d["blockers"] = []object{{"blocker_code": why}}
	}
	return d
}
func publicOp(command, verb string, d object) (any, int, bool) {
	out := object{}
	for k, v := range d {
		if k != "mode" {
			out[k] = v
		}
	}
	out["command"], out["subcommand"] = command, verb
	if final := obj(out["final_scope_verification"]); final != nil {
		out["final_scope_verification"] = object{"all_satisfied": final["all_satisfied"]}
	}
	code := 1
	switch out["goal_status"] {
	case "complete", "ready":
		code = 0
	case "blocked":
		code = 3
	}
	return opResult(out, code)
}
func reason(e error) string {
	if e != nil && strings.HasPrefix(e.Error(), "antigravity_cli_") {
		return e.Error()
	}
	return "antigravity_cli_native_evidence_unavailable"
}
func (a approved) batch(problem error, started bool) legacy.BatchResult {
	r := legacy.BatchResult{Goal: "complete", Details: a.details()}
	if problem != nil {
		r.Goal = "blocked"
		if started {
			r.Goal = "unknown"
		}
		r.Blockers = []object{{"blocker_code": reason(problem)}}
		return r
	}
	r.ScanComplete = true
	r.Verified = []string{a.action}
	return r
}
