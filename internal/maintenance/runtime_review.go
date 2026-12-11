package maintenance

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// This writer qualifies the versioned single-file Codex command runners.
// Directory runtimes, selector links, absent slots and executable writer
// witnesses have different exclusion contracts.
func helperPath(s string) bool {
	name, ok := strings.CutPrefix(s, ".sandbox-bin/")
	if !ok || strings.Contains(name, "/") {
		return false
	}
	match := helperRE.FindStringSubmatch(name)
	return len(match) == 2 && version(match[1])
}

func reviewKeys(m object, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

func reasonText(v any) bool {
	s := value(v)
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 8000
}

// Preserve strict array typing also when reading an accepted historical plan.
func reviewRows(v any) ([]object, bool) {
	switch rows := v.(type) {
	case []object:
		return rows, true
	case []any:
		out := maps(rows)
		return out, len(out) == len(rows)
	default:
		return nil, false
	}
}

type helperReview struct {
	remove, preserve []object
	references       []object
}

func classifyHelpers(root string, inventory, review object) (*helperReview, error) {
	if !reviewKeys(review, "schema_version", "client", "root", "assessment", "remove", "preserve", "references") ||
		review["schema_version"] != "lam.runtime-review.v1" || review["client"] != "codex" || review["root"] != root {
		return nil, errors.New("runtime_review_scope_invalid")
	}
	assessment := mapValue(review["assessment"])
	if !reviewKeys(assessment, "ownership", "selection", "consumers", "rollback") {
		return nil, errors.New("runtime_review_assessment_required")
	}
	for _, s := range assessment {
		if !reasonText(s) {
			return nil, errors.New("runtime_review_reason_required")
		}
	}
	unqualified, ok := reviewRows(inventory["unqualified"])
	if !ok || len(unqualified) != 0 {
		return nil, errors.New("maintenance_runtime_unqualified_units")
	}
	candidates, ok := reviewRows(inventory["candidates"])
	if !ok || len(candidates) > 128 {
		return nil, errors.New("runtime_review_decisions_invalid")
	}
	byPath := map[string]object{}
	for _, candidate := range candidates {
		rel := value(candidate["path"])
		if !helperPath(rel) || candidate["engine"] != "codex-command-runner" || !eq(candidate["markers"], []string{rel}) || byPath[rel] != nil {
			return nil, errors.New("maintenance_runtime_unit_adapter_unavailable")
		}
		byPath[rel] = candidate
	}
	out := &helperReview{}
	for _, group := range []string{"remove", "preserve"} {
		list, ok := reviewRows(review[group])
		if !ok || len(list) > 128 {
			return nil, errors.New("runtime_review_decisions_invalid")
		}
		for _, row := range list {
			if !reviewKeys(row, "path", "reason", "snapshot_sha256") || !reasonText(row["reason"]) {
				return nil, errors.New("runtime_review_decision_invalid")
			}
			rel := value(row["path"])
			candidate := byPath[rel]
			if candidate == nil {
				return nil, errors.New("runtime_review_candidate_invalid")
			}
			if row["snapshot_sha256"] != candidate["snapshot_sha256"] {
				return nil, errors.New("runtime_review_candidate_changed")
			}
			delete(byPath, rel)
			if group == "remove" {
				out.remove = append(out.remove, candidate)
			} else {
				out.preserve = append(out.preserve, candidate)
			}
		}
	}
	if len(byPath) != 0 || len(out.remove) == 0 {
		return nil, errors.New("runtime_review_classify_all_candidates")
	}
	if len(out.preserve) == 0 {
		return nil, errors.New("runtime_review_retained_replacement_required")
	}
	references, ok := reviewRows(review["references"])
	if !ok || len(references) == 0 || len(references) > 128 {
		return nil, errors.New("runtime_review_reference_evidence_required")
	}
	for _, r := range references {
		for key, v := range r {
			switch key {
			case "root", "path", "reason":
			case "writer", "retire":
				if v != false {
					return nil, errors.New("maintenance_runtime_reference_adapter_unavailable")
				}
			default:
				return nil, errors.New("runtime_review_reference_invalid")
			}
		}
		rel, base := value(r["path"]), value(r["root"])
		if !reasonText(r["reason"]) || !validRelative(rel) || hostfs.Local(base) != base || base == "" || !strings.EqualFold(filepath.Ext(rel), ".json") {
			return nil, errors.New("runtime_review_reference_invalid")
		}
	}
	out.references = references
	return out, nil
}

func runtimeSource(root, rel string, wantBody bool) (object, []byte, error) {
	clean, e := checkedRoot(root)
	if e != nil || root != clean {
		return nil, nil, errors.New("runtime_reference_root_changed")
	}
	_, id, e := plain(root)
	if e != nil {
		return nil, nil, e
	}
	keep := int64(0)
	if wantBody {
		keep = smallBudget
	}
	proof, raw, e := fileProof(root, rel, smallBudget, keep)
	if e != nil {
		return nil, nil, e
	}
	_, end, e := plain(root)
	if e != nil || keyOf(id) != keyOf(end) {
		return nil, nil, errors.New("runtime_reference_root_changed")
	}
	return object{"root": root, "root_identity": jsonID(id), "path": rel, "file": proof}, raw, nil
}

func fileSnapshotHash(proof object) (string, error) {
	meta := object{}
	for _, k := range []string{"size", "mode", "mtime_ns", "identity", "path"} {
		meta[k] = proof[k]
	}
	return token(object{"directories": []object{}, "files": []object{meta}})
}

func validateRuntimeUnit(candidate, unit object) (object, error) {
	files, ok := reviewRows(unit["files"])
	rel := value(candidate["path"])
	if !ok || len(files) != 1 || !eq(unit["directories"], []object{}) || unit["kind"] != "remove" || unit["path"] != rel || files[0]["path"] != rel {
		return nil, errors.New("runtime_review_candidate_changed")
	}
	hash, e := fileSnapshotHash(files[0])
	if e != nil || hash != candidate["snapshot_sha256"] {
		return nil, errors.New("runtime_review_candidate_changed")
	}
	return files[0], nil
}

func qualifyReviewedHelpers(p profile, report object, reviewPath string, captures *capture) error {
	if p.client != "codex" || !eq(report["categories"], []string{"runtimes"}) {
		return errors.New("maintenance_runtime_review_unavailable")
	}
	abs, e := filepath.Abs(reviewPath)
	if e != nil {
		return e
	}
	source, raw, e := runtimeSource(filepath.Dir(abs), filepath.Base(abs), true)
	if e != nil {
		return e
	}
	decoded, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return errors.New("runtime_review_scope_invalid")
	}
	doc, inv := mapValue(decoded), mapValue(report["runtime_inventory"])
	decisions, e := classifyHelpers(p.root, inv, doc)
	if e != nil {
		return e
	}
	selected := map[string]bool{}
	preserved := []object{}
	physical := map[string]bool{}
	sourceID, e := token(mapValue(source["file"])["identity"])
	if e != nil {
		return e
	}
	physical[sourceID] = true
	for _, group := range [][]object{decisions.remove, decisions.preserve} {
		for _, c := range group {
			rel := value(c["path"])
			unit, e := freezeUnit(p.root, rel)
			if e != nil {
				return e
			}
			proof, e := validateRuntimeUnit(c, unit)
			if e != nil {
				return e
			}
			id, e := token(proof["identity"])
			if e != nil || physical[id] {
				return errors.New("maintenance_overlapping_scope")
			}
			physical[id] = true
			captures.files[rel] = proof
		}
	}
	for _, c := range decisions.remove {
		selected[value(c["path"])] = true
	}
	for _, c := range decisions.preserve {
		s := value(c["path"])
		preserved = append(preserved, object{"kind": "remove", "path": s, "files": []object{captures.files[s]}, "directories": []object{}})
	}
	refs := []object{}
	namesSeen := map[string]bool{strings.ToLower(abs): true}
	for _, r := range decisions.references {
		root, rel := value(r["root"]), value(r["path"])
		key := strings.ToLower(filepath.Join(root, filepath.FromSlash(rel)))
		if namesSeen[key] {
			return errors.New("runtime_review_duplicate_reference")
		}
		namesSeen[key] = true
		ref, raw, e := runtimeSource(root, rel, true)
		if e != nil {
			return e
		}
		if _, e = hostfs.DecodeJSON(raw); e != nil {
			return errors.New("maintenance_runtime_reference_json_unverified")
		}
		id, e := token(mapValue(ref["file"])["identity"])
		if e != nil || physical[id] {
			return errors.New("runtime_review_duplicate_reference")
		}
		physical[id] = true
		ref["pointer"], ref["writer"], ref["retire"] = nil, false, false
		refs = append(refs, ref)
	}
	for _, row := range maps(report["observations"]) {
		if selected[value(row["path"])] {
			row["decision"], row["reason"] = "eligible_for_plan", "ai_reviewed_retirement"
		}
	}
	report["runtime_evidence"] = object{"review": doc, "preserved": preserved, "references": refs, "containers": inv["containers"]}
	report["runtime_review_source"] = source
	return checkHelperContainers(p.root, maps(inv["containers"]), nil)
}

// Only a member specifically approved for retirement may disappear during
// cold verification. Identity changes in any observed runtime container and
// newly visible entries always invalidate this observation.
func checkHelperContainers(root string, rows []object, optional map[string]bool) error {
	registered := bases("codex")
	if len(rows) != len(registered) {
		return errors.New("runtime_version_container_changed")
	}
	for i, r := range rows {
		rel := registered[i].path
		if r["path"] != rel {
			return errors.New("runtime_version_container_changed")
		}
		path, e := checked(root, rel)
		if e != nil {
			return e
		}
		st, id, e := plain(path)
		if errors.Is(e, os.ErrNotExist) && r["identity"] == nil && eq(r["entries"], []string{}) {
			continue
		}
		if e != nil || !st.IsDir() || !eq(r["identity"], jsonID(id)) {
			return errors.New("runtime_version_container_changed")
		}
		current, e := names(root, rel)
		if e != nil {
			return e
		}
		expected := []string{}
		for _, name := range stringValues(r["entries"]) {
			idx := sort.SearchStrings(current, name)
			if optional[rel+"/"+name] && (idx == len(current) || current[idx] != name) {
				continue
			}
			expected = append(expected, name)
		}
		if !eq(expected, current) {
			return errors.New("runtime_version_container_changed")
		}
	}
	return nil
}
