package frontrecords

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// discoverFallbackDirs in the Windows launcher hashes the original spelling
// of USERPROFILE in UTF-16. The merge marker instead hashes the normalized
// source path. Neither the marker nor a matching UUID grants write authority.
const buddyLegacyBase = "C:\\WorkBuddy-env"

func buddyLauncherHash(s string) string {
	var n uint32
	for _, unit := range utf16.Encode([]rune(s)) {
		n = (31*n + uint32(unit)) & 0x7fffffff
	}
	return strconv.FormatUint(uint64(n), 16)
}

func buddyCandidates() (doc, error) {
	account := strings.TrimSpace(os.Getenv("WORKBUDDY_ORIGINAL_USERPROFILE"))
	if account == "" {
		account = os.Getenv("USERPROFILE")
	}
	brand := strings.TrimSpace(os.Getenv("WORKBUDDY_BRAND_NAME"))
	if brand == "" {
		brand = "WorkBuddy"
	}
	program := os.Getenv("PROGRAMDATA")
	if program == "" {
		program = "C:\\ProgramData"
	}
	if hostfs.Local(account) == "" || hostfs.Local(program) == "" || !filepath.IsLocal(brand) ||
		filepath.Base(brand) != brand || brand == "." || strings.Contains(brand, ":") {
		return nil, errors.New("workbuddy_launcher_identity_unverified")
	}
	hash := buddyLauncherHash(account)
	paths := []string{filepath.Join(program, brand, "users", hash, ".workbuddy"), filepath.Join(buddyLegacyBase, hash, ".workbuddy")}
	if home := os.Getenv("WORKBUDDY_FALLBACK_HOME"); home != "" {
		if hostfs.Local(home) == "" {
			return nil, errors.New("workbuddy_fallback_home_unverified")
		}
		paths = append(paths, filepath.Join(home, ".workbuddy"))
	}
	if stale := os.Getenv("WORKBUDDY_STALE_FALLBACK_CONFIG_DIR"); stale != "" {
		if hostfs.Local(stale) == "" {
			return nil, errors.New("workbuddy_stale_fallback_unverified")
		}
		paths = append(paths, filepath.Clean(stale))
	}
	// The launcher's 31-bit directory hash can collide across profiles.
	// Bind the actual input independently, without publishing the account path.
	return doc{"account_sha256": sha([]byte(account)), "candidate_paths": paths}, nil
}

// A new database or projects tree can be enough to activate an otherwise
// dormant source. Claim the earliest missing directory, not just its leaves.
func buddyAbsent(path string) (string, error) {
	for {
		v := hostfs.NewProbe().Inspect(path, "WorkBuddy startup source", "dir")
		if v.Info != nil {
			return "", nil
		}
		if v.Status != "missing" || filepath.Dir(path) == path {
			return "", errors.New("workbuddy_fallback_path_unverified")
		}
		parent := filepath.Dir(path)
		if hostfs.NewProbe().Inspect(parent, "WorkBuddy startup parent", "dir").Info != nil {
			return path, nil
		}
		path = parent
	}
}

// The history migration reads this legacy database before looking for any
// extension transcripts. A missing transcript does not rule out a row upsert.
func buddyLegacyHistory() (string, string, error) {
	base := strings.TrimSpace(os.Getenv("APPDATA"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || hostfs.Local(home) == "" {
			return "", "", errors.New("workbuddy_legacy_history_location_unverified")
		}
		base = filepath.Join(home, "AppData", "Roaming")
	}
	if hostfs.Local(base) == "" {
		return "", "", errors.New("workbuddy_legacy_history_location_unverified")
	}
	path := filepath.Join(base, "WorkBuddy", "codebuddy-sessions.vscdb")
	if hostfs.NewProbe().Entry(path).Status != "missing" {
		return "", "", errors.New("workbuddy_legacy_history_source_unqualified")
	}
	absent, err := buddyAbsent(path)
	if err != nil || absent == "" {
		return "", "", errors.New("workbuddy_legacy_history_absence_unverified")
	}
	return path, absent, nil
}

func buddyLauncher(roots []string) (doc, error) {
	if len(roots) == 0 || len(roots) > 5 || !strings.EqualFold(filepath.Clean(os.Getenv("WORKBUDDY_CONFIG_DIR")), roots[0]) {
		return nil, errors.New("workbuddy_primary_launch_profile_unverified")
	}
	launcher, err := buddyCandidates()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{strings.ToLower(roots[0]): true}
	active := []string{roots[0]}
	missing := map[string]bool{}
	for _, path := range launcher["candidate_paths"].([]string) {
		key := strings.ToLower(path)
		if seen[key] {
			continue
		}
		seen[key] = true
		absent, err := buddyAbsent(path)
		if err != nil {
			return nil, err
		}
		if absent != "" {
			missing[absent] = true
			continue
		}
		// Never open an external database based on a launcher hint alone.
		index := slices.IndexFunc(roots, func(root string) bool { return strings.EqualFold(root, path) })
		if index < 1 {
			return nil, errors.New("workbuddy_fallback_root_requires_explicit_selection")
		}
		active = append(active, roots[index])
	}
	if len(active) != len(roots) {
		return nil, errors.New("workbuddy_fallback_root_not_bound_to_launcher")
	}
	for _, root := range roots {
		if hostfs.Local(root) == "" || root == filepath.Dir(root) || !outsideRoot(os.TempDir(), root) {
			return nil, errors.New("workbuddy_unsafe_root")
		}
		for _, other := range roots {
			if other != root && !outsideRoot(root, other) {
				return nil, errors.New("workbuddy_overlapping_roots")
			}
		}
	}
	launcher["active_roots"], launcher["absent_paths"] = active, sorted(missing)
	return launcher, nil
}

func buddyCheckMarker(path, root string, roots []string) error {
	raw, err := ordinaryBytes(path, 8192)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if len(lines) != 9 || lines[7] != "by=win32-fallback-data-migration" || lines[8] != "" ||
		!strings.EqualFold(lines[1], "target="+root) || root != roots[0] {
		return errors.New("workbuddy_fallback_marker_unqualified")
	}
	for _, source := range roots[1:] {
		normalized := strings.ToLower(filepath.ToSlash(source))
		if strings.EqualFold(lines[0], "source="+source) && filepath.Base(path) == ".fallback-merged-"+buddyLauncherHash(normalized) {
			return nil
		}
	}
	return errors.New("workbuddy_fallback_marker_source_unapproved")
}
