package records

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func historicalProvider(d doc) string {
	if d["schema_version"] == "larj.operation-plan.v1" && d["document_type"] == "operation_plan" && d["session_owner"] == nil {
		s := stringAt(asObject(d["scope"]), "client")
		if s == "pi" || s == "claude" {
			return s
		}
	}
	if d["schema_version"] != "larj.agent-plan.v1" || d["document_type"] != "agent_cleanup_plan" || d["mode"] != "agent" || d["operation"] != "purge" || d["session_owner"] != nil {
		return ""
	}
	t := asObject(d["target"])
	providers := stringValues(t["platforms"])
	if len(providers) != 1 || providers[0] != "pi" && providers[0] != "claude" {
		return ""
	}
	return providers[0]
}
func dropNull(v any) any {
	switch x := v.(type) {
	case doc:
		m := doc{}
		for k, v := range x {
			if v != nil {
				m[k] = dropNull(v)
			}
		}
		return m
	case []any:
		a := []any{}
		for _, v := range x {
			a = append(a, dropNull(v))
		}
		return a
	}
	return v
}

// Build a validation view of a Python parent, while dispatch always uses its
// original immutable v1 child projection. The operation hash is never re-sealed.
func historicalParentContext(p doc) (doc, doc, error) {
	fail := errors.New("the frozen parent has a non-native or mixed dependency")
	engine := historicalProvider(p)
	scope := asObject(p["scope"])
	related := asObject(p["related_stores"])
	magpie := asObject(related["magpie"])
	if engine == "" || p["goal_status"] != "ready" || len(objectValues(p["blockers"])) > 0 || len(related) != 1 || magpie["included"] != false || magpie["scope"] != "excluded" {
		return nil, nil, fail
	}
	for k := range scope {
		switch k {
		case "client", "record_ids", "projects", "engines", "all_projects":
		default:
			return nil, nil, fail
		}
	}
	engines := stringValues(scope["engines"])
	for _, v := range engines {
		if v != engine {
			return nil, nil, fail
		}
	}
	batches, storages, actions := objectValues(p["child_batches"]), objectValues(p["storages"]), objectValues(p["actions"])
	if len(batches) != 1 || len(storages) != 1 || len(actions) == 0 || len(actions) != len(stringValues(batches[0]["action_ids"])) || batches[0]["engine"] != engine || batches[0]["mutation_family"] != "delete_"+engine+"_session" || storages[0]["scan_status"] != "ok" || len(objectValues(storages[0]["errors"])) != 0 {
		return nil, nil, fail
	}
	child, e := legacy.ChildDocument(p, batches[0])
	if e != nil {
		return nil, nil, e
	}
	target := copyDoc(asObject(child["target"]))
	target["platforms"] = []string{engine}
	bindings := []doc{}
	for _, a := range actions {
		b := asObject(a["binding"])
		t := asObject(a["target"])
		if b == nil || b["action_id"] != a["action_id"] || b["kind"] != a["kind"] || t["storage_id"] != target["storage_id"] || t["storage_id"] != b["storage_id"] || t["thread_id"] != b["thread_id"] || b["snapshot_fingerprint"] != a["snapshot_fingerprint"] || hashJSON(a["impact"]) != hashJSON(b["impact"]) || a["available"] != true {
			return nil, nil, fail
		}
		bindings = append(bindings, b)
	}
	d := doc{"schema_version": "larj.agent-plan.v1", "document_type": "agent_cleanup_plan", "mode": "agent", "operation": "purge", "operation_id": child["operation_id"], "plan_sha256": child["plan_sha256"], "target": target, "scan_options": doc{"target_home": target["codex_home"], "platforms": target["platforms"]}, "scan": doc{"scan_complete": true}, "authorization": doc{"authorization_required": true, "mutation_kind": "delete_" + engine + "_session", "blockers": []any{}, "root_actions": bindings}}
	return child, d, nil
}
func onlySessionImpact(impact doc) error {
	for k, v := range impact {
		switch k {
		case "external_engine", "external_storage_root", "external_artifact_count", "external_artifact_paths", "external_action_payload", "affected_thread_ids", "frontend_references_preserved", "resource_path":
			continue
		}
		switch x := v.(type) {
		case []any:
			if len(x) == 0 {
				continue
			}
		case json.Number:
			if x == "0" {
				continue
			}
		case nil:
			continue
		}
		return fmt.Errorf("historical plan contains additional affected scope in %s", k)
	}
	return nil
}

// Legacy authorizations lack directory file IDs. Every frozen file must still
// match Python's full original payload and fingerprint to establish a new
// witnessed boundary, including an explicitly recorded frontend search root.
func historicalSession(d doc, verb string) (sessionOperation, error) {
	op := sessionOperation{document: d, child: d}
	engine := historicalProvider(d)
	if d["schema_version"] == "larj.operation-plan.v1" {
		op.top = true
		child, context, e := historicalParentContext(d)
		if e != nil {
			return op, e
		}
		op.child = child
		d = context
	}
	target := asObject(d["target"])
	owner := stringAt(target, "codex_home")
	id := stringAt(d, "operation_id")
	auth := asObject(d["authorization"])
	actions := objectValues(auth["root_actions"])
	original := asObject(d["scan_options"])
	bad := errors.New("historical native approval has an unqualified physical or frontend scope")
	if engine == "" || hostfs.Local(owner) == "" || target["storage_id"] != storageKey(owner) || len(actions) == 0 || auth["authorization_required"] != true || auth["mutation_kind"] != "delete_"+engine+"_session" || len(objectValues(auth["blockers"])) != 0 || original["target_home"] != owner || hashJSON(original["platforms"]) != hashJSON([]string{engine}) || asObject(d["scan"])["scan_complete"] != true {
		return op, bad
	}
	for k := range original {
		switch k {
		case "platforms", "target_home", "action_ids", "session_ids", "appdata":
			continue
		case "pi_agent_dir", "pi_session_dir":
			if engine == "pi" {
				continue
			}
		case "claude_config_dir":
			if engine == "claude" {
				continue
			}
		}
		return op, bad
	}
	qualified := doc(nil)
	ledger, e := legacy.LookupBatch(owner, id)
	if e == nil {
		if ledger.Plan != nil && ledger.Plan["plan_sha256"] != d["plan_sha256"] || ledger.Receipt != nil && ledger.Receipt["plan_sha256"] != d["plan_sha256"] {
			return op, errors.New("historical plan does not match the retained operation")
		}
		for _, ev := range ledger.Events {
			if ev["event"] == "session_scope_qualified" {
				if qualified != nil {
					return op, bad
				}
				qualified = asObject(ev["native_plan"])
			}
		}
	} else if !errors.Is(e, fs.ErrNotExist) {
		return op, e
	}
	ids := []string{}
	bindings := map[string]doc{}
	var store string
	for _, a := range actions {
		impact := asObject(a["impact"])
		payload := asObject(impact["external_action_payload"])
		aid := stringAt(a, "action_id")
		sid := stringAt(a, "thread_id")
		if aid == "" || sid == "" || bindings[aid] != nil || a["storage_id"] != target["storage_id"] || a["kind"] != "delete_"+engine+"_session" || impact["external_storage_root"] != owner || impact["external_engine"] != engine || impact["frontend_references_preserved"] != true || payload["session_id"] != sid || payload["action_id"] != aid || hashJSON(a["affected_thread_ids"]) != hashJSON([]string{sid}) || hashJSON(impact["affected_thread_ids"]) != hashJSON([]string{sid}) {
			return op, bad
		}
		if e := onlySessionImpact(impact); e != nil {
			return op, e
		}
		root := stringAt(payload, "config_dir")
		if engine == "pi" {
			if stringAt(payload, "pi_root") != norm(owner) {
				return op, bad
			}
			root = stringAt(payload, "session_root")
		}
		if hostfs.Local(root) == "" || store != "" && norm(store) != norm(root) || engine == "claude" && norm(root) != norm(owner) {
			return op, bad
		}
		store = root
		ids = append(ids, aid)
		bindings[aid] = a
	}
	if qualified == nil {
		appdata := stringAt(original, "appdata")
		o := options{"action_id": ids}
		if appdata != "" {
			if hostfs.Local(appdata) == "" {
				return op, bad
			}
			o["appdata"] = []string{appdata}
		} else {
			// The original CLI used the execution host's independently
			// discovered default roots. Qualify that route as well as every
			// frozen file before acquiring a new physical witness.
			home, e := os.UserHomeDir()
			if e != nil {
				return op, e
			}
			if engine == "pi" {
				a, r, e := piRoots(nil, home)
				if e != nil || norm(canonical(a)) != norm(owner) || norm(canonical(r)) != norm(store) {
					return op, errors.New("the historical Pi route is not the independently resolved active owner")
				}
			} else {
				current, e := pathFor(first(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), home)
				if e != nil || norm(canonical(current)) != norm(owner) {
					return op, errors.New("the historical Claude route is not the independently resolved active owner")
				}
			}
		}
		if engine == "pi" {
			o["pi_agent_dir"] = []string{owner}
			o["pi_session_dir"] = []string{store}
		} else {
			o["claude_config_dir"] = []string{owner}
		}
		for _, k := range []string{"pi_agent_dir", "pi_session_dir", "claude_config_dir"} {
			if raw := stringAt(original, k); raw != "" && (hostfs.Local(raw) == "" || norm(canonical(raw)) != norm(canonical(arg(o, k)))) {
				return op, bad
			}
		}
		live, e := previewFor(engine, o)
		if e != nil {
			return op, e
		}
		s, e := scopeFor(live, o)
		if e != nil {
			return op, e
		}
		qualified, e = directDocument(s, live, id)
		if e != nil {
			return op, e
		}
	}
	normalized, e := json.Marshal(qualified)
	if e != nil {
		return op, e
	}
	val, e := hostfs.DecodeJSON(normalized)
	if e != nil {
		return op, e
	}
	q, e := frozenSession(asObject(val))
	if e != nil {
		return op, e
	}
	if q.scope.engine != engine || norm(q.scope.owner) != norm(owner) || norm(q.scope.root) != norm(store) || len(q.selected.actions) != len(actions) || stringAt(original, "appdata") != "" && norm(q.scope.appdata) != norm(stringAt(original, "appdata")) {
		return op, bad
	}
	for _, a := range q.selected.actions {
		binding := bindings[stringAt(a.approval, "action_id")]
		impact := asObject(binding["impact"])
		var expected any = a.approval
		if op.top {
			expected = dropNull(a.approval)
		}
		if binding == nil || hashJSON(impact["external_action_payload"]) != hashJSON(expected) || binding["snapshot_fingerprint"] != a.display["snapshot_fingerprint"] {
			return op, errors.New("a historical file identity or original approval changed")
		}
		nodes, e := plainNodes(q.scope, a)
		if e != nil {
			return op, e
		}
		paths := []string{}
		for _, n := range nodes {
			paths = append(paths, norm(n.path))
		}
		if hashJSON(paths) != hashJSON(impact["external_artifact_paths"]) {
			return op, bad
		}
	}
	if verb == "apply" && ledger.Receipt == nil {
		if e = q.scope.check(); e != nil {
			return op, e
		}
		if e = legacy.BindSessionEvidence(owner, op.child, qualified); e != nil {
			return op, e
		}
	}
	op.scope, op.selected = q.scope, q.selected
	return op, nil
}
func historicLedgerView(command, verb, path string, d doc, why error) (any, int, bool) {
	actual := d
	if d["schema_version"] == "larj.operation-plan.v1" {
		child, _, e := historicalParentContext(d)
		if e != nil {
			return nativeError(command, verb, stringAt(d, "operation_id"), why)
		}
		actual = child
	}
	target := asObject(actual["target"])
	root := stringAt(target, "codex_home")
	id := stringAt(actual, "operation_id")
	view := doc{"operation_id": id, "goal_status": "unknown", "modified": false, "mutation_started": false, "blockers": []doc{{"blocker_code": "historical_native_evidence_unavailable", "message": why.Error(), "scope": "operation"}}}
	j, e := legacy.LookupBatch(root, id)
	if e == nil {
		diag := j.Plan
		if diag == nil {
			diag = j.Receipt
		}
		if diag["plan_sha256"] == actual["plan_sha256"] {
			goal, modified, started := stateEvidence(j)
			// A Python parent can close its child with state + batch_finished
			// only. Keep that historical result separate from a fresh check
			// of the original directories, which may still be impossible.
			if historicalProvider(d) == "pi" && !j.Locked && goal == "unknown" && j.Result == nil && j.Receipt == nil &&
				j.State["phase"] == "finished" && j.State["goal_status"] == "complete" && j.State["goal_satisfied"] == true &&
				modified && started && len(j.Events) > 0 {
				last := j.Events[len(j.Events)-1]
				if last["event"] == "batch_finished" && last["goal_status"] == "complete" {
					goal = "complete"
				}
			}
			if historicalProvider(d) == "pi" && goal == "complete" && modified && started {
				view["retained_goal_status"] = goal
			}
			view["modified"] = modified
			view["mutation_started"] = started
			if verb == "status" {
				view["goal_status"] = goal
				view["retained_status"] = true
			}
		}
	} else if errors.Is(e, fs.ErrNotExist) && verb == "status" {
		view["goal_status"] = "ready"
	} else {
		modified, started, _ := legacy.InterruptedFacts(root, id, stringAt(actual, "plan_sha256"))
		view["modified"] = modified
		view["mutation_started"] = started
	}
	out := operationView(command, verb, path, d, view)
	if batches := objectValues(out["batches"]); len(batches) == 1 && view["retained_goal_status"] == "complete" {
		batches[0]["retained_goal_status"] = "complete"
	}
	return out, sessionExit(stringAt(view, "goal_status")), true
}
