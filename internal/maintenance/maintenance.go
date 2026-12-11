// Package maintenance measures local client profiles and classifies known artifacts.
package maintenance

import (
	"errors"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var clients = []string{"cindy", "codex", "codex-desktop", "claude", "pi", "t3code", "paseo", "antigravity-cli", "antigravity-desktop", "workbuddy", "orca", "herdr", "qwenwork"}
var categories = []string{"caches", "logs", "backups", "downloads", "runtimes", "skill-bundles"}
var hexOwner = regexp.MustCompile("^[0-9a-f]{16,64}$")
var accountName = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

func last(opts map[string][]string, key string) string {
	v := opts[key]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}
func number(opts map[string][]string, key string, def int) int {
	v := last(opts, key)
	if v == "" {
		return def
	}
	n, e := strconv.Atoi(v)
	if e != nil {
		return -1
	}
	return n
}
func blocked(code string, uncertain bool) (any, int) {
	var flag any = false
	goal := "blocked"
	if uncertain {
		flag = nil
		goal = "unknown"
	}
	return object{"schema_version": "lam.maintenance-result.v1", "command": "maintenance", "goal_status": goal, "goal_satisfied": false, "modified": flag, "mutation_started": flag, "blockers": []object{{"blocker_code": code}}}, 3
}
func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func dir(path string) bool {
	p := hostfs.NewProbe().Inspect(path, "maintenance", "dir")
	return p.Info != nil
}
func defaultProfiles(selected, cats []string) ([]profile, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	j := filepath.Join
	roaming := env("APPDATA", j(home, "AppData", "Roaming"))
	local := env("LOCALAPPDATA", j(home, "AppData", "Local"))
	if runtime.GOOS == "darwin" {
		roaming = j(home, "Library", "Application Support")
	} else if !isWindows {
		roaming = env("XDG_CONFIG_HOME", j(home, ".config"))
	}
	cd := j(home, ".codex")
	roots := map[string][]string{
		"cindy": {j(roaming, "CindyGlobal"), j(roaming, "Cindy"), j(roaming, "CindyDev"), j(roaming, "xdt-maker")},
		"codex": {cd, env("CODEX_HOME", cd)}, "codex-desktop": {j(roaming, "Codex")},
		"claude": {env("CLAUDE_CONFIG_DIR", j(home, ".claude"))}, "pi": {env("PI_CODING_AGENT_DIR", j(home, ".pi", "agent"))},
		"t3code":          {j(roaming, "T3 Code"), j(roaming, "t3code-v2"), env("T3CODE_HOME", j(home, ".t3"))},
		"paseo":           {j(roaming, "Paseo"), env("PASEO_HOME", j(home, ".paseo"))},
		"antigravity-cli": {j(home, ".gemini", "antigravity-cli")}, "antigravity-desktop": {j(roaming, "Antigravity")},
		"workbuddy": {env("WORKBUDDY_CONFIG_DIR", j(home, ".workbuddy")), j(roaming, "WorkBuddy")},
		"orca":      {env("ORCA_USER_DATA_PATH", j(roaming, "orca"))},
		"qwenwork":  {j(roaming, "QwenWorkCN"), j(roaming, "QwenWorkCNDev"), j(roaming, "QwenWorkCNCanary")},
	}
	if contains(selected, "herdr") {
		base, exists := os.LookupEnv("XDG_CONFIG_HOME")
		if !exists {
			switch {
			case isWindows && os.Getenv("APPDATA") != "":
				base = os.Getenv("APPDATA")
			case isWindows && os.Getenv("USERPROFILE") != "":
				base = j(os.Getenv("USERPROFILE"), "AppData", "Roaming")
			case os.Getenv("HOME") != "":
				base = j(os.Getenv("HOME"), ".config")
			default:
				base = os.TempDir()
			}
		}
		if hostfs.Local(base) == "" {
			return nil, errors.New("herdr_root_invalid")
		}
		roots["herdr"] = []string{j(base, "herdr"), j(base, "herdr-dev")}
	}
	if contains(selected, "orca") && hostfs.Local(roots["orca"][0]) == "" {
		return nil, errors.New("orca_environment_root_invalid")
	}
	if isWindows {
		roots["cindy"] = append(roots["cindy"], j(local, "com.xd.cindy.updater"))
		roots["t3code"] = append(roots["t3code"], j(local, "t3code-updater"))
	}
	if contains(cats, "runtimes") {
		roots["claude"] = append(roots["claude"], j(home, ".local"))
		roots["codex-desktop"] = append(roots["codex-desktop"], j(local, "OpenAI", "Codex"), j(local, "Programs", "OpenAI", "Codex"))
	}
	if isWindows && contains(selected, "codex-desktop") && dir(j(local, "Packages")) {
		ss, e := names(j(local, "Packages"), "")
		if e != nil {
			return nil, e
		}
		for _, s := range ss {
			if strings.HasPrefix(strings.ToLower(s), "openai.codex_") {
				roots["codex-desktop"] = append(roots["codex-desktop"], j(local, "Packages", s, "LocalCache"))
			}
		}
	}
	out := []profile{}
	seen := map[profile]bool{}
	add := func(p profile) {
		if !seen[p] {
			out = append(out, p)
			seen[p] = true
		}
	}
	for _, c := range selected {
		for _, root := range roots[c] {
			add(profile{c, root, ""})
		}
	}
	if contains(selected, "cindy") {
		for _, root := range roots["cindy"] {
			if !dir(root) {
				continue
			}
			if p := j(root, "codex-home"); dir(p) {
				add(profile{"codex", p, ""})
			}
			owners, e := names(root, "codex-accounts")
			for _, owner := range owners {
				if !hexOwner.MatchString(owner) {
					continue
				}
				base := "codex-accounts/" + owner
				var ss []string
				ss, e = names(root, base)
				if e != nil {
					break
				}
				for _, s := range ss {
					rel := base + "/" + s
					if accountName.MatchString(s) && dir(j(root, filepath.FromSlash(rel))) && (observed(root, rel+"/config.toml") || observed(root, rel+"/state_5.sqlite")) {
						add(profile{"codex", j(root, filepath.FromSlash(rel)), ""})
					}
				}
			}
			if e != nil {
				add(profile{"codex", j(root, "codex-accounts"), reasonFor(e, "account_discovery")})
			}
		}
		if shared := j(roaming, "Cindy", "shared-system-skills"); contains(cats, "skill-bundles") && dir(shared) {
			add(profile{"cindy", shared, ""})
		}
	}
	return out, nil
}

func Run(words []string, opts map[string][]string) (any, int) {
	if len(words) != 2 {
		return blocked("maintenance_command_invalid", false)
	}
	verb := words[1]
	if verb != "space" && verb != "inventory" {
		return operationCommand(verb, opts)
	}
	client := last(opts, "client")
	roots := opts["root"]
	if len(roots) > 0 && client == "" {
		return blocked("maintenance_explicit_root_requires_client", false)
	}
	days := number(opts, "older_than_days", 14)
	if days < 0 || days > 36500 {
		return blocked("maintenance_retention_invalid", false)
	}
	top := number(opts, "top", 10)
	if verb == "space" && (top < 1 || top > 1000) {
		return blocked("space_top_must_be_between_1_and_1000", false)
	}
	cats := opts["category"]
	if len(cats) == 0 {
		cats = categories
	}
	for _, c := range cats {
		if !contains(categories, c) {
			return blocked("maintenance_scope_invalid", false)
		}
	}
	if client != "" && !contains(clients, client) {
		return blocked("maintenance_scope_invalid", false)
	}
	profiles := []profile{}
	if len(roots) > 0 {
		for _, root := range roots {
			profiles = append(profiles, profile{client, root, ""})
		}
	} else {
		chosen := clients
		if client != "" {
			chosen = []string{client}
		}
		var e error
		profiles, e = defaultProfiles(chosen, cats)
		if e != nil {
			return blocked(e.Error(), false)
		}
	}
	cutoff := time.Now().UnixNano() - int64(days)*86_400_000_000_000
	if verb == "space" {
		return space(profiles, cats, cutoff, top, opts, spaceBudget), 0
	}
	reports := []object{}
	for _, p := range profiles {
		if p.discoveryError != "" {
			reports = append(reports, object{"client": p.client, "root": p.root, "discovery_error": p.discoveryError, "status": "unqualified", "reason": p.discoveryError})
			continue
		}
		r, e := inspect(p, cats, cutoff, opts)
		if e != nil {
			status := "unqualified"
			if errors.Is(e, os.ErrNotExist) {
				status = "not_observed_at_candidate"
			}
			r = object{"client": p.client, "root": p.root, "status": status, "reason": errorName(e)}
		}
		reports = append(reports, r)
	}
	return object{"schema_version": "lam.maintenance-inventory.v1", "profiles": reports, "coverage": "known_defaults_and_environment_or_explicit_profile", "modified": false}, 0
}
