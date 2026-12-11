package legacy

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// CindyOwnerDigest returns the owner namespace for both database prefixes
// recognized by Cindy's legacy user-data migration.
func CindyOwnerDigest(database string) string {
	stem, ok := strings.CutSuffix(filepath.Base(database), ".db")
	if !ok {
		return ""
	}
	owner, ok := strings.CutPrefix(stem, "cindy-")
	if !ok {
		owner, ok = strings.CutPrefix(stem, "xdt-maker-")
	}
	if !ok || owner == "" || owner == "local-v1" {
		return ""
	}
	return hashBytes([]byte(owner))
}

// PathSpelling compares native locators using the Python manager's operating
// system mapping, including the Windows invariant locale.
func PathSpelling(path string) string { return routeSpelling(path) }

// PhysicalPath returns the resolved path with the spelling reported by the OS.
func PhysicalPath(path string) (string, error) { return storagePath(path) }

// InterruptedFacts only retains positive historical mutation evidence when a
// crash separated the fsynced event, state, or result publications. Its return
// values cannot establish completion, erase a lock, or admit a new mutation.
func InterruptedFacts(root, id, hash string) (modified, started bool, err error) {
	if !operationID(id) || len(hash) != 64 {
		return false, false, errors.New("invalid interrupted operation binding")
	}
	s, e := locate(root)
	if e != nil {
		return false, false, e
	}
	err = s.locked(func(held bool) error {
		if !held {
			return errors.New("durable operation unavailable")
		}
		dir := filepath.Join(s.operations, id)
		owner, e := readDoc(filepath.Join(dir, "plan.json"))
		if e != nil {
			return e
		}
		if owner["plan_sha256"] != hash || owner["operation_id"] != id {
			return errors.New("interrupted plan binding differs")
		}
		j := journal{id: id, root: s.root, plan: owner}
		if e = j.validatePlan(); e != nil {
			return e
		}
		if state, e := readDoc(filepath.Join(dir, "state.json")); e == nil && state["schema_version"] == "larj.agent-state.v1" && state["operation_id"] == id && state["plan_sha256"] == hash {
			modified = state["modified"] == true
			started = state["mutation_started"] == true
		}
		raw, e := readFile(filepath.Join(dir, "events.jsonl"))
		if e != nil {
			return e
		}
		lines := bytes.Split(raw, []byte{'\n'})
		for i, line := range lines {
			if len(line) == 0 && i == len(lines)-1 {
				break
			}
			v, e := decode(line)
			row := obj(v)
			if e != nil || row["operation_id"] != id || row["plan_sha256"] != hash || !numberEq(row["sequence"], i+1) || i == 0 && row["event"] != "plan_accepted" {
				return fmt.Errorf("incomplete durable event at sequence %d", i+1)
			}
			if row["event"] == "mutation_started" {
				started = true
			}
			if row["event"] == "mutation_observed" && row["modified"] == true {
				started = true
				modified = true
			}
		}
		return nil
	})
	return
}

// BindSessionEvidence attaches a fresh, independently qualified footprint to
// a pre-dispatch historical approval without changing its original hash. A
// later process may re-read this event but cannot replace an existing witness.
func BindSessionEvidence(root string, plan, evidence map[string]any) error {
	_, e := gatePlan(root, plan, func(_ store, j *journal) (doc, error) {
		for _, ev := range j.events {
			if ev["event"] == "session_scope_qualified" {
				a, e := canonical(ev["native_plan"])
				if e != nil {
					return nil, e
				}
				b, e := canonical(evidence)
				if e != nil || !bytes.Equal(a, b) {
					return nil, errors.New("a different native scope is already bound")
				}
				return nil, nil
			}
		}
		m, st := j.facts()
		if m || st || j.result != nil || j.state["phase"] != "preflight" || j.state["current_action_state"] != "not_started" {
			return nil, errors.New("a historical plan with an unresolved attempt cannot acquire fresh native authority")
		}
		return nil, j.appendCheckpoint("session_scope_qualified", doc{"native_plan": evidence})
	})
	return e
}

// ChildDocument is the v1 immutable parent-to-child recovery projection.
// Its input comes from ReadPlan so number spellings and optional JSON fields
// have their original representation.
func ChildDocument(parent, batch map[string]any) (map[string]any, error) {
	if parent["schema_version"] != "larj.operation-plan.v1" || !operationID(text(parent["operation_id"])) || !operationID(text(batch["child_operation_id"])) {
		return nil, errors.New("invalid v1 parent or child identity")
	}
	sid := text(batch["storage_id"])
	var root string
	for _, v := range list(parent["storages"]) {
		s := obj(v)
		if s["storage_id"] == sid {
			if root != "" {
				return nil, errors.New("duplicate frozen storage")
			}
			root = text(s["path"])
		}
	}
	if !local(root) || sid != storageID(root) {
		return nil, errors.New("invalid child storage binding")
	}
	byID := map[string]doc{}
	for _, v := range list(parent["actions"]) {
		a := obj(v)
		id := text(a["action_id"])
		if id == "" || byID[id] != nil {
			return nil, errors.New("missing or duplicate parent action")
		}
		byID[id] = a
	}
	children := []any{}
	seen := map[string]bool{}
	for _, v := range list(batch["action_ids"]) {
		id := text(v)
		a := byID[id]
		if a == nil || seen[id] {
			return nil, errors.New("child action not uniquely bound to parent")
		}
		seen[id] = true
		children = append(children, metadata(a, false))
	}
	if len(children) == 0 {
		return nil, errors.New("empty child action scope")
	}
	out := doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": batch["child_operation_id"], "target": doc{"codex_home": filepath.Clean(root), "storage_id": sid}, "parent_operation_id": parent["operation_id"], "mutation_family": batch["mutation_family"], "actions": children}
	var e error
	out["plan_sha256"], e = PlanHash(out)
	return out, e
}
