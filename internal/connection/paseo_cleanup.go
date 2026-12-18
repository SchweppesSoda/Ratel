package connection

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

var paseoServerID = regexp.MustCompile("^srv_[A-Za-z0-9_-]{1,128}$")

func bindingFile(path string, limit int64, optional bool) ([]byte, error) {
	v := hostfs.NewProbe().Inspect(path, "binding source", "file")
	if v.Status == "missing" {
		if optional {
			return nil, nil
		}
		return nil, os.ErrNotExist
	}
	if v.Info == nil {
		return nil, code("binding_source_unavailable")
	}
	return hostfs.ReadMetadata(path, v.Info, limit)
}
func providerConfig(raw []byte) (doc, error) {
	if raw == nil {
		return doc{}, nil
	}
	v, e := hostfs.DecodeJSON(raw)
	m, ok := v.(doc)
	if e != nil || !ok || m["version"] != json.Number("1") {
		return nil, code("paseo_config_unverified")
	}
	for _, key := range []string{"agents", "providers"} {
		x, had := m[key]
		if !had {
			return doc{}, nil
		}
		if m, ok = x.(doc); !ok {
			return nil, code("paseo_config_unverified")
		}
	}
	return m, nil
}
func overridePaths(provider doc, row paseo.Row) (map[string]string, error) {
	env := map[string]string{}
	if value, exists := provider["env"]; exists {
		d, ok := value.(doc)
		if !ok {
			return nil, code("provider_environment_unverified")
		}
		for k, x := range d {
			k = strings.ToUpper(k)
			if !slices.Contains([]string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR"}, k) {
				continue
			}
			v, ok := x.(string)
			if !ok || env[k] != "" || hostfs.Local(v) == "" {
				return nil, code("provider_environment_unverified")
			}
			env[k] = v
		}
	}
	for k, v := range row.LaunchPaths {
		if hostfs.Local(v) == "" {
			return nil, code("provider_environment_unverified")
		}
		env[k] = v
	}
	return env, nil
}

type storeLocator struct{ engine, root, owner string }
type bindingReader struct {
	antigravity *paseoAntigravityProof
	home        string
	stores      map[storeLocator][]map[string]any
}

func (b *bindingReader) agent(r paseo.Row, providers doc) (doc, error) {
	engine := r.Provider
	if engine == "antigravity" {
		return b.antigravity.binding(r, obj(providers[engine]))
	}
	field := map[string]string{"codex": "CODEX_HOME", "claude": "CLAUDE_CONFIG_DIR", "pi": "PI_CODING_AGENT_DIR"}[engine]
	if field == "" {
		return nil, code("provider_native_cleanup_unsupported")
	}
	provider := doc{}
	if x, exists := providers[engine]; exists {
		var ok bool
		provider, ok = x.(doc)
		if !ok || provider["extends"] != nil {
			return nil, code("provider_implementation_unverified")
		}
	}
	env, e := overridePaths(provider, r)
	if e != nil {
		return nil, e
	}
	defaults := map[string]string{"codex": ".codex", "claude": ".claude", "pi": filepath.Join(".pi", "agent")}
	owner := env[field]
	if owner == "" {
		owner = filepath.Join(b.home, defaults[engine])
	}
	owner = hostfs.Local(owner)
	if _, e := observe(owner, "provider_root", "dir"); e != nil {
		return nil, code("native_binding_unverified")
	}
	root := owner
	if engine == "pi" {
		root = env["PI_CODING_AGENT_SESSION_DIR"]
		if root == "" {
			root = filepath.Join(owner, "sessions")
		}
		if _, e := observe(root, "pi_sessions", "dir"); e != nil {
			return nil, code("native_binding_unverified")
		}
	}
	result := doc{"agent_id": r.ID, "engine": engine, "root": root}
	if engine == "pi" {
		result["agent_dir"] = owner
	}
	if x := provider["command"]; x != nil {
		args, ok := x.([]any)
		if !ok || len(args) != 1 {
			return nil, code("provider_command_requires_explicit_binding")
		}
		command, ok := args[0].(string)
		if !ok || command == "" {
			return nil, code("provider_command_requires_explicit_binding")
		}
		if engine == "codex" && filepath.IsAbs(command) {
			if _, e := observe(command, "codex_binary", "file"); e != nil {
				return nil, code("configured_codex_binary_missing")
			}
			result["codex_binary"] = command
		}
	}
	if len(r.References) == 0 && env[field] == "" {
		return nil, code("native_root_unproven")
	}
	loc := storeLocator{engine, root, owner}
	rows, ok := b.stores[loc]
	if !ok {
		if engine == "codex" {
			ids, e := native.BindingIDs(root)
			if e != nil {
				return nil, code("native_inventory_incomplete")
			}
			for id := range ids {
				rows = append(rows, doc{"record_id": id})
			}
		} else {
			rows, e = records.BindingHandles(engine, root, owner)
			if e != nil {
				return nil, code("native_inventory_incomplete")
			}
		}
		b.stores[loc] = rows
	}
	var id, path string
	for _, h := range r.References {
		if h.Provider != engine {
			return nil, code("provider_handle_conflict")
		}
		if h.Kind == "path" {
			if engine != "pi" || path != "" && path != h.Value {
				return nil, code("agent_handle_conflict")
			}
			path = h.Value
		} else {
			if id != "" && id != h.Value {
				return nil, code("agent_handle_conflict")
			}
			id = h.Value
		}
	}
	if len(r.References) == 0 {
		return result, nil
	}
	if engine == "pi" && path == "" {
		return nil, code("agent_handle_conflict")
	}
	matches := 0
	for _, entry := range rows {
		if id != "" && entry["record_id"] != id {
			continue
		}
		if engine == "pi" {
			if hostfs.Local(path) == "" || legacy.PathSpelling(path) != legacy.PathSpelling(valueString(entry["path"])) {
				continue
			}
			if hostfs.Local(r.Cwd) == "" || legacy.PathSpelling(r.Cwd) != legacy.PathSpelling(valueString(entry["cwd"])) {
				return nil, code("pi_header_unverified")
			}
		}
		matches++
	}
	if matches != 1 {
		return nil, code("native_handle_not_in_configured_home")
	}
	return result, nil
}

func valueString(x any) string { s, _ := x.(string); return s }

func paseoManifest(profile, home string) (doc, []doc, error) {
	if runtime.GOOS != "windows" {
		return nil, []doc{{"blocker_code": "paseo_windows_bundle_required"}}, nil
	}
	raw, e := bindingFile(filepath.Join(profile, "config.json"), 1<<20, true)
	if e != nil {
		return nil, nil, e
	}
	providers, e := providerConfig(raw)
	if e != nil {
		return nil, nil, e
	}
	serverRaw, e := bindingFile(filepath.Join(profile, "server-id"), 256, false)
	if e != nil {
		return nil, nil, e
	}
	server := strings.TrimSpace(string(serverRaw))
	if !paseoServerID.MatchString(server) {
		return nil, nil, code("connection_io_or_plan_invalid")
	}
	binary := filepath.Join(home, "AppData", "Local", "Programs", "Paseo", "Paseo.exe")
	if _, e := observe(binary, "paseo_binary", "file"); e != nil {
		return nil, nil, e
	}
	agents, e := paseo.BoundRegistry(profile)
	if e != nil {
		if failures := paseoAntigravityFailures(profile, e); len(failures) > 0 {
			return nil, failures, nil
		}
		return nil, nil, e
	}
	evidence, e := collectPaseoAntigravity(profile, binary, raw, serverRaw, agents)
	if e != nil {
		return nil, nil, e
	}
	runtimes := []string{binary}
	b := bindingReader{antigravity: evidence, home: home, stores: map[storeLocator][]map[string]any{}}
	stores := []doc{}
	blockers := []doc{}
	ids := []string{}
	for _, r := range agents {
		store, e := b.agent(r, providers)
		if e != nil {
			blockers = append(blockers, doc{"blocker_code": e.Error(), "agent_id": r.ID})
			continue
		}
		stores = append(stores, store)
		if bin := str(store["cli_binary"]); bin != "" && !slices.Contains(runtimes, bin) {
			runtimes = append(runtimes, bin)
		}
		ids = append(ids, r.ID)
	}
	if len(blockers) > 0 {
		return nil, blockers, nil
	}
	if len(stores) == 0 {
		return nil, nil, code("binding_native_stores_required")
	}
	appdata := os.Getenv("APPDATA")
	if appdata == "" {
		appdata = filepath.Join(home, "AppData", "Roaming")
	}
	desktop := filepath.Join(appdata, "Paseo")
	desktops := []doc{}
	v := hostfs.NewProbe().Inspect(desktop, "paseo_desktop", "dir")
	if v.Status != "missing" {
		if v.Info == nil {
			return nil, nil, code("paseo_desktop_unverified")
		}
		electron := os.Getenv("LARJ_PASEO_ELECTRON_RUNTIME")
		db := filepath.Join(desktop, "IndexedDB", "paseo_app_0.indexeddb.leveldb")
		v := hostfs.NewProbe().Inspect(db, "paseo_indexeddb", "dir")
		if v.Status != "missing" {
			if v.Info == nil || electron == "" {
				return nil, nil, code("paseo_desktop_electron_runtime_required")
			}
			node := os.Getenv("LARJ_NODE")
			if node == "" {
				node, _ = exec.LookPath("node")
			}
			endpoints := chromium.Endpoints{Node: node, ElectronRuntime: electron, Temporary: os.TempDir()}
			if _, e = chromium.PaseoIndexedDB(endpoints, desktop, server, ids, false); e != nil {
				return nil, nil, code("paseo_desktop_indexeddb_unverified")
			}
		}
		if electron == "" {
			electron = filepath.Dir(binary)
		}
		if _, e = observe(electron, "paseo_electron", "dir"); e != nil {
			return nil, nil, e
		}
		desktops = append(desktops, doc{"root": desktop, "electron_runtime": electron, "runtime_binaries": []string{binary}})
	}
	again, e := paseo.BoundRegistry(profile)
	if e != nil || !reflect.DeepEqual(agents, again) {
		return nil, nil, code("paseo_registry_changed")
	}
	final, e := bindingFile(filepath.Join(profile, "config.json"), 1<<20, true)
	if e != nil || !reflect.DeepEqual(raw, final) {
		return nil, nil, code("paseo_config_changed")
	}
	final, e = bindingFile(filepath.Join(profile, "server-id"), 256, false)
	if e != nil || string(final) != string(serverRaw) {
		return nil, nil, code("binding_server_id_changed")
	}
	if evidence != nil {
		if e := evidence.recheck(); e != nil {
			return nil, nil, e
		}
		slices.Sort(runtimes)
	}
	return doc{"schema_version": "larj.paseo-bindings.v1", "profile_root": profile, "server_id": server,
		"runtime_binaries": runtimes, "native_stores": stores, "desktop_profiles": desktops}, nil, nil
}
func publishBinding(out string, manifest doc) error {
	p, e := observe(filepath.Dir(out), "binding_parent", "dir")
	if e != nil {
		return e
	}
	data, e := json.MarshalIndent(manifest, "", "  ")
	if e != nil || len(data) > 256<<10 {
		return code("binding_manifest_too_large")
	}
	_, e = hostfs.PublishNew(out, p.id, append(data, '\n'))
	return e
}
func PaseoCleanup(profile, out string) (doc, int) {
	const schema = "lam.paseo-cleanup-prepare.v1"
	home, e := os.UserHomeDir()
	if profile == "" {
		if configured, ok := os.LookupEnv("PASEO_HOME"); ok {
			profile = configured
		} else {
			profile = filepath.Join(home, ".paseo")
		}
	}
	var manifest doc
	var blockers []doc
	if e == nil {
		manifest, blockers, e = paseoManifest(profile, home)
	}
	if e != nil {
		if errors.Is(e, os.ErrNotExist) || errors.Is(e, code("connection_io_or_plan_invalid")) {
			return doc{"schema_version": "larj.connection-error.v1", "status": "blocked", "code": "connection_io_or_plan_invalid"}, 1
		}
		var c code
		name := "paseo_binding_unverified"
		if errors.As(e, &c) {
			name = c.Error()
		}
		blockers = []doc{{"blocker_code": name}}
	}
	if len(blockers) > 0 {
		return doc{"schema_version": schema, "status": "blocked", "blockers": blockers}, 1
	}
	if out != "" {
		if e = publishBinding(out, manifest); e != nil {
			return doc{"schema_version": "larj.connection-error.v1", "status": "blocked", "code": "connection_io_or_plan_invalid"}, 1
		}
	}
	return doc{"schema_version": schema, "status": "ready", "binding_manifest": manifest}, 0
}
