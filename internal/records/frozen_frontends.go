package records

// FreezeFrontendRoots records every independently resolved protection path after
// establishing that none currently contains a frontend needing its own adapter.
func FreezeFrontendRoots(o map[string][]string, home string) ([]string, error) {
	return FreezeOtherFrontendRoots(o, home, "", "")
}

// FreezeOtherFrontendRoots requires every independent protection source to
// be absent. A joint writer separately freezes and locks its own profile.
func FreezeOtherFrontendRoots(o map[string][]string, home, client, profile string) ([]string, error) {
	paths, e := otherProtectionPaths(o, home, client, profile)
	if e != nil {
		return nil, e
	}
	if e = checkProtectionPaths(paths); e != nil {
		return nil, e
	}
	return paths, nil
}

// CheckFrozenFrontendRoots re-observes the original paths even in a resumed
// process whose home and environment no longer point to the same places.
func CheckFrozenFrontendRoots(paths []string) error { return checkProtectionPaths(paths) }
