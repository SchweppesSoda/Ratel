package maintenance

import (
	"errors"
	"path/filepath"
	"strings"
)

// All paths observed by verification are bound back to the classified review
// and to the original inventory. Historical Python approvals contain the
// embedded review but do not claim the identity of its original input file.
func (o *operation) helperBindings() ([]object, []object, map[string]bool, error) {
	fail := errors.New("maintenance_runtime_evidence_invalid")
	ev, inv := mapValue(o.evidence["runtime_evidence"]), mapValue(o.evidence["runtime_inventory"])
	if o.client != "codex" || !eq(o.scope["categories"], []string{"runtimes"}) || !eq(ev["containers"], inv["containers"]) {
		return nil, nil, nil, errors.New("maintenance_external_dependency_review_unavailable")
	}
	decisions, e := classifyHelpers(o.root, inv, mapValue(ev["review"]))
	if e != nil {
		return nil, nil, nil, e
	}
	approved := map[string]object{}
	for _, c := range decisions.remove {
		approved[value(c["path"])] = c
	}
	paths := map[string]bool{}
	if len(o.changes) != len(approved) {
		return nil, nil, nil, fail
	}
	for _, change := range o.changes {
		unit := mapValue(change["evidence"])
		path := value(unit["path"])
		if change["category"] != "runtimes" || approved[path] == nil || paths[path] {
			return nil, nil, nil, fail
		}
		if _, e := validateRuntimeUnit(approved[path], unit); e != nil {
			return nil, nil, nil, e
		}
		paths[path] = true
	}
	units, ok := reviewRows(ev["preserved"])
	if !ok || len(units) != len(decisions.preserve) {
		return nil, nil, nil, fail
	}
	deps := []object{}
	for i, c := range decisions.preserve {
		proof, e := validateRuntimeUnit(c, units[i])
		if e != nil {
			return nil, nil, nil, e
		}
		deps = append(deps, object{"root": o.root, "root_identity": o.evidence["root_identity"], "path": proof["path"], "file": proof})
	}
	refs, ok := reviewRows(ev["references"])
	if !ok || len(refs) != len(decisions.references) {
		return nil, nil, nil, fail
	}
	for i, ref := range refs {
		declared := decisions.references[i]
		if ref["root"] != declared["root"] || ref["path"] != declared["path"] || mapValue(ref["file"])["path"] != declared["path"] ||
			ref["pointer"] != nil || ref["retire"] != false || ref["writer"] != false || ref["root_identity"] == nil {
			return nil, nil, nil, fail
		}
		deps = append(deps, ref)
	}
	if s := o.evidence["runtime_review_source"]; s != nil {
		source := mapValue(s)
		rel := value(source["path"])
		if !reviewKeys(source, "root", "path", "root_identity", "file") || !validRelative(rel) || strings.Contains(rel, "/") ||
			mapValue(source["file"])["path"] != rel || source["root_identity"] == nil {
			return nil, nil, nil, fail
		}
		deps = append(deps, source)
	}
	containers, ok := reviewRows(ev["containers"])
	if !ok {
		return nil, nil, nil, fail
	}
	return deps, containers, paths, nil
}

func (o *operation) checkReviewedHelpers() error {
	deps, containers, paths, e := o.helperBindings()
	if e != nil {
		return e
	}
	if e = checkHelperContainers(o.root, containers, paths); e != nil {
		return e
	}
	for _, dep := range deps {
		root, rel := value(dep["root"]), value(dep["path"])
		_, id, e := plain(root)
		if e != nil || !eq(dep["root_identity"], jsonID(id)) {
			return errors.New("runtime_reference_root_changed")
		}
		found, _, e := fileProof(root, rel, byteBudget, 0)
		if e != nil {
			return e
		}
		if !eq(found, dep["file"]) {
			return errors.New("runtime_dependency_changed")
		}
	}
	return nil
}

// Each external root gets a separate lease set. Two declared consumer roots
// may both have settings.json, yet refer to distinct physical objects.
func (o *operation) holdReviewedHelpers() (func(), error) {
	deps, _, _, e := o.helperBindings()
	if e != nil {
		return nil, e
	}
	var held []*leases
	release := func() {
		for _, set := range held {
			set.close()
		}
	}
	for _, dep := range deps {
		set := newLeases()
		held = append(held, set)
		root := value(dep["root"])
		if e = set.acquire(root, mapValue(dep["file"]), false); e != nil {
			release()
			return nil, e
		}
		_, id, e := plain(root)
		if e != nil || !eq(dep["root_identity"], jsonID(id)) {
			release()
			return nil, errors.New("runtime_reference_root_changed")
		}
	}
	return release, nil
}

func reviewedSourcePath(report object) string {
	source := mapValue(report["runtime_review_source"])
	return filepath.Join(value(source["root"]), value(source["path"]))
}
