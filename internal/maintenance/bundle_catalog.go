package maintenance

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/pytext"
)

const bundleCategory = "skill-bundles"
const bundleIndex = ".cindy-system-skills.json"

var bundleVersion = regexp.MustCompile(`^v(0|[1-9][0-9]{0,12})-([0-9a-f]{16})-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
var bundleSkill = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,127}$`)
var bundleHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func isBundle(p profile, cats []string) bool {
	return p.client == "cindy" && filepath.Base(p.root) == "shared-system-skills" && contains(cats, bundleCategory)
}

func bundleTransition(root string, owned []string) ([]string, error) {
	ss, e := bundleNames(root)
	if e != nil {
		return nil, e
	}
	if !eq(ss, []string{".active", bundleIndex, ".versions"}) {
		return nil, errors.New("bundle_switch_or_recovery_entry_present")
	}
	versions, e := bundleNames(filepath.Join(root, ".versions"))
	if e != nil {
		return nil, e
	}
	for _, s := range versions {
		if !bundleVersion.MatchString(s) {
			return nil, errors.New("bundle_version_store_contains_uncommitted_entries")
		}
	}
	locks := filepath.Join(filepath.Dir(root), "shared-skill-mutation-locks")
	ss, e = bundleNames(locks)
	if os.IsNotExist(e) {
		return versions, nil
	}
	if e != nil {
		return nil, e
	}
	for _, s := range ss {
		if contains(owned, s) {
			continue
		}
		if s != "pending" {
			return nil, errors.New("bundle_skill_mutation_in_progress")
		}
		dir := filepath.Join(locks, s)
		keys, e := bundleNames(dir)
		if e != nil {
			return nil, e
		}
		for _, k := range keys {
			items, e := bundleNames(filepath.Join(dir, k))
			if e != nil {
				return nil, e
			}
			if len(items) > 0 {
				return nil, errors.New("bundle_pending_skill_mutation")
			}
		}
	}
	return versions, nil
}

func bundleInstallation(root string) (object, object, error) {
	proof, b, e := fileProof(root, bundleIndex, smallBudget, smallBudget)
	if e != nil {
		return nil, nil, e
	}
	v, e := hostfs.DecodeJSON(b)
	m := mapValue(v)
	active := value(m["activeBundle"])
	version := bundleVersion.FindStringSubmatch(active)
	format, ok := count(m["schemaVersion"])
	sequence, okSequence := count(m["bundleVersion"])
	fingerprints := mapValue(m["fingerprints"])
	bad := errors.New("bundle_install_manifest_unrecognized")
	if e != nil || len(m) != 4 || !ok || format != 3 || !okSequence || len(version) == 0 || len(fingerprints) == 0 || version[1] != strconv.FormatInt(sequence, 10) {
		return nil, nil, bad
	}
	for skill, fp := range fingerprints {
		if !bundleSkill.MatchString(skill) || !bundleHash.MatchString(value(fp)) {
			return nil, nil, bad
		}
	}
	return m, proof, nil
}

func bundleContents(root, name string, allowed object) (object, object, error) {
	relative := ".versions/" + name
	files, ds := []object{}, []object{}
	fps := object{}
	var used int64
	var visit func(string, string, hash.Hash) error
	visit = func(rel, skill string, digest hash.Hash) error {
		path, e := checked(root, rel)
		if e != nil {
			return e
		}
		_, id, e := plain(path)
		if e != nil {
			return e
		}
		children, e := bundleNames(path)
		if e != nil {
			return e
		}
		ds = append(ds, object{"path": rel, "identity": jsonID(id), "entries": children})
		ordered := append([]string{}, children...)
		sort.Slice(ordered, func(i, j int) bool {
			a, b := pytext.Casefold(ordered[i]), pytext.Casefold(ordered[j])
			if a == b {
				return ordered[i] < ordered[j]
			}
			return a < b
		})
		for _, child := range ordered {
			if len(files)+len(ds) >= entryBudget || strings.Count(rel, "/") > 128 {
				return errors.New("bundle_entry_budget")
			}
			entry := rel + "/" + child
			full, e := checked(root, entry)
			if e != nil {
				return e
			}
			st, _, e := plain(full)
			if e != nil {
				return e
			}
			if digest == nil {
				if !st.IsDir() || allowed[child] == nil {
					return errors.New("bundle_unrecognized_skill")
				}
				h := sha256.New()
				if e := visit(entry, entry, h); e != nil {
					return e
				}
				markers, e := bundleNames(full)
				if e != nil {
					return e
				}
				if !contains(markers, "SKILL.md") {
					return errors.New("bundle_skill_marker_missing")
				}
				fps[child] = fmt.Sprintf("%x", h.Sum(nil))
				continue
			}
			prefix := "f"
			if st.IsDir() {
				prefix = "d"
			}
			fmt.Fprintf(digest, "%s%c%s%c", prefix, 0, entry[len(skill)+1:], 0)
			if st.IsDir() {
				if e := visit(entry, skill, digest); e != nil {
					return e
				}
			} else {
				proof, raw, e := fileProof(root, entry, byteBudget-used, byteBudget-used)
				if e != nil {
					return e
				}
				used += int64(len(raw))
				digest.Write(raw)
				files = append(files, proof)
			}
		}
		now, e := bundleNames(path)
		if e != nil {
			return e
		}
		_, current, e := plain(path)
		if e != nil || keyOf(id) != keyOf(current) || !eq(now, children) {
			return errors.New("bundle_tree_changed")
		}
		return nil
	}
	if e := visit(relative, relative, nil); e != nil {
		return nil, nil, e
	}
	if len(files) == 0 {
		return nil, nil, errors.New("bundle_empty_or_incomplete")
	}
	skills := []string{}
	for s := range fps {
		skills = append(skills, s)
	}
	sort.Strings(skills)
	h := sha256.New()
	for _, s := range skills {
		fmt.Fprintf(h, "%s%c%s%c", s, 0, fps[s], 0)
	}
	if fmt.Sprintf("%x", h.Sum(nil))[:16] != bundleVersion.FindStringSubmatch(name)[2] {
		return nil, nil, errors.New("bundle_content_does_not_match_install_identity")
	}
	return object{"kind": "remove", "path": relative, "directories": ds, "files": files}, fps, nil
}

type bundleScan struct {
	evidence object
	rows     []object
	eligible map[string]object
	retained object
}

func bundleReason(e error) string {
	if e == nil {
		return ""
	}
	if strings.HasPrefix(e.Error(), "bundle_") {
		return e.Error()
	}
	if os.IsNotExist(e) {
		return "bundle_evidence_FileNotFoundError"
	}
	if os.IsPermission(e) {
		return "bundle_evidence_PermissionError"
	}
	return "bundle_evidence_unrecognized"
}

func readBundles(root string, consumers, excluded, owned, partial []string, freeze bool) (*bundleScan, error) {
	versions, e := bundleTransition(root, owned)
	if e != nil {
		return nil, e
	}
	m, proof, e := bundleInstallation(root)
	if e != nil {
		return nil, e
	}
	current := value(m["activeBundle"])
	expected := mapValue(m["fingerprints"])
	vdir := filepath.Join(root, ".versions")
	pointers := object{}
	point, e := bundleResolve(filepath.Join(root, ".active"), pointers)
	if e != nil {
		return nil, e
	}
	target, e := bundleKey(point)
	if e != nil {
		return nil, e
	}
	ids := map[fileKey]string{}
	for _, s := range versions {
		k, e := bundleKey(filepath.Join(vdir, s))
		if e != nil {
			return nil, e
		}
		if ids[k] != "" {
			return nil, errors.New("bundle_version_identities_overlap")
		}
		ids[k] = s
	}
	if ids[target] != current || len(pointers) != 1 {
		return nil, errors.New("bundle_active_pointer_manifest_disagree")
	}
	active, fps, e := bundleContents(root, current, expected)
	if e != nil {
		return nil, e
	}
	if !eq(fps, expected) {
		return nil, errors.New("bundle_active_files_manifest_disagree")
	}
	if freeze && len(consumers) == 0 {
		return nil, errors.New("bundle_consumer_roots_required")
	}
	known, e := bundleDefaults(root)
	if e != nil {
		return nil, e
	}
	all := sortedSet(append(append([]string{}, consumers...), known...))
	survey, e := bundleSurvey(root, all, ids)
	if e != nil {
		return nil, e
	}
	_, vid, e := plain(vdir)
	if e != nil {
		return nil, e
	}
	retainAll := false
	excludedVersions := map[string]bool{}
	for _, rel := range excluded {
		path, e := checked(root, rel)
		if e != nil {
			return nil, e
		}
		k, e := bundleKey(path)
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		if e == nil && k == keyOf(vid) {
			retainAll = true
			continue
		}
		s, e := bundleContaining(path, ids, true)
		if e != nil {
			return nil, e
		}
		excludedVersions[s] = true
	}
	keys := []string{}
	for s := range fps {
		keys = append(keys, s)
	}
	sort.Strings(keys)
	locks := []string{}
	for _, s := range keys {
		locks = append(locks, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(s))))
	}
	out := &bundleScan{rows: []object{}, eligible: map[string]object{}, retained: object{}, evidence: object{"active": active, "manifest": proof, "versions": versions, "versions_identity": jsonID(vid), "survey": survey, "known_consumer_roots": known, "writer_locks": locks}}
	sequence, _ := count(m["bundleVersion"])
	for _, s := range versions {
		n, _ := strconv.ParseInt(bundleVersion.FindStringSubmatch(s)[1], 10, 64)
		rel := ".versions/" + s
		ref := stringValues(mapValue(survey["references"])[s])
		row := object{"path": rel, "category": bundleCategory, "decision": "retain"}
		switch {
		case s == current:
			row["reason"] = "active_bundle"
			row["consumers"] = ref
		case len(ref) > 0:
			row["reason"] = "referenced_by_client"
			row["consumers"] = ref
		case n > sequence:
			row["reason"] = "newer_than_committed_manifest"
		case len(consumers) == 0:
			row["decision"] = "unqualified"
			row["reason"] = "complete_consumer_scope_required"
		case retainAll || excludedVersions[s]:
			row["reason"] = "explicitly_excluded_from_cleanup"
		default:
			if contains(partial, s) {
				continue
			}
			unit, _, e := bundleContents(root, s, expected)
			if e != nil {
				row["decision"] = "unqualified"
				row["reason"] = bundleReason(e)
			} else {
				countBytes := int64(0)
				files := maps(unit["files"])
				for _, f := range files {
					n, _ := count(f["size"])
					countBytes += n
				}
				row["decision"] = "eligible_for_plan"
				row["reason"] = "verified_unreferenced_installed_bundle"
				row["file_count"] = len(files)
				row["logical_bytes"] = countBytes
				out.eligible[rel] = unit
			}
		}
		// Cold verification can compare retained physical files and directories
		// for Go-generated approvals, including versions named by an external manifest.
		if freeze && row["decision"] == "retain" && s != current {
			unit, _, e := bundleContents(root, s, expected)
			if e != nil {
				unit = object{"unqualified": bundleReason(e)}
			}
			out.retained[s] = unit
		}
		out.rows = append(out.rows, row)
	}
	return out, nil
}
