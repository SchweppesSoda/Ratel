package records

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func asObject(v any) doc              { d, _ := v.(doc); return d }
func explicitIDs(v []string) []string { return append([]string{}, v...) }
func selectionScope(engine string, o options) doc {
	return doc{"client": engine, "projects": explicitIDs(o["project"]), "engines": explicitIDs(o["engine"]), "record_ids": explicitIDs(o["record_id"]), "all_projects": arg(o, "all_projects") == "true"}
}
func scopeOptions(scope doc) options {
	o := options{"project": stringValues(scope["projects"]), "engine": stringValues(scope["engines"]), "record_id": stringValues(scope["record_ids"])}
	if scope["all_projects"] == true {
		o["all_projects"] = []string{"true"}
	}
	return o
}
func catalogFor(engine string, o options) ([]doc, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	if e = providerGuard(o, home); e != nil {
		return nil, e
	}
	var rows, fail []doc
	if engine == "pi" {
		rows, fail = piCatalog(o, home)
	} else if engine == "claude" {
		rows, fail = claudeCatalog(o, home)
	} else {
		return nil, errors.New("unknown native provider")
	}
	if len(fail) > 0 {
		return nil, fmt.Errorf("native inventory is incomplete: %s", stringAt(fail[0], "message"))
	}
	return rows, nil
}
func selectedClient(engine string, o options) (nativePlan, []clientRow, error) {
	for _, v := range o["engine"] {
		if v != engine {
			return nativePlan{}, nil, errors.New("the requested engine is outside the native provider scope")
		}
	}
	if len(o["record_id"])+len(o["project"]) == 0 && arg(o, "all_projects") != "true" {
		return nativePlan{}, nil, errors.New("an explicit project or record selection is required")
	}
	rows, e := catalogFor(engine, o)
	if e != nil {
		return nativePlan{}, nil, e
	}
	items := []clientRow{}
	for _, r := range rows {
		items = append(items, nativeTarget(engine, r))
	}
	picks, e := clientSelection(items, o)
	if e != nil {
		return nativePlan{}, nil, e
	}
	next := options{}
	for k, vs := range o {
		next[k] = vs
	}
	for _, r := range picks {
		if r.target["cleanup_eligible"] != true {
			return nativePlan{}, nil, errors.New("a selected session is unavailable for standalone deletion")
		}
		next["action_id"] = append(next["action_id"], stringAt(r.source, "action_id"))
	}
	p, e := previewFor(engine, next)
	return p, picks, e
}
func operationName(engine string) (string, error) {
	var suffix [8]byte
	if _, e := rand.Read(suffix[:]); e != nil {
		return "", e
	}
	return engine + "-" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(suffix[:]), nil
}
func idList(p nativePlan) []string {
	out := []string{}
	for _, a := range p.actions {
		out = append(out, stringAt(a.approval, "action_id"))
	}
	return out
}
func storageDescription(s nativeScope) doc {
	label := "Pi Agent data directory"
	if s.engine == "claude" {
		label = "Claude Code config directory"
	}
	return doc{"storage_id": storageKey(s.owner), "path": s.owner, "label": label, "scan_status": "ok", "errors": []string{}}
}
func createSessionPlan(command, engine string, o options) (doc, doc, error) {
	top := command == "delete"
	permitted := "platform action_id session_id operation out" + nativeRootOptions(engine)
	if top {
		permitted = "delete_action client record_id project all_projects engine operation_id out clients_closed" + nativeRootOptions(engine)
	}
	if e := acceptedOptions(o, permitted); e != nil {
		return nil, nil, e
	}
	if !nativeDisposal {
		return nil, nil, errors.New("an identity-pinned native executor is unavailable on this platform")
	}
	var p nativePlan
	var picks []clientRow
	var e error
	if top {
		p, picks, e = selectedClient(engine, o)
	} else {
		p, e = previewFor(engine, o)
	}
	missing, unmatched := e.(missingRecord)
	if e != nil && !(top && unmatched) {
		return nil, nil, e
	}
	id := arg(o, "operation_id")
	if id == "" {
		prefix := engine
		if !top {
			prefix = "purge"
		}
		id, e = operationName(prefix)
		if e != nil {
			return nil, nil, e
		}
	}
	file, e := legacy.PlanLocation(id, arg(o, "out"))
	if e != nil {
		return nil, nil, e
	}
	if unmatched {
		// A successful inventory with an unmatched selector is a reviewable
		// refusal. Never build a child from the other selectors in the request.
		block := doc{"blocker_code": "record_not_found", "scope": "selection", "severity": "error", "retryable": true, "message": missing.Error()}
		d := doc{
			"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan",
			"operation_id": id, "plan_path": file, "scope": selectionScope(engine, o),
			"goal_status": "blocked", "blockers": []doc{block},
			"storages": []doc{}, "actions": []doc{}, "child_batches": []doc{},
			"counts": doc{"action_count": 0, "batch_count": 0, "blocked_count": 1},
		}
		return saveSessionPlan(d, file, engine, top)
	}
	s, e := scopeFor(p, o)
	if e != nil {
		return nil, nil, e
	}
	d, e := directDocument(s, p, id)
	if e != nil {
		return nil, nil, e
	}
	ids := idList(p)
	if top {
		actions, e := frozenBindings(s, p)
		if e != nil {
			return nil, nil, e
		}
		for i, a := range actions {
			// Do not retain a reference to the outer action inside its binding.
			binding := copyDoc(a)
			a["binding"] = binding
			a["available"] = true
			a["risk"] = "high"
			a["classification"] = "healthy"
			a["requires_explicit_selection"] = true
			a["observation_ids"] = []string{}
			a["resource"] = doc{"engine": engine, "location": s.owner}
			actions[i] = a
		}
		targets := []doc{}
		projects := []string{}
		seen := map[string]bool{}
		for _, r := range picks {
			targets = append(targets, r.target)
			if k := stringAt(r.project, "stable_id"); k != "" && !seen[k] {
				seen[k] = true
				projects = append(projects, k)
			}
		}
		family := "delete_" + engine + "_session"
		sid := storageKey(s.owner)
		batch := doc{"batch_id": sid + ":" + family + ":" + s.owner, "child_operation_id": id + "-1", "storage_id": sid, "mutation_family": family, "resource_key": []string{s.owner}, "action_ids": ids, "action_count": len(ids), "project_paths": []string{}, "engine": engine, "location": s.owner}
		d = doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "operation_id": id, "plan_path": file, "scope": selectionScope(engine, o), "storages": []doc{storageDescription(s)}, "actions": actions, "child_batches": []doc{batch}, "counts": doc{"action_count": len(ids), "batch_count": 1, "blocked_count": 0}, "blockers": []any{}, "goal_status": "ready", "snapshot_id": "inventory:v1:" + hashEncoding(targets, true), "session_owner": s.evidence(), "frozen_projects": projects, "native_plan_fingerprint": p.fingerprint}
	} else {
		target := asObject(d["target"])
		target["storage"] = storageDescription(s)
		d["scan_options"] = doc{"platforms": []string{engine}, "target_home": s.owner, "action_ids": ids}
		d["counts"] = doc{"root_action_count": len(ids), "affected_thread_count": len(ids)}
		d["created_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	}
	return saveSessionPlan(d, file, engine, top)
}

func saveSessionPlan(d doc, file, engine string, top bool) (doc, doc, error) {
	hash, e := legacy.PlanHash(d)
	if e != nil {
		return nil, nil, e
	}
	d["plan_sha256"] = hash
	if e = legacy.SavePlan(file, d); e != nil {
		return nil, nil, e
	}
	var response doc
	if top {
		response = copyDoc(d)
		response["command"] = "delete"
		response["subcommand"] = "plan"
		response["goal_satisfied"] = false
	} else {
		response = doc{"schema_version": "larj.agent-plan-summary.v1", "document_type": "agent_plan_summary", "command": "agent", "subcommand": "plan", "mode": "agent", "operation": "purge", "phase": "completed", "operation_id": d["operation_id"], "plan_path": file, "plan_sha256": hash, "authorization_required": true, "blockers": []any{}, "counts": d["counts"], "selected_action_ids": asObject(d["scan_options"])["action_ids"], "mutation_kind": "delete_" + engine + "_session"}
	}
	return response, d, nil
}
