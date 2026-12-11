package herdrrecords

import (
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

var recoveryName = regexp.MustCompile(`^session-([0-9]{39})-[0-9]+-[0-9]+\.json$`)
var sessionName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

const maxEpoch = "340282366920938463463374607431768211455"
const maxSnapshotBytes = 4 << 20

func localLocator(path string) bool {
	if path == "" || strings.ContainsRune(path, 0) {
		return false
	}
	if runtime.GOOS != "windows" {
		return strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//")
	}
	p := strings.TrimPrefix(path, `\\?\`)
	return len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}
func rootsFor(o map[string][]string) ([]string, string) {
	explicit := o["herdr_root"]
	if len(explicit) > 0 {
		var paths []string
		for _, raw := range explicit {
			p := hostfs.Local(raw)
			if p == "" {
				return nil, "herdr_local_path_unproven"
			}
			paths = unique(paths, p)
		}
		return paths, ""
	}
	base, found := os.LookupEnv("XDG_CONFIG_HOME")
	if !found && runtime.GOOS == "windows" {
		if arg := last(o, "appdata"); arg != "" {
			base, found = arg, true
		} else {
			base, found = os.LookupEnv("APPDATA")
		}
		if !found {
			if h, exists := os.LookupEnv("USERPROFILE"); exists {
				if hostfs.Local(h) == "" {
					return nil, "herdr_environment_root_unproven"
				}
				base, found = filepath.Join(h, "AppData", "Roaming"), true
			}
		}
	}
	if !found {
		if h, exists := os.LookupEnv("HOME"); exists {
			if hostfs.Local(h) == "" {
				return nil, "herdr_environment_root_unproven"
			}
			base = filepath.Join(h, ".config")
		} else {
			base = os.TempDir()
		}
	}
	base = hostfs.Local(base)
	if base == "" {
		return nil, "herdr_environment_root_unproven"
	}
	var paths []string
	for _, name := range []string{"herdr", "herdr-dev"} {
		p := filepath.Join(base, name)
		if hostfs.NewProbe().Entry(p).Status != "missing" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		paths = []string{filepath.Join(base, "herdr")}
	}
	return paths, ""
}

type sourceRef struct {
	root, source, canonical, session, role string
	item                                   observation
	complete                               bool
	liveNamespace                          string
}
type inventory struct {
	refs   []sourceRef
	errors []doc
	owners map[string]doc
}

func (i *inventory) issue(root, path, code string, blocking bool) {
	d := doc{"source": "herdr-discovery", "message": code, "error_type": "HerdrInventoryIncomplete", "blocks_delete": true, "blocks_inventory": blocking}
	if root != "" {
		d["profile_root"] = root
	}
	if path != "" {
		d["source"] = path
		d["database"] = path
	}
	i.errors = append(i.errors, d)
}
func directory(path, unavailable string) (os.FileInfo, string) {
	v := hostfs.NewProbe().Inspect(path, "herdr", "dir")
	switch v.Status {
	case "present":
		return v.Info, ""
	case "missing":
		return nil, "missing"
	case "redirected", "unexpected_type":
		return nil, "herdr_directory_redirected"
	}
	return nil, unavailable
}
func entries(path, unavailable string) ([]string, string) {
	_, code := directory(path, unavailable)
	if code != "" {
		return nil, code
	}
	probe := hostfs.NewProbe()
	names := probe.Children(path, "herdr", 256)
	for _, issue := range probe.Issues {
		switch issue.Code {
		case "directory_changed":
			return nil, "herdr_directory_changed"
		case "directory_budget_exceeded":
			return nil, "herdr_directory_limit_exceeded"
		case "redirected", "unexpected_type":
			return nil, "herdr_directory_redirected"
		default:
			return nil, unavailable
		}
	}
	sort.Strings(names)
	return names, ""
}
func snapshotFile(path string) ([]observation, []string, string) {
	if _, code := directory(filepath.Dir(path), ""); code == "herdr_directory_redirected" {
		return nil, []string{code}, ""
	}
	v := hostfs.NewProbe().Inspect(path, "herdr", "file")
	if v.Info == nil {
		if v.Status == "redirected" || v.Status == "unexpected_type" {
			return nil, []string{"herdr_metadata_file_redirected"}, ""
		}
		return nil, []string{"snapshot_unavailable_or_invalid"}, ""
	}
	if v.Info.Size() > maxSnapshotBytes {
		return nil, []string{"snapshot_size_limit_exceeded"}, ""
	}
	raw, e := hostfs.ReadMetadata(path, v.Info, maxSnapshotBytes)
	if e != nil {
		if strings.Contains(e.Error(), "link identity") {
			return nil, []string{"herdr_metadata_file_aliased"}, ""
		}
		if strings.Contains(e.Error(), "changed") {
			return nil, []string{"snapshot_file_changed"}, ""
		}
		return nil, []string{"snapshot_unavailable_or_invalid"}, ""
	}
	actual, e := legacy.PhysicalPath(path)
	if e != nil {
		return nil, []string{"snapshot_file_changed"}, ""
	}
	after := hostfs.NewProbe().Inspect(path, "herdr", "file")
	if after.Info == nil || !os.SameFile(v.Info, after.Info) || after.Info.Size() != v.Info.Size() || !after.Info.ModTime().Equal(v.Info.ModTime()) {
		return nil, []string{"snapshot_file_changed"}, ""
	}
	items, codes := parse(raw)
	return items, codes, actual
}
func (i *inventory) read(root, path, session, role string) int {
	observations, codes, canonical := snapshotFile(path)
	for _, code := range codes {
		i.issue(root, path, code, true)
	}
	for _, a := range observations {
		i.refs = append(i.refs, sourceRef{root, path, canonical, session, role, a, a.supported && len(codes) == 0, ""})
	}
	return len(observations)
}
func (i *inventory) session(root, dir, name string) int {
	n := i.read(root, filepath.Join(dir, "session.json"), name, "current")
	for _, sub := range []string{"session-snapshots", "session-backups"} {
		path := filepath.Join(dir, sub)
		files, code := entries(path, "recovery_inventory_unavailable")
		if code != "" {
			if code != "missing" {
				i.issue(root, path, code, true)
			}
			continue
		}
		for _, file := range files {
			basename := filepath.Base(file)
			if strings.HasSuffix(basename, ".pending") {
				continue
			}
			m := recoveryName.FindStringSubmatch(basename)
			if m == nil || m[1] > maxEpoch {
				i.issue(root, file, "recovery_filename_not_covered", true)
				continue
			}
			i.read(root, file, name, "restore")
		}
	}
	return n
}

type persistedSession struct {
	dir, name string
	count     int
}

func (i *inventory) profile(root string, inspect bool, rawRoot string) {
	code := "live_metadata_not_probed"
	if inspect {
		code = "runtime_writer_coverage_unknown"
	}
	start := len(i.errors)
	i.issue(root, root, code, false)
	var sessions []persistedSession
	if _, code := directory(root, "profile_unavailable"); code != "" {
		if code == "missing" {
			code = "profile_unavailable"
		}
		i.issue(root, filepath.Join(root, "session.json"), code, true)
	} else {
		sessions = append(sessions, persistedSession{root, "default", i.session(root, root, "default")})
		path := filepath.Join(root, "sessions")
		names, code := entries(path, "session_inventory_unavailable")
		if code != "" && code != "missing" {
			i.issue(root, path, code, true)
		}
		for _, child := range names {
			n := filepath.Base(child)
			v := hostfs.NewProbe().Entry(child)
			if v.Info != nil && v.Info.Mode().IsRegular() {
				continue
			}
			if !sessionName.MatchString(n) || n == "." || n == ".." || n == "default" {
				i.issue(root, child, "session_name_not_covered", true)
				continue
			}
			if _, c := directory(child, "session_directory_unavailable"); c != "" {
				if c == "missing" {
					c = "session_directory_unavailable"
				}
				i.issue(root, child, c, true)
				continue
			}
			sessions = append(sessions, persistedSession{child, n, i.session(root, child, n)})
		}
	}
	if inspect {
		i.inspect(root, sessions, start, rawRoot)
	}
}
