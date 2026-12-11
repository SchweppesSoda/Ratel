package maintenance

import (
	"errors"
	"os"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func (o *operation) hasBundleGroup() bool {
	return o.client == "cindy" && mapValue(o.evidence["bundle_evidence"])["go_namespace"] != nil
}

func (o *operation) checkBundle() error {
	old := mapValue(o.evidence["bundle_evidence"])
	if old == nil || !isBundle(profile{o.client, o.root, ""}, stringValues(o.scope["categories"])) {
		return errors.New("bundle_plan_evidence_invalid")
	}
	selected := []string{}
	for _, change := range o.changes {
		if change["category"] == bundleCategory {
			path := value(mapValue(change["evidence"])["path"])
			name := strings.TrimPrefix(path, ".versions/")
			if path == name || !bundleVersion.MatchString(name) {
				return errors.New("bundle_plan_evidence_invalid")
			}
			selected = append(selected, name)
		}
	}
	scan, e := readBundles(o.root, stringValues(o.scope["consumer_roots"]), stringValues(o.scope["excluded_paths"]), nil, selected, true)
	if e != nil {
		return e
	}
	current := scan.evidence
	for _, s := range stringValues(current["versions"]) {
		if !contains(stringValues(old["versions"]), s) {
			return errors.New("bundle_version_membership_changed")
		}
	}
	for _, s := range stringValues(old["versions"]) {
		if !contains(selected, s) && !contains(stringValues(current["versions"]), s) {
			return errors.New("bundle_version_membership_changed")
		}
	}
	for _, k := range []string{"versions_identity", "manifest", "active", "known_consumer_roots", "writer_locks"} {
		if !eq(old[k], current[k]) {
			return errors.New("bundle_frozen_installation_changed")
		}
	}
	frozenSurvey, now := mapValue(old["survey"]), mapValue(current["survey"])
	for _, pair := range [][2]string{{"roots", "bundle_consumer_roots_changed"}, {"manifest_slots", "bundle_discovery_manifest_slots_changed"}, {"pointers", "bundle_reference_changed"}, {"manifests", "bundle_discovery_manifest_changed"}, {"directories", "bundle_consumer_directory_changed"}, {"references", "bundle_consumer_references_changed"}} {
		if !eq(frozenSurvey[pair[0]], now[pair[0]]) {
			return errors.New(pair[1])
		}
	}
	if frozen, yes := old["go_retained_trees"]; yes && !eq(frozen, scan.retained) {
		return errors.New("bundle_retained_tree_changed")
	}
	if old["go_namespace"] != nil {
		ns, metadata, err := bundleNamespace(o.root, scan)
		if err != nil || !eq(ns, old["go_namespace"]) || !eq(metadata, o.scope["approved_directory_metadata"]) {
			return errors.New("bundle_namespace_changed")
		}
	}
	for _, v := range scan.retained {
		if mapValue(v)["unqualified"] != nil {
			return errors.New("bundle_retained_tree_unverified")
		}
	}
	return nil
}

func (o *operation) bundleDirectories() ([]string, error) {
	remaining := []string{}
	for _, change := range o.changes {
		if change["category"] != bundleCategory {
			continue
		}
		for _, d := range maps(mapValue(change["evidence"])["directories"]) {
			rel := value(d["path"])
			path, e := checked(o.root, rel)
			if e != nil {
				return nil, e
			}
			_, id, e := plain(path)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return nil, e
			}
			found, e := bundleNames(path)
			if e != nil {
				return nil, e
			}
			if !eq(d["identity"], jsonID(id)) {
				return nil, errors.New("bundle_residual_directory_changed")
			}
			for _, s := range found {
				if !contains(stringValues(d["entries"]), s) {
					return nil, errors.New("bundle_residual_directory_changed")
				}
			}
			remaining = append(remaining, rel)
		}
	}
	return remaining, nil
}

func (o *operation) validateBundlePlan() error {
	if e := o.checkDependencies(); e != nil {
		return e
	}
	opts := map[string][]string{"consumer_root": stringValues(o.scope["consumer_roots"]), "exclude_path": stringValues(o.scope["excluded_paths"]), "discard_diagnostic": stringValues(o.scope["discard_diagnostics"])}
	frozen, e := frozenProfile(profile{o.client, o.root, ""}, stringValues(o.scope["categories"]), o.cutoff, opts)
	if e != nil {
		return e
	}
	if !eq(frozen.report, o.evidence) {
		return errors.New("maintenance_frozen_scope_changed")
	}
	return nil
}

func (o *operation) executeBundle(mark legacy.Checkpoint) (legacy.BatchResult, error) {
	if e := o.validateBundlePlan(); e != nil {
		return o.outcome(nil, nil, "blocked", opError(e), false), nil
	}
	if len(o.changes) == 0 && len(o.files) == 0 {
		if e := mark(o.action, "verified", false); e != nil {
			return o.outcome(nil, nil, "blocked", opError(e), false), nil
		}
		return o.outcome([]string{}, nil, "complete", "", false), nil
	}
	why := value(mapValue(o.evidence["bundle_evidence"])["go_write_boundary"])
	if why == "" {
		why = "bundle_mixed_maintenance_scope_unverified"
	}
	return o.outcome(nil, nil, "blocked", why, false), nil
}
