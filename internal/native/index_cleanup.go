// A different approval namespace binds native integrity cleanup to the
// observed anomaly, the verb and the original scope.
package native

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
)

func missingIndexedRollout(c *catalog, id string) error {
	row := c.rows[id]
	if row == nil || len(c.rollouts[id]) != 0 || len(c.parents[id])+len(c.children[id])+len(c.legacy[id]) != 0 {
		return errors.New("index-only action requires an isolated native leaf")
	}
	path := str(row["rollout_path"])
	if path == "" {
		return errors.New("indexed rollout locator is missing")
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsLocal(path) {
			return unproven
		}
		path = filepath.Join(c.root, path)
	}
	rel, err := filepath.Rel(c.root, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return unproven
	}
	if _, err = observed(path, "file"); !errors.Is(err, os.ErrNotExist) {
		return errors.New("approved missing rollout is present or unqualified")
	}
	return nil
}

func cleanActionID(root, id string) string {
	return "delete_conversation-" + hash(doc{"storage_id": "storage-" + sha([]byte(root))[:16], "thread_id": id, "action_kind": "delete_conversation"})[:24]
}

func isolatedAnomaly(c *catalog, id string) (string, error) {
	if c.rows[id] != nil {
		return "index_missing_rollout", missingIndexedRollout(c, id)
	}
	rs := c.rollouts[id]
	if len(rs) != 1 || len(c.parents[id])+len(c.children[id])+len(c.legacy[id]) != 0 || !canonicalRollout(c.root, id, str(rs[0]["path"])) {
		return "", errors.New("index-free cleanup requires one uniquely identified canonical rollout")
	}
	return "rollout_missing_index", c.exclusiveLocator(id)
}

func indexedPlan(c *catalog, o options, ids []string, purpose string) (manualPlan, error) {
	args := options{}
	for k, v := range o {
		args[k] = v
	}
	args["thread_id"] = ids
	delete(args, "action_id")
	kinds := map[string]string{}
	highRisk := false
	for _, id := range ids {
		kind, err := isolatedAnomaly(c, id)
		if err != nil {
			return manualPlan{}, err
		}
		kinds[id] = kind
		if kind == "rollout_missing_index" {
			highRisk = true
			if purpose != "clean" || len(o["thread_id"])+len(o["action_id"]) == 0 {
				return manualPlan{}, errors.New("this anomaly requires an explicit clean selection")
			}
		}
	}
	p, err := approveManual(c, args)
	if err != nil {
		return p, err
	}
	if err = nativeWriteEligible(c, p); err != nil {
		return p, err
	}
	p.purpose = purpose
	if purpose == agentIndexPurpose {
		if e := bindAgentIndexActions(&p); e != nil {
			return manualPlan{}, e
		}
	}
	scope := doc{"operation": purpose, "finding_type": "index_missing_rollout", "native_plan_fingerprint": p.fingerprint}
	if highRisk {
		delete(scope, "finding_type")
		scope["finding_types"] = kinds
	}
	p.fingerprint = v1(scope)
	return p, nil
}

func applyIndexedFindings(command string, c *catalog, o options, findings []doc, view doc) (any, int, bool) {
	ids := []string{}
	chosen := o["action_id"]
	for _, f := range findings {
		id := str(f["thread_id"])
		if len(chosen) > 0 && !slices.Contains(chosen, cleanActionID(c.root, id)) {
			continue
		}
		kind := f["details"].(doc)["finding_type"]
		if kind != "index_missing_rollout" && kind != "rollout_missing_index" {
			return nil, 0, false
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) == 0 || len(chosen) > 0 && len(ids) != len(chosen) {
		return nil, 0, false
	}
	// A prefix must identify one target; a partially resolved selector set
	// cannot silently authorize just its matching subset.
	if len(o["thread_id"]) > 0 {
		resolved, err := resolveSelections(c, o)
		if err != nil || !slices.Equal(resolved, ids) {
			return nil, 0, false
		}
	}
	p, err := indexedPlan(c, o, ids, command)
	if err != nil {
		return nil, 0, false
	}
	actions := []doc{}
	selected := []string{}
	for _, id := range ids {
		aid := cleanActionID(c.root, id)
		selected = append(selected, aid)
		risk := "low"
		if c.rows[id] == nil {
			risk = "high"
		}
		actions = append(actions, doc{"action_id": aid, "kind": "delete_conversation", "target": doc{"thread_id": id, "storage_id": "storage-" + sha([]byte(c.root))[:16]}, "available": p.proof != nil, "risk": risk, "requires_explicit_selection": risk == "high"})
	}
	view["actions"], view["selected_action_ids"], view["action_count"] = actions, selected, len(actions)
	view["confirmation_required"], view["plan_fingerprint"] = true, p.fingerprint
	delete(view, "status")
	delete(view, "goal_status")
	delete(view, "blockers")
	if p.proof != nil {
		view["operation_id"] = manualOperationID(p.fingerprint)
	}
	if val(o, "yes") != "true" {
		return view, 2, true
	}
	reject := func(kind, message string) (any, int, bool) {
		v, rc := blocked(command, kind, message)
		return v, rc, true
	}
	if val(o, "clients_closed") != "true" {
		return reject("clients_not_closed", "Confirm client closure before cleanup.")
	}
	if p.proof == nil {
		return reject("native_runtime_unverified", "Pass the associated Codex executable with --codex-bin.")
	}
	if command == "clean" && val(o, "plan_fingerprint") != p.fingerprint {
		return reject("fingerprint_mismatch", "Review the current anomaly plan and pass its exact --plan-fingerprint.")
	}
	v, rc := dispatchManual(c, o, p, view)
	if d, ok := v.(doc); ok {
		d["command"] = command
	}
	return v, rc, true
}
