package cindyrecords

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Earlier writers treated xdt-maker-<owner>.db as ownerless. Such a plan
// can verify its frozen image but contains no approval for the owner's registry.
func historicalXDTRegistry(database string, accounts doc) bool {
	return accounts != nil && accounts["path"] == nil &&
		strings.HasPrefix(filepath.Base(database), "xdt-maker-") && cindyOwnerDigest(namespace{db: database}) != ""
}

// A committed operation binds the registry file that its approval actually
// reviewed. Today's account selection cannot reassign that operation.
func frozenCindyRegistry(n namespace, o options, frozen doc) (doc, error) {
	current := doc{}
	if explicitClaude(o) {
		home := str(frozen["claude_default"])
		if home == "" || hostfs.Local(home) != home {
			return nil, bad("cindy_joint_account_registry_unqualified")
		}
		current["claude_default"] = home
	}
	path := str(frozen["path"])
	if path == "" {
		if cindyOwnerDigest(n) != "" && !historicalXDTRegistry(n.db, frozen) {
			return nil, bad("cindy_joint_account_registry_unqualified")
		}
		return current, nil
	}
	if hostfs.Local(path) != path || filepath.Clean(path) != path ||
		filepath.Dir(filepath.Dir(path)) != filepath.Join(n.root, "owners") || filepath.Base(path) != "subscription-accounts.json" {
		return nil, bad("cindy_joint_account_registry_unqualified")
	}
	current["path"] = path
	obs := hostfs.NewProbe().Inspect(path, "Cindy", "file")
	if obs.Status == "missing" {
		current["absent"] = true
		return current, nil
	}
	if obs.Status != "present" || obs.Info == nil {
		return nil, bad("cindy_joint_account_registry_unqualified")
	}
	id, err := cindyID(path, "file")
	if err != nil {
		return nil, err
	}
	raw, err := hostfs.ReadMetadata(path, obs.Info, subscriptionRegistryLimit)
	if err != nil {
		return nil, err
	}
	current["identity"], current["sha256"] = id, sum(raw)
	return current, nil
}

// Project the fresh observation onto the historical read contract without
// changing the frozen document or adopting any new directory for a write.
func compareHistoricalCindyLocations(current, frozen doc) error {
	if _, included := frozen["thread_locations"]; included {
		return nil
	}
	locations := cindyObj(current["thread_locations"])
	if len(locations) == 0 {
		return nil
	}
	for _, raw := range locations {
		if cindyObj(raw)["absent"] != true {
			return bad("cindy_thread_location_outside_original_approval")
		}
	}
	delete(current, "thread_locations")
	if actions, ok := current["actions"].([]doc); ok && len(actions) == 2 {
		delete(actions[1], "thread_location_directory")
	}
	dirs := current["approved_directory_metadata"].([]doc)
	current["approved_directory_metadata"] = slices.DeleteFunc(dirs, func(d doc) bool {
		return d["reason"] == "selected Cindy thread location membership"
	})
	return nil
}

// A legacy approval already covers the profile clock. It can reserve a
// wholly absent codex-accounts entry in that profile. A deeper guard would
// touch another directory that the original approval did not include.
func historicalCindyGuard(o options, f doc) string {
	if _, ok := f["thread_locations"]; ok || !explicitCodex(o) || cindyOwnerDigest(namespace{db: last(o, "cindy_db")}) == "" {
		return ""
	}
	return filepath.Join(last(o, "cindy_root"), "codex-accounts")
}

func checkCindyWriteApproval(o options, f doc) error {
	if historicalXDTRegistry(last(o, "cindy_db"), cindyObj(f["accounts"])) {
		return bad("cindy_joint_fresh_registry_approval_required")
	}
	if path := historicalCindyGuard(o, f); path != "" && hostfs.NewProbe().Inspect(path, "Cindy", "").Status != "missing" {
		return bad("cindy_joint_fresh_location_approval_required")
	}
	return nil
}
