package maintenance

import (
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func qualifyBundle(root string, cats []string, scan *bundleScan, report object) string {
	if len(cats) != 1 {
		return "bundle_mixed_maintenance_scope_unverified"
	}
	if len(scan.eligible) == 0 {
		return ""
	}
	if !isWindows {
		return "maintenance_windows_exclusion_required"
	}
	for _, row := range scan.rows {
		if row["decision"] == "unqualified" {
			return "bundle_retained_tree_unverified"
		}
	}
	for _, unit := range scan.retained {
		if mapValue(unit)["unqualified"] != nil {
			return "bundle_retained_tree_unverified"
		}
	}
	ns, metadata, err := bundleNamespace(root, scan)
	if err != nil {
		return bundleReason(err)
	}
	scan.evidence["go_namespace"] = ns
	report["approved_directory_metadata"] = metadata
	return ""
}

// A subtree lease protects descendants, but taking a child handle first can
// prevent its acquisition. Bind only the outermost physical search directories.
func bundleNamespace(root string, scan *bundleScan) (object, []object, error) {
	survey := mapValue(scan.evidence["survey"])
	trees := []string{root}
	for _, d := range maps(survey["directories"]) {
		trees = append(trees, value(d["path"]))
	}
	locks := filepath.Join(filepath.Dir(root), "shared-skill-mutation-locks")
	writerTree := []object{}
	if _, err := os.Lstat(locks); err == nil {
		trees = append(trees, locks)
		// bundleTransition accepts only pending/<key>/ with empty leaves.
		queue := []string{locks}
		for len(queue) != 0 {
			p := queue[0]
			queue = queue[1:]
			names, err := bundleNames(p)
			if err != nil || len(writerTree)+len(queue)+len(names) >= entryBudget {
				return nil, nil, errors.New("bundle_writer_namespace_unverified")
			}
			_, id, err := plain(p)
			if err != nil {
				return nil, nil, err
			}
			writerTree = append(writerTree, object{"path": p, "identity": jsonID(id), "entries": names})
			for _, name := range names {
				queue = append(queue, filepath.Join(p, name))
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, err
	}
	anchors := object{}
	metadata := object{}
	bind := func(path string, parentsOnly bool) error {
		p, err := checkedRoot(path)
		if err != nil || p != path {
			return errors.New("bundle_guard_directory_unverified")
		}
		_, id, err := plain(p)
		if err != nil {
			return err
		}
		if old := anchors[p]; old != nil && !eq(old, jsonID(id)) {
			return errors.New("bundle_guard_directory_changed")
		}
		anchors[p] = jsonID(id)
		if !parentsOnly {
			metadata[p] = jsonID(id)
		}
		return nil
	}
	for _, kind := range []string{"pointers", "manifests"} {
		for path := range mapValue(survey[kind]) {
			if err := bind(filepath.Dir(path), true); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := bind(filepath.Join(root, ".versions"), false); err != nil {
		return nil, nil, err
	}
	membership := []string{}
	selected := map[fileKey]bool{}
	trees = sortedSet(trees)
	sort.SliceStable(trees, func(i, j int) bool { return len(trees[i]) < len(trees[j]) })
	for _, path := range trees {
		if path == filepath.Dir(path) || hostfs.Local(path) != path {
			return nil, nil, errors.New("bundle_guard_directory_unverified")
		}
		covered := false
		for _, p := range bundleParents(path) {
			k, err := bundleKey(p)
			if err != nil {
				return nil, nil, err
			}
			if selected[k] {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		if err := bind(filepath.Dir(path), false); err != nil {
			return nil, nil, err
		}
		if err := bind(path, false); err != nil {
			return nil, nil, err
		}
		key, err := bundleKey(path)
		if err != nil {
			return nil, nil, err
		}
		selected[key] = true
		membership = append(membership, path)
	}
	// Reserve the first missing component. It may be a brand or an Agent
	// home above several potential skills directories and sidecar manifests.
	candidates, err := bundleCandidates(root)
	if err != nil {
		return nil, nil, err
	}
	slots := []string{locks}
	for _, path := range candidates {
		slots = append(slots, path, filepath.Join(filepath.Dir(path), "skills.json"))
	}
	for path := range mapValue(survey["manifest_slots"]) {
		slots = append(slots, path)
	}
	absent := []string{}
	for _, path := range sortedSet(slots) {
		if hostfs.Local(path) != path {
			return nil, nil, errors.New("bundle_guard_directory_unverified")
		}
		p := path
		for {
			_, err := os.Lstat(p)
			if err == nil {
				break
			}
			if !os.IsNotExist(err) || filepath.Dir(p) == p {
				return nil, nil, err
			}
			p = filepath.Dir(p)
		}
		if path == p {
			continue
		}
		if err := bind(p, false); err != nil {
			return nil, nil, err
		}
		for filepath.Dir(path) != p {
			path = filepath.Dir(path)
		}
		absent = append(absent, path)
	}
	paths := []string{}
	for p := range metadata {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	approved := []object{}
	for _, p := range paths {
		approved = append(approved, object{"path": p, "identity": metadata[p], "reason": "NTFS membership and directory timestamps, including rollback"})
	}
	return object{"membership": membership, "absent": sortedSet(absent), "anchors": anchors, "writer_tree": writerTree}, approved, nil
}
