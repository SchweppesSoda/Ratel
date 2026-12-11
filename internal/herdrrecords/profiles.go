package herdrrecords

import "github.com/SchweppesSoda/Ratel/internal/hostfs"

// Herdr names a pipe using the original locator. Normalizing the path is
// sufficient to read the file, but loses the distinct runtime observation.
func profileLocators(roots []string, options map[string][]string) []string {
	if explicit := options["herdr_root"]; len(explicit) > 0 {
		var locators []string
		for _, raw := range explicit {
			locators = unique(locators, raw)
		}
		return locators
	}
	locators := make([]string, 0, len(roots))
	for _, root := range roots {
		locators = append(locators, rawRootFor(root, options))
	}
	return locators
}

type issueIdentity struct {
	root, source, message string
	blocking              bool
}

func (i *inventory) collectProfiles(roots []string, options map[string][]string, inspect bool) map[string][]doc {
	owners := map[string][]doc{}
	seen := map[issueIdentity]bool{}
	for _, raw := range profileLocators(roots, options) {
		root := hostfs.Local(raw)
		one := inventory{errors: []doc{}, owners: map[string]doc{}}
		one.profile(root, inspect, raw)
		i.refs = append(i.refs, one.refs...)
		for _, d := range one.errors {
			key := issueIdentity{text(d["profile_root"]), text(d["source"]), text(d["message"]), d["blocks_inventory"] == true}
			if !seen[key] {
				i.errors = append(i.errors, d)
				seen[key] = true
			}
		}
		if owner, ok := one.owners[root]; ok {
			owners[root] = append(owners[root], owner)
			i.owners[root] = owner
		}
	}
	return owners
}

// The shared renderer selects and sorts physical roots. Return one runtime
// observation per explicitly known spelling of each selected root.
func expandRuntimeOwners(result any, owners map[string][]doc) {
	report, ok := result.(doc)
	if !ok {
		return
	}
	selected, ok := report["client_ownership"].([]doc)
	if !ok {
		return
	}
	rows := []doc{}
	for _, owner := range selected {
		all := owners[text(owner["owner_process_root"])]
		if len(all) == 0 {
			rows = append(rows, owner)
		} else {
			rows = append(rows, all...)
		}
	}
	report["client_ownership"] = rows
}
