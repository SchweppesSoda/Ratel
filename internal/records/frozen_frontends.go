package records

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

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

// SourceKind describes the discovery route, never historical ownership.
type SourceKind string

const (
	Cindy            SourceKind = "cindy"
	T3               SourceKind = "t3_registry"
	Paseo            SourceKind = "paseo_registry"
	T3Browser        SourceKind = "t3_browser"
	PaseoBrowser     SourceKind = "paseo_browser"
	Orca             SourceKind = "orca"
	Herdr            SourceKind = "herdr"
	ConflictingRoots SourceKind = "conflicting_roots"
)

type FrontendSource struct {
	Path       string
	Kind       SourceKind
	Configured bool
}

// DiscoverFrontendSources keeps distinct consumers visible before deduplication.
// A caller must still prove physical identity and exclude writers independently.
func DiscoverFrontendSources(o map[string][]string, home, client, profile string) ([]FrontendSource, error) {
	// Explicitly supplied frontend bindings are part of approval scope. They
	// cannot be judged by existence of the independently discovered defaults.
	for _, k := range []string{"orca_root", "herdr_root", "herdr_bindings", "paseo_bindings", "paseo_root", "t3code_root", "t3code_bindings", "cindy_root", "cindy_db", "cindy_codex_home", "magpie_bindings", "codex_home", "codex_bin", "workbuddy_root", "qwenwork_root", "qwenwork_sdk_root", "t3code_only", "paseo_only", "orca_controller_only", "cindy_controller_only", "orca_remote_plan", "cindy_remote_plan"} {
		if len(o[k]) > 0 {
			return nil, fmt.Errorf("the %s protection source needs its own adapter", k)
		}
	}
	appdata := first(arg(o, "appdata"), os.Getenv("APPDATA"), filepath.Join(home, "AppData", "Roaming"))
	roaming := appdata
	if runtime.GOOS == "darwin" {
		roaming = filepath.Join(home, "Library", "Application Support")
	}
	if runtime.GOOS == "linux" {
		roaming = first(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	}
	for _, p := range []string{home, appdata, roaming} {
		if hostfs.Local(p) == "" {
			return nil, errors.New("a frontend home is not an absolute local directory")
		}
	}
	// Only an exact match for the participating adapter can be guarded by
	// its transaction. Other clients pointing at the same path still block.
	var sources []FrontendSource
	add := func(owner string, kind SourceKind, path string) {
		if owner == "" || owner != client || profile == "" || norm(path) != norm(profile) {
			sources = append(sources, FrontendSource{Path: path, Kind: kind})
		}
	}
	add("orca", Orca, filepath.Join(home, ".orca"))
	add("orca", Orca, filepath.Join(roaming, "orca"))
	add("t3code", T3, filepath.Join(home, ".t3"))
	add("paseo", Paseo, filepath.Join(home, ".paseo"))
	// A registry transaction never owns a desktop replica.
	add("", T3Browser, filepath.Join(roaming, "T3 Code"))
	add("", T3Browser, filepath.Join(roaming, "t3code-v2"))
	add("", PaseoBrowser, filepath.Join(roaming, "Paseo"))
	for _, base := range []string{appdata, roaming} {
		for _, name := range []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"} {
			add("cindy", Cindy, filepath.Join(base, name))
		}
	}
	herdr := appdata
	if runtime.GOOS != "windows" {
		herdr = filepath.Join(home, ".config")
	}
	if x, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		if hostfs.Local(x) == "" {
			return nil, errors.New("the configured Herdr root cannot be established")
		}
		herdr = x
	}
	add("herdr", Herdr, filepath.Join(herdr, "herdr"))
	add("herdr", Herdr, filepath.Join(herdr, "herdr-dev"))
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		if hostfs.Local(v) == "" {
			return nil, errors.New("the configured Orca daemon home cannot be established")
		}
		add("orca", Orca, filepath.Join(v, "Orca"))
	}
	for _, name := range []string{"PASEO_HOME", "T3CODE_HOME", "ORCA_USER_DATA", "ORCA_USER_DATA_PATH"} {
		if v, ok := os.LookupEnv(name); ok {
			if hostfs.Local(v) == "" {
				return nil, fmt.Errorf("%s is not a proved local frontend path", name)
			}
			if strings.HasPrefix(name, "ORCA_") {
				if client == "orca" && norm(v) == norm(profile) {
					continue
				}
				return nil, fmt.Errorf("%s requires its own explicit protection check", name)
			}
			count := len(sources)
			if name == "PASEO_HOME" {
				add("paseo", Paseo, v)
			} else {
				add("t3code", T3, v)
			}
			if len(sources) > count {
				sources[count].Configured = true
			}
		}
	}
	seen := map[string]int{}
	out := []FrontendSource{}
	for _, src := range sources {
		key := norm(src.Path)
		if key == "" {
			return nil, errors.New("unverified frontend path spelling")
		}
		if i, ok := seen[key]; ok {
			out[i].Configured = out[i].Configured || src.Configured
			if out[i].Kind != src.Kind {
				out[i].Kind = ConflictingRoots
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, src)
	}
	// A shared tools directory may hide a configured subprofile. Its
	// product-specific exception must never cover that second namespace.
	for _, src := range out {
		for dir := filepath.Dir(src.Path); ; dir = filepath.Dir(dir) {
			if i, ok := seen[norm(dir)]; ok {
				out[i].Kind = ConflictingRoots
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
