package maintenance

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func eq(a, b any) bool {
	x, e := legacy.CanonicalJSON(a)
	if e != nil {
		return false
	}
	y, e := legacy.CanonicalJSON(b)
	return e == nil && bytes.Equal(x, y)
}
func value(v any) string    { s, _ := v.(string); return s }
func mapValue(v any) object { m, _ := v.(object); return m }
func maps(v any) []object {
	if s, ok := v.([]object); ok {
		return s
	}
	rows := []object{}
	if list, ok := v.([]any); ok {
		for _, item := range list {
			if row := mapValue(item); row != nil {
				rows = append(rows, row)
			}
		}
	}
	return rows
}
func stringValues(v any) []string {
	if s, ok := v.([]string); ok {
		return s
	}
	out := []string{}
	if l, ok := v.([]any); ok {
		for _, i := range l {
			if s, ok := i.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
func count(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		i, e := n.Int64()
		return i, e == nil
	}
	return 0, false
}
func opError(e error) string {
	if errors.Is(e, os.ErrPermission) {
		return "maintenance_file_access_denied"
	}
	if errors.Is(e, os.ErrNotExist) {
		return "maintenance_FileNotFoundError"
	}
	if e != nil {
		m := e.Error()
		if len(m) > 0 && len(m) <= 128 && strings.IndexFunc(m, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_')
		}) < 0 {
			return m
		}
	}
	if v := reasonFor(e, ""); v == "file_sharing_violation" || v == "file_lock_violation" {
		return "maintenance_" + v
	}
	return "maintenance_operation_store_error"
}
func plan(opts map[string][]string) (object, error) {
	days := number(opts, "older_than_days", 14)
	if days < 0 || days > 36500 {
		return nil, errors.New("maintenance_retention_invalid")
	}
	cats := sortedSet(opts["category"])
	client := last(opts, "client")
	if !contains(clients, client) || len(cats) == 0 {
		return nil, errors.New("maintenance_scope_invalid")
	}
	for _, c := range cats {
		if !contains(categories, c) {
			return nil, errors.New("maintenance_scope_invalid")
		}
	}
	root, e := selectedRoot(client, last(opts, "root"), cats)
	if e != nil {
		return nil, e
	}
	cutoff := time.Now().UnixNano() - int64(days)*86_400_000_000_000
	f, e := frozenProfile(profile{client, root, ""}, cats, cutoff, opts)
	if e != nil {
		return nil, e
	}
	id, e := newID()
	if e != nil {
		return nil, e
	}
	journalPath, e := legacy.BatchPlanLocation(root, id)
	if e != nil {
		return nil, e
	}
	dest := journalPath
	if path := last(opts, "plan"); path != "" {
		dest, e = legacy.PlanLocation(id, path)
		if e != nil {
			return nil, e
		}
	}
	imp, e := implementation()
	if e != nil {
		return nil, e
	}
	scope := object{"client": client, "root": root, "categories": cats, "older_than_days": days, "cutoff_ns": cutoff, "excluded_paths": f.report["excluded_paths"], "discard_diagnostics": f.report["discard_diagnostics"]}
	if consumers, ok := f.report["consumer_roots"]; ok {
		scope["consumer_roots"] = consumers
	}
	if directories, ok := f.report["approved_directory_metadata"]; ok {
		scope["approved_directory_metadata"] = directories
	}
	doc := object{"schema_version": "larj.child-operation-plan.v1", "document_type": "operation_plan", "writer": writerName, "mutation_family": mutationKind, "operation_id": id, "target": object{"codex_home": root}, "scope": scope, "actions": []object{{"kind": mutationKind, "action_id": mutationKind + ":" + id}}, "authorization": object{"blockers": []any{}}, "artifact_evidence": f.report, "retained": f.retained, "implementation": imp, "plan_path": dest, "file_allocations": f.allocations}
	hash, e := legacy.PlanHash(doc)
	if e != nil {
		return nil, e
	}
	doc["plan_sha256"] = hash
	if dest != journalPath {
		if e = legacy.SavePlan(dest, doc); e != nil {
			return nil, e
		}
	}
	if e = legacy.AcceptBatch(root, doc); e != nil {
		return nil, e
	}
	summary := object{"schema_version": "lam.maintenance-result.v1", "command": "maintenance", "goal_status": "ready", "goal_satisfied": false, "modified": false, "mutation_started": false, "operation_id": id, "plan_sha256": hash, "plan_path": dest, "scope": scope, "observations": f.report["observations"], "counts": object{"approved_file_count": f.approved, "planned_logical_bytes": f.total, "estimated_allocated_bytes": f.estimated, "approved_pointer_count": 0, "observed_reclaimed_bytes": nil}}
	if b := mapValue(f.report["bundle_evidence"]); b != nil {
		why := value(b["go_write_boundary"])
		if why == "" && len(f.changes) > 0 && b["go_namespace"] == nil {
			why = "bundle_mixed_maintenance_scope_unverified"
		}
		summary["execution_supported"] = isWindows && why == ""
		if why != "" {
			summary["execution_blocker"] = why
		}
	}
	return summary, nil
}

type operation struct {
	doc, scope, evidence     object
	root, client, id, action string
	cutoff                   int64
	changes, files, deps     []object
}

func bound(doc object) (*operation, error) {
	fail := errors.New("maintenance_plan_invalid")
	if doc["writer"] != writerName || doc["schema_version"] != "larj.child-operation-plan.v1" || doc["document_type"] != "operation_plan" || doc["mutation_family"] != mutationKind {
		return nil, fail
	}
	op := &operation{doc: doc, scope: mapValue(doc["scope"]), evidence: mapValue(doc["artifact_evidence"]), id: value(doc["operation_id"])}
	op.action = mutationKind + ":" + op.id
	if !eq(doc["actions"], []object{{"action_id": op.action, "kind": mutationKind}}) || len(maps(mapValue(doc["authorization"])["blockers"])) > 0 {
		return nil, fail
	}
	op.client = value(op.scope["client"])
	root, e := checkedRoot(value(op.scope["root"]))
	if e != nil {
		return nil, e
	}
	op.root = root
	cutoff, ok := count(op.scope["cutoff_ns"])
	if !ok {
		return nil, fail
	}
	op.cutoff = cutoff
	if op.evidence["root"] != root || mapValue(doc["target"])["codex_home"] != root || op.evidence["client"] != op.client || !contains(clients, op.client) {
		return nil, errors.New("maintenance_scope_changed")
	}
	for _, k := range []string{"categories", "cutoff_ns", "excluded_paths", "consumer_roots", "discard_diagnostics", "approved_directory_metadata"} {
		if !eq(op.evidence[k], op.scope[k]) {
			return nil, errors.New("maintenance_scope_changed")
		}
	}
	if _, ok := doc["retained"]; !ok {
		return nil, fail
	}
	// A retained terminal status remains readable for scoped historical adapters.
	op.changes = maps(op.evidence["changes"])
	seen := map[string]bool{}
	for _, ch := range op.changes {
		u := mapValue(ch["evidence"])
		if u["kind"] != "remove" || !validRelative(value(u["path"])) {
			return nil, fail
		}
		for _, f := range maps(u["files"]) {
			s := value(f["path"])
			if !validRelative(s) || seen[s] {
				return nil, fail
			}
			seen[s] = true
			op.files = append(op.files, f)
		}
	}
	op.deps = maps(op.evidence["dependencies"])
	for _, d := range op.deps {
		s := value(d["path"])
		if !validRelative(s) || seen[s] {
			return nil, fail
		}
		seen[s] = true
	}
	return op, nil
}

func (o *operation) checkDependencies() error {
	if o.evidence["bundle_evidence"] != nil {
		if e := o.checkBundle(); e != nil {
			return e
		}
	} else if err := o.wbDirectories(); err != nil {
		return err
	}
	_, id, e := plain(o.root)
	if e != nil || !eq(o.evidence["root_identity"], jsonID(id)) {
		return errors.New("maintenance_root_changed")
	}
	if o.evidence["runtime_evidence"] != nil {
		if e := o.checkReviewedHelpers(); e != nil {
			return e
		}
	}
	for _, dep := range o.deps {
		found, _, e := fileProof(o.root, value(dep["path"]), byteBudget, 0)
		if e != nil {
			return e
		}
		if !eq(dep, found) {
			return errors.New("maintenance_dependency_changed")
		}
	}
	for _, rel := range stringValues(o.evidence["absent_paths"]) {
		p, e := checked(o.root, rel)
		if e != nil {
			return e
		}
		_, e = os.Lstat(p)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		return errors.New("maintenance_previously_absent_sidecar_appeared")
	}
	return nil
}
func (o *operation) remaining() ([]string, error) {
	if e := o.checkDependencies(); e != nil {
		return nil, e
	}
	out, e := o.bundleDirectories()
	if e != nil {
		return nil, e
	}
	for _, f := range o.files {
		s := value(f["path"])
		cur, _, e := fileProof(o.root, s, byteBudget, 0)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if !eq(cur, f) {
			return nil, errors.New("maintenance_residual_changed")
		}
		out = append(out, s)
	}
	return out, nil
}
func (o *operation) details(remaining []string, delta any) object {
	residual := map[string]bool{}
	for _, s := range remaining {
		residual[s] = true
	}
	reasons := map[string]any{}
	for _, r := range maps(o.evidence["observations"]) {
		reasons[value(r["path"])] = r["reason"]
	}
	outcomes := []object{}
	var planned, removed, allocation int64
	knownAllocation := true
	for _, change := range o.changes {
		unit := mapValue(change["evidence"])
		files := maps(unit["files"])
		absent := 0
		for _, f := range files {
			s := value(f["path"])
			n, _ := count(f["size"])
			planned += n
			if remaining != nil && !residual[s] {
				absent++
				removed += n
				if a, ok := count(mapValue(o.doc["file_allocations"])[s]); ok {
					allocation += a
				} else {
					knownAllocation = false
				}
			}
		}
		row := object{"path": unit["path"], "category": change["category"], "reason": reasons[value(unit["path"])], "approved_file_count": len(files), "verified_absent_file_count": nil, "verified_remaining_file_count": nil}
		if remaining != nil {
			row["verified_absent_file_count"] = absent
			row["verified_remaining_file_count"] = len(files) - absent
		}
		outcomes = append(outcomes, row)
	}
	counts := object{"approved_file_count": len(o.files), "residual_file_count": nil, "approved_pointer_count": 0, "planned_logical_bytes": planned, "verified_removed_logical_bytes": nil, "removed_files_planned_allocation_bytes": nil, "observed_volume_free_delta_bytes": delta, "observed_reclaimed_bytes": nil}
	pointers := 0
	for _, ref := range maps(mapValue(o.evidence["runtime_evidence"])["references"]) {
		if ref["retire"] == true && ref["pointer"] != nil {
			pointers++
		}
	}
	counts["approved_pointer_count"] = pointers
	if remaining != nil {
		counts["residual_file_count"] = len(remaining)
		counts["verified_removed_logical_bytes"] = removed
		if knownAllocation {
			counts["removed_files_planned_allocation_bytes"] = allocation
		}
	}
	return object{"subcommand": "maintenance", "scope": o.scope, "counts": counts, "residual_paths": remaining, "retained": o.doc["retained"], "artifact_outcomes": outcomes}
}
func (o *operation) outcome(remaining []string, delta any, goal, why string, modified bool) legacy.BatchResult {
	r := legacy.BatchResult{Goal: goal, Modified: modified, Details: o.details(remaining, delta), ScanComplete: remaining != nil}
	if goal == "complete" {
		r.Verified = []string{o.action}
	}
	if why != "" {
		r.Blockers = []object{{"blocker_code": why}}
	}
	return r
}
func public(r object) object {
	out := object{}
	for k, v := range r {
		if k != "mode" {
			out[k] = v
		}
	}
	out["schema_version"] = "lam.maintenance-result.v1"
	out["command"] = "maintenance"
	return out
}
func (o *operation) pending(state object, why string) object {
	started := state["mutation_started"] == true
	phase := "blocked"
	if started {
		phase = "recovery_required"
	}
	out := o.details(nil, state["observed_volume_free_delta_bytes"])
	for k, v := range (object{"document_type": "operation_result", "operation_id": o.id, "plan_sha256": o.doc["plan_sha256"], "goal_status": "unknown", "goal_satisfied": false, "phase": phase, "modified": state["modified"] == true, "mutation_started": started, "blockers": []object{{"blocker_code": why}}, "verification": object{"all_satisfied": false, "verified_action_ids": []string{}}, "final_scope_verification": object{"all_satisfied": false}}) {
		out[k] = v
	}
	return public(out)
}
func loadJournal(opts map[string][]string) (legacy.BatchJournal, error) {
	var zero legacy.BatchJournal
	path, root, id := last(opts, "plan"), last(opts, "root"), last(opts, "operation_id")
	var external object
	var e error
	if path != "" {
		if root != "" || id != "" {
			return zero, errors.New("maintenance_ambiguous_recovery_locator")
		}
		external, e = legacy.ReadPlan(path)
		if e != nil {
			if !errors.Is(e, os.ErrNotExist) {
				return zero, errors.New("maintenance_plan_invalid")
			}
			// A compacted canonical journal can be located through its original, bound store.json.
			path = filepath.Clean(path)
			opdir := filepath.Dir(path)
			ops := filepath.Dir(opdir)
			control := filepath.Dir(ops)
			if !filepath.IsAbs(path) || filepath.Base(path) != "plan.json" || filepath.Base(ops) != "operations" || filepath.Base(control) != ".local-agent-manager" {
				return zero, errors.New("maintenance_missing_external_plan")
			}
			p := filepath.Join(filepath.Dir(control), "store.json")
			parent, e := checkedRoot(filepath.Dir(p))
			if e != nil {
				return zero, e
			}
			b, e := read(parent, "store.json", smallBudget)
			if e != nil {
				return zero, e
			}
			var rec struct {
				Root string `json:"root"`
			}
			if e = json.Unmarshal(b, &rec); e != nil {
				return zero, e
			}
			root, id = rec.Root, filepath.Base(opdir)
			back, e := legacy.BatchPlanLocation(root, id)
			if e != nil || back != path {
				return zero, errors.New("maintenance_receipt_binding_invalid")
			}
		} else {
			if external["writer"] != writerName || external["schema_version"] != "larj.child-operation-plan.v1" {
				return zero, errors.New("maintenance_plan_invalid")
			}
			root = value(mapValue(external["target"])["codex_home"])
			id = value(external["operation_id"])
		}
	} else if root == "" || id == "" {
		return zero, errors.New("maintenance_plan_or_root_and_operation_id_required")
	}
	j, e := legacy.LookupMaintenanceBatch(root, id)
	if e != nil {
		return zero, e
	}
	if j.Receipt != nil {
		if external != nil && j.Receipt["plan_sha256"] != external["plan_sha256"] {
			return zero, errors.New("maintenance_receipt_binding_invalid")
		}
		return j, nil
	}
	if j.Plan == nil || external != nil && !eq(external, j.Plan) {
		return zero, errors.New("maintenance_accepted_plan_changed")
	}
	return j, nil
}
