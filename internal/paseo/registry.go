// Package paseo projects the two supported levels of the local agent registry.
package paseo

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type Doc = map[string]any
type Handle struct {
	Provider string `json:"provider"`
	Value    string `json:"value"`
	Kind     string `json:"kind"`
	Locator  string `json:"locator"`
}
type Row struct {
	ID, Provider, Cwd, Status, Parent, Server                 string
	Archived, Unknown, OpaqueSession, OpaqueNative, Projected bool
	References                                                []Handle
	Owner                                                     Doc
	// Only supported native path overrides are retained for binding preparation.
	LaunchPaths map[string]string `json:"-"`
	SourcePath  string            `json:"-"`
	Snapshot    Doc               `json:"-"`
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/-]{0,255}$`)
var known = strings.Fields("id provider cwd workspaceId createdAt updatedAt lastActivityAt lastUserMessageAt title labels lastStatus lastModeId config runtimeInfo features metadata controls sessionMetrics background persistence lastError requiresAttention attentionReason attentionTimestamp internal archivedAt owner resumeOnStartup launchEnv")
var shape = errors.New("paseo_metadata_shape_invalid")

func stringOf(v any) string { s, _ := v.(string); return s }
func safe(v any, id bool) bool {
	s := stringOf(v)
	return s != "" && utf8.RuneCountInString(s) <= 4096 && strings.IndexFunc(s, func(r rune) bool { return r < 32 }) < 0 && (!id || identifier.MatchString(s))
}
func project(v Doc) (r Row, err error) {
	for _, k := range []string{"version", "schemaVersion", "schema_version"} {
		if _, ok := v[k]; ok {
			return r, errors.New("paseo_schema_unverified")
		}
	}
	for _, k := range []string{"id", "provider", "cwd", "createdAt", "updatedAt"} {
		if !safe(v[k], k == "id" || k == "provider") {
			return r, shape
		}
	}
	r.ID, r.Provider, r.Cwd = stringOf(v["id"]), stringOf(v["provider"]), stringOf(v["cwd"])
	for k := range v {
		if !slices.Contains(known, k) {
			r.Unknown = true
		}
	}
	for _, k := range []string{"workspaceId", "lastActivityAt", "lastUserMessageAt", "archivedAt"} {
		if v[k] != nil && !safe(v[k], k == "workspaceId") {
			return r, shape
		}
	}
	r.Archived = v["archivedAt"] != nil
	r.Status = "closed"
	if s, ok := v["lastStatus"]; ok {
		r.Status = stringOf(s)
		if !slices.Contains([]string{"initializing", "idle", "running", "error", "closed"}, r.Status) {
			return r, errors.New("paseo_status_unverified")
		}
	}
	for _, k := range []string{"internal", "background", "resumeOnStartup"} {
		if x, exists := v[k]; exists {
			if _, ok := x.(bool); !ok {
				return r, shape
			}
		}
	}
	for _, k := range []string{"controls", "sessionMetrics"} {
		if x, exists := v[k]; exists {
			a, ok := x.([]any)
			if !ok {
				return r, shape
			}
			for _, el := range a {
				if _, ok := el.(Doc); !ok {
					return r, shape
				}
			}
		}
	}
	for _, k := range []string{"metadata", "launchEnv", "labels"} {
		if x, exists := v[k]; exists {
			d, ok := x.(Doc)
			if !ok {
				return r, shape
			}
			if k == "launchEnv" {
				r.LaunchPaths = map[string]string{}
				for key, val := range d {
					value, ok := val.(string)
					if !ok {
						return r, shape
					}
					key = strings.ToUpper(key)
					if slices.Contains([]string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR"}, key) {
						if _, repeated := r.LaunchPaths[key]; repeated || strings.TrimSpace(value) == "" {
							return r, shape
						}
						r.LaunchPaths[key] = value
					}
				}
			}
			if k == "labels" {
				r.Parent = strings.TrimSpace(stringOf(d["paseo.parent-agent-id"]))
				if s, ok := d["paseo.parent-server-id"]; ok {
					str, ok := s.(string)
					if !ok {
						return r, shape
					}
					r.Server = strings.TrimSpace(str)
				}
				if r.Parent != "" && !identifier.MatchString(r.Parent) || r.Server != "" && !identifier.MatchString(r.Server) {
					return r, shape
				}
			}
		}
	}
	if x, exists := v["owner"]; exists {
		d, _ := x.(Doc)
		if d["kind"] != "daemon" || !safe(d["daemonId"], true) || !safe(d["executionId"], true) {
			return r, errors.New("paseo_owner_unverified")
		}
		r.Owner = Doc{"kind": "daemon", "daemonId": d["daemonId"], "executionId": d["executionId"]}
	}
	r.References = []Handle{}
	for _, field := range []string{"persistence", "runtimeInfo"} {
		x, exists := v[field]
		if !exists || x == nil && field == "persistence" {
			continue
		}
		d, ok := x.(Doc)
		if !ok || !safe(d["provider"], true) {
			return r, errors.New("paseo_reference_shape_invalid")
		}
		provider := stringOf(d["provider"])
		builtin := slices.Contains(strings.Fields("codex claude pi copilot opencode omp"), provider)
		session, given := d["sessionId"]
		if !given || session == nil && field == "persistence" {
			return r, errors.New("paseo_reference_shape_invalid")
		}
		if session != nil {
			if s, ok := session.(string); ok && !builtin && !identifier.MatchString(s) {
				r.OpaqueSession = true
			} else if !safe(session, true) {
				return r, shape
			} else {
				r.References = append(r.References, Handle{provider, stringOf(session), "id", field + "/sessionId"})
			}
		}
		if field == "persistence" && d["nativeHandle"] != nil {
			r.OpaqueNative = true
			if n, ok := d["nativeHandle"].(string); ok && builtin {
				kind := "id"
				if provider == "pi" || provider == "omp" {
					kind = "path"
				}
				if !safe(n, kind == "id") {
					return r, shape
				}
				r.References = append(r.References, Handle{provider, n, kind, "persistence/nativeHandle"})
				r.Projected = true
			}
		}
	}
	if r.Provider == "antigravity" {
		r.References = []Handle{}
		r.OpaqueSession = true
		r.Projected = false
	}
	return r, nil
}

func List(profile string) ([]Row, error) { return list(profile, false, false, nil) }

// InventoryRows preserves duplicate IDs for callers that require a complete inventory.
func InventoryRows(profile string) ([]Row, error) { return list(profile, false, true, nil) }

// InventoryIssue names the affected source without including any raw JSON.
type InventoryIssue struct{ Path, Code string }

// InventorySnapshot retains independent healthy records and every observed source failure.
// Write callers still require the corresponding binding or complete-source guard.
func InventorySnapshot(profile string) ([]Row, []InventoryIssue) {
	issues := []InventoryIssue{}
	report := func(path string, err error) { issues = append(issues, InventoryIssue{path, err.Error()}) }
	rows, err := list(profile, false, true, report)
	if err != nil {
		report(filepath.Join(profile, "agents"), err)
	}
	return rows, issues
}

func BindingRows(profile string) ([]Row, error) { return list(profile, true, false, nil) }

// BoundRegistry returns the display projection and the checked handles from a
// single registry read. Each row retains its own source and byte fingerprint.
func BoundRegistry(profile string) ([]Row, error) { return list(profile, true, true, nil) }

// Capture the OS identity at observation time. On Windows os.SameFile can
// resolve IDs lazily by path after a directory has already been replaced.
type registryDirectory struct {
	device   uint64
	file     string
	size     int64
	modified int64
}

func registryDirectoryAt(path string, info os.FileInfo) (registryDirectory, bool) {
	if info == nil || !info.IsDir() {
		return registryDirectory{}, false
	}
	id, ok := hostfs.Identity(path, info)
	return registryDirectory{id.Device, id.File, info.Size(), info.ModTime().UnixNano()}, ok
}

func list(profile string, binding, inventory bool, report func(string, error)) ([]Row, error) {
	if hostfs.Local(profile) == "" {
		return nil, errors.New("paseo_local_root_unproven")
	}
	remaining := int64(64 << 20)
	entries := 20000
	rows := []Row{}
	seen := map[string]bool{}
	dirs := map[string]registryDirectory{}
	if binding {
		for _, name := range []string{"agent-timelines", "schedules", "creations", "agent-requests"} {
			p := hostfs.NewProbe()
			dir := filepath.Join(profile, name)
			v := p.Inspect(dir, "restoration sources", "dir")
			if v.Status == "missing" {
				continue
			}
			if name == "agent-timelines" || v.Info == nil || len(p.Children(dir, "restoration sources", 0)) != 0 || len(p.Issues) != 0 {
				return nil, errors.New("paseo_restoration_source_unqualified")
			}
		}
	}
	read := func(path string, info os.FileInfo) error {
		if !strings.HasSuffix(filepath.Base(path), ".json") {
			if binding {
				return errors.New("paseo_file_layout_unverified")
			}
			return nil
		}
		if info.Size() > min(4<<20, remaining) {
			return errors.New("paseo_inventory_budget_exceeded")
		}
		raw, e := hostfs.ReadMetadata(path, info, min(4<<20, remaining))
		if e != nil {
			return errors.New("paseo_record_unreadable")
		}
		remaining -= int64(len(raw))
		value, e := hostfs.DecodeJSON(raw)
		if e != nil {
			if e.Error() == "duplicate key" {
				return errors.New("paseo_json_duplicate_key")
			}
			return errors.New("paseo_record_unreadable")
		}
		doc, ok := value.(Doc)
		if !ok {
			return errors.New("paseo_schema_unverified")
		}
		r, e := project(doc)
		if e != nil {
			return e
		}
		if r.Provider == "antigravity" && inventory && (binding || report != nil) {
			// Only the records surfaces decode plugin envelopes. Other
			// callers keep the opaque, non-authorizing registry projection.
			if refs := antigravityReferences(doc); len(refs) > 0 {
				r.References, r.OpaqueSession = refs, false
			}
			if binding {
				if r.OpaqueSession {
					return errors.New("paseo_antigravity_handle_unqualified")
				}
				env, _ := doc["launchEnv"].(Doc)
				seen := map[string]bool{}
				for key, val := range env {
					k := strings.ToUpper(key)
					if seen[k] {
						return shape
					}
					seen[k] = true
					if k == "HOME" || k == "USERPROFILE" {
						r.LaunchPaths[k] = stringOf(val)
					}
				}
			}
		}
		if binding || !inventory {
			for _, h := range r.References {
				if h.Provider != r.Provider {
					return errors.New("paseo_provider_reference_conflict")
				}
			}
			if seen[r.ID] {
				return errors.New("paseo_duplicate_agent_snapshots")
			}
		}
		if binding {
			if r.Unknown || r.OpaqueSession || r.OpaqueNative && !r.Projected || filepath.Base(path) != r.ID+".json" || !bindingContainers(doc) {
				return errors.New("paseo_agent_schema_unverified")
			}
			r.SourcePath = path
		}
		if inventory {
			r.SourcePath = path
			r.Snapshot = publicSnapshot(doc, r, path, raw)
		}
		seen[r.ID] = true
		rows = append(rows, r)
		return nil
	}
	var walk func(string, bool) error
	walk = func(dir string, nested bool) error {
		p := hostfs.NewProbe()
		d := p.Inspect(dir, "registry", "dir")
		if d.Info == nil {
			return errors.New("paseo_registry_unreadable")
		}
		before, ok := registryDirectoryAt(dir, d.Info)
		if !ok {
			return errors.New("paseo_registry_identity_unverified")
		}
		dirs[dir] = before
		if entries <= 0 {
			return errors.New("paseo_inventory_budget_exceeded")
		}
		paths := p.Children(dir, "registry", entries)
		if len(p.Issues) > 0 {
			return errors.New("paseo_registry_unreadable")
		}
		entries -= len(paths)
		sort.Strings(paths)
		for _, path := range paths {
			info := hostfs.NewProbe().Inspect(path, "registry entry", "").Info
			var e error
			switch {
			case info == nil:
				e = errors.New("paseo_path_redirected_or_special")
			case info.IsDir() && nested:
				e = errors.New("paseo_nested_registry_not_covered")
			case info.IsDir():
				e = walk(path, true)
			default:
				e = read(path, info)
			}
			if e != nil {
				if report == nil {
					return e
				}
				report(path, e)
			}
		}
		return nil
	}
	if e := walk(filepath.Join(profile, "agents"), false); e != nil {
		return nil, e
	}
	for dir, before := range dirs {
		now := hostfs.NewProbe().Inspect(dir, "registry", "dir").Info
		after, ok := registryDirectoryAt(dir, now)
		if !ok || after != before {
			e := errors.New("paseo_snapshot_changed")
			if report == nil {
				return nil, e
			}
			report(dir, e)
		}
	}
	return rows, nil
}
