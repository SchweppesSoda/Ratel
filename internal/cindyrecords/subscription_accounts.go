package cindyrecords

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const subscriptionRegistryLimit = 8 << 20

var legacyProviderID = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)
var linkedAccountKey = regexp.MustCompile(`^[a-f0-9]{64}$`)

func cindyOwnerDigest(n namespace) string {
	return legacy.CindyOwnerDigest(n.db)
}

// Keep the decoded registry in memory. Only its path, physical identity and
// digest enter a plan or report.
func subscriptionFile(n namespace, owner string) (doc, doc, error) {
	evidence := doc{}
	if owner == "" {
		return nil, evidence, nil
	}
	path := filepath.Join(n.root, "owners", owner[:20], "subscription-accounts.json")
	evidence["path"] = path
	obs := hostfs.NewProbe().Inspect(path, "Cindy", "file")
	if obs.Status == "missing" {
		evidence["absent"] = true
		return nil, evidence, nil
	}
	if obs.Info == nil {
		return nil, nil, bad("cindy_joint_account_registry_unqualified")
	}
	id, err := cindyID(path, "file")
	if err != nil {
		return nil, nil, err
	}
	raw, err := hostfs.ReadMetadata(path, obs.Info, subscriptionRegistryLimit)
	if err != nil {
		return nil, nil, err
	}
	v, err := hostfs.DecodeJSON(raw)
	data := cindyObj(v)
	if err != nil || data == nil {
		return nil, nil, bad("cindy_joint_account_registry_unqualified")
	}
	evidence["identity"], evidence["sha256"] = id, sum(raw)
	return data, evidence, nil
}

func ownedAccount(id, digest string) bool {
	suffix, ok := strings.CutPrefix(id, "cindy-"+digest[:12]+"-")
	return ok && cindyThreadID.MatchString(suffix)
}

// Cindy gives a linked login precedence over a removed Claude directory or
// a legacy Codex provider alias. Use these facts only for a historical
// native-ID binding, never to attribute a task by its current login.
func subscriptionDirectories(n namespace, owner, provider string, pool doc) (map[string]string, error) {
	dirs := map[string]string{}
	if provider == "openai" {
		aliases := cindyObj(pool["legacyCodexAccounts"])
		if _, exists := pool["legacyCodexAccounts"]; exists && (aliases == nil || len(aliases) > 512) {
			return nil, bad("cindy_joint_legacy_account_unqualified")
		}
		for alias, raw := range aliases {
			id := str(raw)
			if !ownedAccount(id, owner) || !legacyProviderID.MatchString(alias) || alias == "openai" || !filepath.IsLocal(alias) || dirs[id] != "" {
				return nil, bad("cindy_joint_legacy_account_unqualified")
			}
			dirs[id] = filepath.Join(n.root, "codex-accounts", owner, alias)
		}
	} else {
		removed := cindyObj(pool["removedClaudeHistoryDirectories"])
		if _, exists := pool["removedClaudeHistoryDirectories"]; exists && removed == nil {
			return nil, bad("cindy_claude_history_directory_unqualified")
		}
		for id, raw := range removed {
			path := hostfs.Local(str(raw))
			if !ownedAccount(id, owner) || path == "" {
				return nil, bad("cindy_claude_history_directory_unqualified")
			}
			dirs[id] = path
		}
	}
	accounts, ok := pool["accounts"].([]any)
	if pool != nil && (!ok || len(accounts) > 32) {
		return nil, bad("cindy_joint_account_registry_unqualified")
	}
	seen := map[string]bool{}
	for _, raw := range accounts {
		account := cindyObj(raw)
		id := str(account["id"])
		if seen[id] || (id != "default" && !ownedAccount(id, owner)) {
			return nil, bad("cindy_joint_native_account_unqualified")
		}
		seen[id] = true
		if id == "default" || account["linkedLogin"] == nil {
			continue
		}
		link := cindyObj(account["linkedLogin"])
		dir := hostfs.Local(str(link["directory"]))
		if dir == "" || strings.TrimSpace(str(link["identity"])) == "" ||
			(provider == "openai" && !linkedAccountKey.MatchString(str(link["accountKey"]))) {
			return nil, bad("cindy_joint_linked_login_unqualified")
		}
		dirs[id] = dir
	}
	return dirs, nil
}

func cindyAccounts(n namespace) (map[string]string, doc, error) {
	return subscriptionHomes(n, "openai")
}

func claudeAccounts(n namespace) (map[string]string, doc, error) {
	profile := strings.ToLower(filepath.Base(n.root))
	if profile != "cindy" && profile != "cindyglobal" {
		return nil, nil, bad("cindy_claude_profile_unqualified")
	}
	return subscriptionHomes(n, "anthropic")
}

func subscriptionHomes(n namespace, provider string) (map[string]string, doc, error) {
	owner := cindyOwnerDigest(n)
	data, evidence, err := subscriptionFile(n, owner)
	if err != nil {
		return nil, nil, err
	}
	homes := map[string]string{}
	user, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	systemHome := filepath.Join(user, ".codex")
	if provider == "anthropic" {
		systemHome = filepath.Join(user, ".claude")
		homes[""], evidence["claude_default"] = systemHome, systemHome
	} else if owner != "" {
		homes[""] = filepath.Join(n.root, "codex-home")
	}
	if data == nil {
		return homes, evidence, nil
	}
	bindings, pools := cindyObj(data["bindings"]), cindyObj(data["pools"])
	pool := cindyObj(pools[provider])
	_, hasBindings := data["bindings"]
	_, hasPools := data["pools"]
	_, hasPool := pools[provider]
	if (hasBindings && bindings == nil) || (hasPools && pools == nil) || (hasPool && pool == nil) {
		return nil, nil, bad("cindy_joint_account_registry_unqualified")
	}
	dirs, err := subscriptionDirectories(n, owner, provider, pool)
	if err != nil {
		return nil, nil, err
	}
	defaultHome := systemHome
	if provider == "openai" {
		legacyDefault, ok := pool["legacyCodexDefault"].(bool)
		if _, exists := pool["legacyCodexDefault"]; exists && !ok {
			return nil, nil, bad("cindy_joint_account_registry_unqualified")
		}
		switch {
		case pool == nil:
			// Cindy consults authentication state without a persisted pool.
			// Neither a login nor the caller's selected home proves ownership.
			defaultHome = ""
		case legacyDefault:
			defaultHome = filepath.Join(n.root, "codex-home")
		}
	}
	bound := map[string]string{}
	for key, raw := range bindings {
		entry := cindyObj(raw)
		id, ok := strings.CutPrefix(key, provider+":native:")
		if !ok {
			id, ok = strings.CutPrefix(key, "native:")
			if !ok || entry["providerId"] != provider {
				continue
			}
		}
		account := str(entry["accountId"])
		if id == "" || len(key) > 256 || entry["providerId"] != provider || (account != "default" && !ownedAccount(account, owner)) {
			return nil, nil, bad("cindy_joint_native_account_unqualified")
		}
		if previous, ok := bound[id]; ok && previous != account {
			return nil, nil, bad("cindy_joint_ambiguous_native_account")
		}
		bound[id] = account
		switch {
		case account == "default":
			homes[id] = defaultHome
		case dirs[account] != "":
			homes[id] = dirs[account]
		default:
			homes[id] = systemHome + "-" + account
		}
	}
	return homes, evidence, nil
}

func cindyHomeMatches(accounts map[string]string, id, root string) bool {
	path, bound := accounts[id]
	if !bound {
		path, bound = accounts[""]
	}
	return !bound || cindyPathMatches(path, root, "dir")
}

// Allow alternate Windows case or an extended local spelling only for the
// same physical object. Other accounts and remote paths are never probed.
func cindyPathMatches(path, want, kind string) bool {
	if path == "" || want == "" {
		return false
	}
	if path == want {
		return true
	}
	path, want = hostfs.Local(path), hostfs.Local(want)
	if path == "" || want == "" {
		return false
	}
	path, want = strings.TrimPrefix(path, `\\?\`), strings.TrimPrefix(want, `\\?\`)
	if legacy.PathSpelling(path) != legacy.PathSpelling(want) {
		return false
	}
	probe := hostfs.NewProbe()
	a, b := probe.Inspect(path, "Cindy", kind), probe.Inspect(want, "Cindy", kind)
	return a.Info != nil && b.Info != nil && os.SameFile(a.Info, b.Info)
}
