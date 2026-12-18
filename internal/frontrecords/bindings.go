package frontrecords

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

type explicitStore struct{ engine, root, agent string }
type explicitManifest struct {
	agy                                          agyEvidence
	client, path, root, ownerPath, owner, digest string
	schema, retiredInstance                      string
	databaseOnly                                 bool
	sourceIdentities                             map[string][]any
	discoveryConfig                              doc
	webCache                                     doc
	stores                                       map[string]explicitStore
	runtimes, desktops                           []string
}

const t3Reset = "larj.t3code-database-reset.v1"
const t3Project = "ratel.t3code-orphan-project.v1"
const t3Visits = "larj.t3code-orphan-visit-receipts.v1"
const t3Retired = "larj.t3code-antigravity-database.v1"

var simpleOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func ordinaryBytes(path string, limit int64) ([]byte, error) {
	info := hostfs.NewProbe().Inspect(path, "binding evidence", "file").Info
	if info == nil {
		return nil, errors.New("binding_file_unavailable")
	}
	id, ok := hostfs.Identity(path, info)
	if !ok || id.Links != 1 {
		return nil, errors.New("binding_file_identity_unverified")
	}
	return hostfs.ReadMetadata(path, info, limit)
}
func boundPaths(raw any, nonempty bool) ([]string, error) {
	values, ok := raw.([]any)
	if !ok || nonempty && len(values) == 0 || len(values) > 512 {
		return nil, errors.New("binding_paths_invalid")
	}
	out := []string{}
	for _, v := range values {
		path := hostfs.Local(text(v))
		if path == "" {
			return nil, errors.New("binding_path_unverified")
		}
		out = append(out, path)
	}
	return out, nil
}
func allowedFields(d doc, keys ...string) bool {
	for key := range d {
		if !slices.Contains(keys, key) {
			return false
		}
	}
	return true
}

func loadExplicit(client string, opts options) (*explicitManifest, error) {
	if client != "paseo" && client != "t3code" || len(opts[client+"_bindings"]) != 1 ||
		len(opts["t3code_bindings"])+len(opts["paseo_bindings"]) != 1 {
		return nil, errors.New("binding_client_mismatch")
	}
	path := last(opts, client+"_bindings")
	if !filepath.IsAbs(path) {
		var e error
		path, e = filepath.Abs(path)
		if e != nil {
			return nil, e
		}
	}
	raw, e := ordinaryBytes(path, 1<<20)
	if e != nil {
		return nil, e
	}
	return parseExplicit(client, opts, path, raw)
}

func parseExplicit(client string, opts options, path string, raw []byte) (*explicitManifest, error) {
	item, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, errors.New("binding_manifest_invalid")
	}
	d, _ := item.(doc)
	owner, idField, ownerFile := "server_id", "agent_id", "server-id"
	if client == "t3code" {
		owner, idField, ownerFile = "environment_id", "thread_id", "userdata/environment-id"
	}
	schema := text(d["schema_version"])
	databaseOnly := client == "t3code" && slices.Contains([]string{t3Retired, t3Reset, t3Visits, t3Project}, schema)
	fields := []string{"schema_version", "profile_root", owner, "runtime_binaries", "native_stores", "desktop_profiles"}
	if client == "t3code" && !databaseOnly {
		fields = append(fields, "web_cache")
	}
	if databaseOnly && schema == t3Retired {
		if !validID.MatchString(text(d["provider_instance_id"])) {
			return nil, errors.New("binding_provider_instance_invalid")
		}
		fields = append(fields, "provider_instance_id")
	}
	if !databaseOnly && schema != "larj."+client+"-bindings.v1" || !allowedFields(d, fields...) {
		return nil, errors.New("binding_manifest_invalid")
	}
	root := hostfs.Local(text(d["profile_root"]))
	if hostfs.NewProbe().Inspect(root, "binding profile", "dir").Info == nil {
		return nil, errors.New("binding_profile_unverified")
	}
	m := &explicitManifest{client: client, schema: schema, path: path, root: root, owner: text(d[owner]), ownerPath: filepath.Join(root, filepath.FromSlash(ownerFile)), digest: sha(raw), stores: map[string]explicitStore{}, databaseOnly: databaseOnly}
	m.retiredInstance = text(d["provider_instance_id"])
	if value, present := d["web_cache"]; present {
		m.webCache = obj(value)
		if len(m.webCache) != 2 || text(m.webCache["database"]) == "" || text(m.webCache["browser_binary"]) == "" {
			return nil, errors.New("t3code_web_cache_binding_invalid")
		}
	}
	if !validID.MatchString(m.owner) || (client == "paseo" && !simpleOwner.MatchString(m.owner)) {
		return nil, errors.New("binding_owner_invalid")
	}
	if roots := opts[client+"_root"]; len(roots) != 0 {
		if len(roots) != 1 {
			return nil, errors.New(client + "_binding_profile_mismatch")
		}
		other := hostfs.NewProbe().Inspect(roots[0], "selected profile", "dir").Info
		here := hostfs.NewProbe().Inspect(root, "bound profile", "dir").Info
		if other == nil || here == nil || !os.SameFile(here, other) {
			return nil, errors.New(client + "_binding_profile_mismatch")
		}
	}
	if m.runtimes, e = boundPaths(d["runtime_binaries"], !databaseOnly || schema != t3Project); e != nil {
		return nil, e
	}
	declaredRuntimes := m.runtimes
	items, ok := d["native_stores"].([]any)
	if !ok || databaseOnly != (len(items) == 0) || len(items) > 20000 {
		return nil, errors.New("binding_native_stores_required")
	}
	for _, v := range items {
		row, _ := v.(doc)
		id := text(row[idField])
		en := text(row["engine"])
		if !validID.MatchString(id) || (client == "paseo" && !simpleOwner.MatchString(id)) {
			return nil, errors.New("binding_store_invalid")
		}
		if en != "antigravity" && (!allowedFields(row, idField, "engine", "root", "agent_dir", "codex_binary") || !slices.Contains([]string{"codex", "pi", "claude"}, en)) {
			return nil, errors.New("binding_store_invalid")
		}
		if _, seen := m.stores[id]; seen {
			return nil, errors.New("binding_store_ambiguous")
		}
		s := explicitStore{engine: en, root: hostfs.Local(text(row["root"]))}
		if s.root == "" || hostfs.NewProbe().Inspect(s.root, "bound native store", "dir").Info == nil {
			return nil, errors.New("binding_store_unverified")
		}
		s.root, e = legacy.PhysicalPath(s.root)
		if e != nil {
			return nil, e
		}
		if en == "antigravity" {
			if e := m.bindAntigravity(id, row, s, declaredRuntimes); e != nil {
				return nil, e
			}
		}
		if en == "pi" {
			s.agent = hostfs.Local(text(row["agent_dir"]))
			if s.agent == "" {
				return nil, errors.New("binding_pi_agent_dir_required")
			}
		} else if _, given := row["agent_dir"]; given {
			return nil, errors.New("binding_provider_fields_invalid")
		}
		if b, yes := row["codex_binary"]; yes {
			if hostfs.Local(text(b)) == "" {
				return nil, errors.New("binding_runtime_invalid")
			}
			m.runtimes = append(m.runtimes, hostfs.Local(text(b)))
		}
		m.stores[id] = s
	}
	desktops, ok := d["desktop_profiles"].([]any)
	if !ok || len(desktops) > 256 || databaseOnly && len(desktops) != 0 {
		return nil, errors.New("binding_desktop_profiles_invalid")
	}
	for _, v := range desktops {
		row, _ := v.(doc)
		if !allowedFields(row, "root", "electron_runtime", "runtime_binaries") || client == "t3code" && len(row) != 2 || client == "paseo" && len(row) != 3 {
			return nil, errors.New("binding_desktop_profile_invalid")
		}
		root := hostfs.Local(text(row["root"]))
		if root == "" || slices.Contains(m.desktops, root) {
			return nil, errors.New("binding_desktop_profile_invalid")
		}
		m.desktops = append(m.desktops, root)
		bins, e := boundPaths(row["runtime_binaries"], true)
		if e != nil {
			return nil, e
		}
		m.runtimes = append(m.runtimes, bins...)
		if runtime, exists := row["electron_runtime"]; exists || client == "paseo" {
			path := hostfs.Local(text(runtime))
			if path == "" {
				return nil, errors.New("binding_desktop_runtime_invalid")
			}
			m.runtimes = append(m.runtimes, path)
		}
	}
	m.sourceIdentities = map[string][]any{}
	for p, k := range map[string]string{m.root: "dir", m.path: "file", m.ownerPath: "file"} {
		if p == "" {
			continue
		}
		id, ok := fileIdentity(p, k)
		if !ok {
			return nil, errors.New("binding_source_identity_unverified")
		}
		m.sourceIdentities[p] = id
	}
	return m, m.check()
}

func (m *explicitManifest) check() error {
	if e := m.agy.check(); e != nil {
		return e
	}
	if m.discoveryConfig != nil {
		now, e := discoveryConfig(m.client, m.root)
		if e != nil || !sameJSON(now, m.discoveryConfig) {
			return errors.New("binding_discovery_config_changed")
		}
	}
	for path, prior := range m.sourceIdentities {
		kind := "file"
		if path == m.root {
			kind = "dir"
		}
		id, ok := fileIdentity(path, kind)
		if !ok || !slicesEqualID(prior, id) {
			return errors.New("binding_source_identity_changed")
		}
	}
	if m.path != "" {
		raw, e := ordinaryBytes(m.path, 1<<20)
		if e != nil || sha(raw) != m.digest {
			return errors.New("binding_manifest_changed")
		}
	}
	raw, e := ordinaryBytes(m.ownerPath, 256)
	if e != nil || strings.TrimSpace(string(raw)) != m.owner {
		if m.client == "paseo" {
			return errors.New("paseo_binding_server_id_changed")
		}
		return errors.New("t3code_environment_identity_changed")
	}
	return nil
}

func (s explicitStore) record(client, id, path, cwd string) (doc, error) {
	kind, recordKind := "directory", "record"
	var actualPath any
	if client == "paseo" && s.engine == "antigravity" {
		recordKind = "session"
	}
	if s.engine == "claude" {
		kind, recordKind = "config_dir", "session"
	}
	if s.engine == "pi" {
		kind, recordKind = "session_root", "session"
		items, e := records.BindingHandles("pi", s.root, s.agent)
		if e != nil {
			return nil, e
		}
		found := 0
		for _, row := range items {
			if path != "" && filepath.Clean(path) == text(row["path"]) && (id == "" || id == row["record_id"]) && text(row["cwd"]) != "" && (cwd == "" || filepath.Clean(cwd) == text(row["cwd"])) {
				id = text(row["record_id"])
				actualPath = row["path"]
				found++
			}
		}
		if found != 1 {
			return nil, errors.New("pi_header_unverified")
		}
	}
	store := doc{"backend": s.engine, "kind": kind, "path": s.root, "canonical_path": s.root, "value": s.engine + ":" + kind + ":" + s.root}
	return doc{"store": store, "record_id": id, "kind": recordKind, "path": actualPath, "canonical_path": actualPath, "value": text(store["value"]) + ":" + recordKind + ":" + id}, nil
}

// Python's export omits nulls, but includes them when computing its binding key.
func qualifiedReference(client, source, frontend, driver, locator, value, key string, record doc) doc {
	r := reference(client, source, frontend, driver, locator, value, "id", key)
	r["engine"] = obj(record["store"])["backend"]
	r["native_id"] = record["record_id"]
	r["evidence_complete"] = true
	r["native_record"] = compact(record)
	return r
}
