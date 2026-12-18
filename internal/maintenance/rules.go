package maintenance

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func identity(path string, info os.FileInfo) (fileKey, bool) {
	id, ok := hostfs.Identity(path, info)
	return keyOf(id), ok
}
func (r *review) objectFile(rel string, limit int64) (object, error) {
	b, e := r.read(rel, limit)
	if e != nil {
		return nil, e
	}
	v, e := hostfs.DecodeJSON(b)
	if e != nil {
		return nil, e
	}
	m, ok := v.(object)
	if !ok {
		return nil, errValue
	}
	return m, nil
}
func fields(v object, allowed []string) bool {
	for k := range v {
		if !contains(allowed, k) {
			return false
		}
	}
	return true
}
func integer(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, e := n.Int64()
	return i, e == nil
}
func (r *review) aged(rel string) bool {
	p, e := checked(r.p.root, rel)
	if e != nil {
		return false
	}
	i, e := os.Lstat(p)
	return e == nil && i.ModTime().UnixNano() < r.cutoff
}

var catalogName = regexp.MustCompile(`^[0-9a-f]{16,64}\.json$`)
var usageName = regexp.MustCompile(`^usage-scan-cache-v[0-9]+\.json$`)

func (r *review) catalogs() error {
	if !r.want("caches") {
		return nil
	}
	root := r.p.root
	if r.p.client == "codex" {
		kinds := []string{"codex_apps_tools", "codex_apps_server_info", "codex_app_directory", "remote_plugin_catalog"}
		for _, kind := range kinds {
			base := "cache/" + kind
			ss, e := names(root, base)
			if e != nil {
				return e
			}
			for _, s := range ss {
				rel := base + "/" + s
				var v object
				if catalogName.MatchString(s) {
					v, e = r.objectFile(rel, byteBudget)
				} else {
					e = errValue
				}
				if e == nil {
					version, ok := integer(v["schema_version"])
					good := ok && version == 1
					switch kind {
					case "codex_apps_tools":
						_, list := v["tools"].([]any)
						good = ok && version >= 2 && version <= 4 && list && fields(v, []string{"schema_version", "tools", "tool_list_meta", "discovery_scope"})
					case "codex_apps_server_info":
						_, m := v["server_info"].(object)
						good = good && m && fields(v, []string{"schema_version", "server_info"})
					case "codex_app_directory":
						_, list := v["connectors"].([]any)
						good = good && list && fields(v, []string{"schema_version", "connectors"})
					case "remote_plugin_catalog":
						_, list := v["plugins"].([]any)
						_, t := v["fetched_at"].(string)
						good = good && list && t && fields(v, []string{"schema_version", "fetched_at", "plugins"})
					}
					if !good {
						e = errValue
					}
				}
				if e != nil {
					r.add(rel, "caches", "unqualified", reasonFor(e, "catalog"))
				} else if r.aged(rel) {
					r.add(rel, "caches", "eligible_for_plan", "qualified_discovery_catalog_past_retention")
				} else {
					r.add(rel, "caches", "retain", "recent_discovery_catalog")
				}
			}
		}
		ss, e := names(root, "cache")
		if e != nil {
			return e
		}
		for _, s := range ss {
			if !contains(kinds, s) {
				r.add("cache/"+s, "caches", "retain", "cache_role_unverified_may_contain_selection_or_resume_state")
			}
		}
	}
	if r.p.client == "t3code" {
		ss, e := names(root, "userdata")
		if e != nil {
			return e
		}
		for _, s := range ss {
			if !usageName.MatchString(s) {
				continue
			}
			rel := "userdata/" + s
			v, e := r.objectFile(rel, byteBudget)
			if e == nil {
				version, ok := integer(v["version"])
				_, s1 := v["sources"].(object)
				_, s2 := v["files"].(object)
				_, m1 := v["models"].([]any)
				_, m2 := v["sessions"].([]any)
				if s != "usage-scan-cache-v11.json" || len(v) != 5 || !ok || version != 11 || !s1 || !s2 || !m1 || !m2 {
					e = errValue
				}
			}
			if e != nil {
				r.add(rel, "caches", "unqualified", reasonFor(e, "usage_cache"))
			} else if r.aged(rel) {
				r.add(rel, "caches", "eligible_for_plan", "qualified_usage_scan_cache_past_retention")
			} else {
				r.add(rel, "caches", "retain", "recent_usage_scan_cache")
			}
		}
	}
	return nil
}

var rotated = regexp.MustCompile(`^(agent-\d{4}-\d{2}-\d{2}\.ndjson|[A-Za-z][A-Za-z0-9_-]*\.log\.\d+|[A-Za-z][A-Za-z0-9_-]*[.-]\d{4}-\d{2}-\d{2}\.log|\d{4}-\d{2}-\d{2}\.log)$`)
var day = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
var genericLog = regexp.MustCompile(`^\[?\d{4}-\d{2}-\d{2}[ T][0-9:.+Z-]+\]?\s+\[?(TRACE|DEBUG|INFO|WARN|ERROR|trace|debug|info|warn|error)\]?(\s|:)`)
var sandboxLog = regexp.MustCompile(`^\.sandbox/sandbox\.(\d{4}-\d{2}-\d{2})\.log$`)
var desktopLog = regexp.MustCompile(`^codex-desktop-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}-\d+-t\d+-i\d+-\d{6}-\d+\.log$`)

func pastName(s string, cutoff int64) bool {
	stop := time.Unix(0, cutoff).UTC().Truncate(24 * time.Hour)
	for _, d := range day.FindAllString(s, -1) {
		t, e := time.Parse("2006-01-02", d)
		if e != nil || !t.Before(stop) {
			return false
		}
	}
	return true
}
func header(root, rel string) ([]byte, error) {
	p, e := checked(root, rel)
	if e != nil {
		return nil, e
	}
	i, id, e := plain(p)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, errFrozen
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	same := func(info os.FileInfo) bool {
		return info.Mode().IsRegular() && os.SameFile(info, i) && i.Size() == info.Size() && i.ModTime().Equal(info.ModTime())
	}
	opened, e := f.Stat()
	if e != nil || !same(opened) {
		return nil, errFrozen
	}
	b, e := io.ReadAll(io.LimitReader(f, 64<<10))
	if e != nil {
		return nil, e
	}
	after, now, e := plain(p)
	if e != nil || !same(after) || keyOf(now) != keyOf(id) {
		return nil, errFrozen
	}
	line, _, _ := bytes.Cut(b, []byte{10})
	return bytes.TrimSuffix(line, []byte{13}), nil
}
func (r *review) diagnostic(rel, stamp string) (bool, error) {
	if r.p.client == "workbuddy" && strings.HasPrefix(rel, "logs/") {
		return r.wbHeader(rel)
	}
	var b []byte
	var e error
	if r.proofs == nil {
		b, e = header(r.p.root, rel)
	} else {
		b, e = r.readPrefix(rel, byteBudget, 64<<10)
		b, _, _ = bytes.Cut(b, []byte{10})
		b = bytes.TrimSuffix(b, []byte{13})
	}
	if e != nil {
		return false, e
	}
	if len(b) == 0 {
		return false, nil
	}
	if r.p.client == "codex" && strings.HasPrefix(rel, ".sandbox/") {
		m := sandboxLog.FindStringSubmatch(rel)
		if len(m) == 0 {
			return false, nil
		}
		return regexp.MustCompile(`^\[` + m[1] + ` [0-9:.]+ codex\.exe\] (START|END|ERROR|WARN|INFO):`).Match(b), nil
	}
	if r.p.client == "cindy" && strings.HasPrefix(filepath.Base(rel), "agent-") && strings.HasSuffix(rel, ".ndjson") {
		v, e := hostfs.DecodeJSON(b)
		if e != nil {
			return false, e
		}
		m, _ := v.(object)
		level, _ := m["level"].(string)
		_, seq := integer(m["seq"])
		ts, t := integer(m["ts"])
		tz, z := integer(m["tz"])
		for _, k := range []string{"msg", "scope", "sessionId", "source"} {
			if _, ok := m[k].(string); !ok {
				return false, nil
			}
		}
		return contains([]string{"trace", "debug", "info", "warn", "error", "fatal"}, level) && seq && t && z && ts > 0 && tz >= -1440 && tz <= 1440, nil
	}
	if r.p.client == "codex-desktop" && desktopLog.MatchString(filepath.Base(rel)) {
		return regexp.MustCompile("^" + regexp.QuoteMeta(stamp) + `T[0-9:.]+Z (trace|debug|info|warning|error) \[[A-Za-z0-9_.-]+\] `).Match(b), nil
	}
	return genericLog.Match(b), nil
}
func (r *review) logs() error {
	if !r.want("logs") {
		return nil
	}
	root := r.p.root
	dirs := []string{"logs", "log", "userdata/logs"}
	switch r.p.client {
	case "codex":
		dirs = append(dirs, ".sandbox")
	case "codex-desktop":
		dirs = append(dirs, "Local/Codex/Logs")
	}
	for _, base := range dirs {
		pending := []string{base}
		count := 0
		for len(pending) > 0 {
			pos := len(pending) - 1
			directory := pending[pos]
			pending = pending[:pos]
			ss, e := names(root, directory)
			if e != nil {
				return e
			}
			count += len(ss)
			if count > entryBudget {
				return errFrozen
			}
			for _, s := range ss {
				rel := directory + "/" + s
				p, e := checked(root, rel)
				if e != nil {
					return e
				}
				i, e := os.Lstat(p)
				if e != nil {
					return e
				}
				depth := strings.Count(strings.TrimPrefix(directory, base), "/")
				desktop := r.p.client == "codex-desktop"
				dated := false
				stamp := s
				if desktop {
					if redirected(i) {
						return errFrozen
					}
					if i.IsDir() {
						datePart := len(s) == 2
						if depth == 0 {
							datePart = len(s) == 4
						}
						_, digits := strconv.ParseUint(s, 10, 32)
						if depth < 3 && datePart && digits == nil {
							pending = append(pending, rel)
							continue
						}
					} else if depth == 3 && desktopLog.MatchString(s) {
						stamp = strings.ReplaceAll(strings.TrimPrefix(directory, base+"/"), "/", "-")
						_, e := time.Parse("2006-01-02", stamp)
						dated = e == nil
					}
				}
				if r.p.client == "workbuddy" && base == "logs" {
					if i.IsDir() && !redirected(i) && wbDirectory.MatchString(rel) {
						if rel != wbCrashDir || !contains(r.discard, wbCursor) {
							pending = append(pending, rel)
						}
						continue
					}
					if !i.IsDir() && (rel == wbPIDs || depth > 0 && !wbDated.MatchString(directory)) {
						r.wbObservation(rel)
						continue
					}
					if depth > 0 {
						stamp = strings.TrimPrefix(directory, "logs/")
						dated = true
					} else {
						_, dated = wbRootLogs[s]
					}
				}
				if kind := t3Sink(rel); r.p.client == "t3code" && kind != "" {
					r.t3Diagnostic(rel, kind)
					continue
				}
				if i.IsDir() {
					r.add(rel, "logs", "retain", "nested_or_session_diagnostics")
				} else if (dated || directory == base && rotated.MatchString(s)) && i.ModTime().UnixNano() < r.cutoff && pastName(stamp, r.cutoff) {
					ok, e := r.diagnostic(rel, stamp)
					if e != nil {
						r.add(rel, "logs", "unqualified", reasonFor(e, "diagnostic"))
					} else if ok {
						r.add(rel, "logs", "eligible_for_plan", "closed_rotated_diagnostics_past_explicit_retention")
					} else {
						r.add(rel, "logs", "unqualified", "diagnostic_format_unverified")
					}
				} else {
					r.add(rel, "logs", "retain", "current_recent_or_unrecognized_log")
				}
			}
		}
	}
	return nil
}

var codexTemp = regexp.MustCompile(`^\.\.codex-global-state\.json(\.bak)?\.tmp-(\d{13})-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
var cindyBak = regexp.MustCompile(`^(cindy-[A-Za-z0-9_-]+\.db)\.bak\.(\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z)$`)

func (r *review) backups() error {
	if !r.want("backups") {
		return nil
	}
	root := r.p.root
	ss, e := names(root, "")
	if e != nil {
		return e
	}
	groups := map[string][]string{}
	order := []string{}
	for _, s := range ss {
		if m := cindyBak.FindStringSubmatch(s); r.p.client == "cindy" && len(m) > 0 {
			if len(groups[m[1]]) == 0 {
				order = append(order, m[1])
			}
			groups[m[1]] = append(groups[m[1]], s)
			continue
		}
		if m := codexTemp.FindStringSubmatch(s); r.p.client == "codex" && len(m) > 0 {
			ms, _ := strconv.ParseInt(m[2], 10, 64)
			if ms*1000000 >= r.cutoff || !r.aged(s) {
				r.add(s, "backups", "retain", "recent_temporary_generation")
				continue
			}
			_, e1 := r.objectFile(".codex-global-state.json", smallBudget)
			_, e2 := r.objectFile(".codex-global-state.json.bak", smallBudget)
			b, e3 := r.read(s, smallBudget)
			if e3 == nil && len(b) > 0 {
				_, e3 = r.objectFile(s, smallBudget)
			}
			if e1 == nil && e2 == nil && e3 == nil {
				r.add(s, "backups", "eligible_for_plan", "orphan_atomic_fallback_generation")
			} else {
				r.add(s, "backups", "unqualified", "valid_current_and_fallback_required")
			}
		} else if n := strings.ToLower(s); strings.Contains(n, "backup") || strings.Contains(n, ".bak") {
			r.add(s, "backups", "retain", "current_slot_recovery_or_unknown_producer")
		}
	}
	for _, g := range order {
		v := groups[g]
		sort.Sort(sort.Reverse(sort.StringSlice(v)))
		for index, s := range v {
			stamp := cindyBak.FindStringSubmatch(s)[2]
			stamp = stamp[:19] + "." + stamp[20:]
			t, e := time.Parse("2006-01-02T15-04-05.000Z", stamp)
			if e != nil || t.UnixNano() >= r.cutoff || index < 2 || !r.aged(s) {
				r.add(s, "backups", "retain", "invalid_or_recent_generation_or_newest_two")
			} else {
				r.add(s, "backups", "unqualified", "backup_replacement_or_recovery_unverified")
			}
		}
	}
	return nil
}

var installer = regexp.MustCompile(`^[A-Za-z0-9_. ()+-]+\.exe$`)
var packageFile = regexp.MustCompile(`^[A-Za-z0-9_. ()+-]+$`)

func (r *review) downloads() error {
	root := r.p.root
	if !r.want("downloads") || !observed(root, "pending/update-info.json") {
		return nil
	}
	v, e := r.objectFile("pending/update-info.json", 1<<20)
	name, _ := v["fileName"].(string)
	hash, _ := v["sha512"].(string)
	digest, decode := base64.StdEncoding.Strict().DecodeString(hash)
	if e != nil || !installer.MatchString(name) || decode != nil || len(digest) != 64 || !fields(v, []string{"fileName", "sha512", "isAdminRightsRequired", "packageFileName", "version", "installOnNextLaunch"}) {
		e = errValue
	}
	for _, k := range []string{"isAdminRightsRequired", "installOnNextLaunch"} {
		if item, ok := v[k]; ok {
			if _, ok := item.(bool); !ok {
				e = errValue
			}
		}
	}
	proofs := []string{"pending/" + name}
	if x := v["packageFileName"]; x != nil {
		s, _ := x.(string)
		if !packageFile.MatchString(s) {
			e = errValue
		}
		proofs = append(proofs, "pending/"+s)
	}
	for _, p := range []string{"installer.exe", "current.blockmap", "pending/current.blockmap"} {
		if observed(root, p) {
			proofs = append(proofs, p)
		}
	}
	if e == nil {
		for _, p := range proofs {
			if _, e = r.readPrefix(p, byteBudget, 0); e != nil {
				break
			}
		}
	}
	if e != nil {
		r.add("pending", "downloads", "unqualified", "updater_metadata_or_selection_unverified")
		return nil
	}
	ss, e := names(root, "pending")
	if e != nil {
		return e
	}
	pat := regexp.MustCompile("^(?:[0-2]-)?temp-" + regexp.QuoteMeta(name) + "$")
	for _, s := range ss {
		if pat.MatchString(s) && r.aged("pending/"+s) {
			if r.proofs != nil {
				r.proofs.deps["pending/"+s] = append([]string{"pending/update-info.json"}, proofs...)
			}
			r.add("pending/"+s, "downloads", "eligible_for_plan", "unselected_electron_updater_temporary_download")
		}
	}
	return nil
}
