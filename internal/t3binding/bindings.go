package t3binding

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

type provider struct{ driver, name, instance, id, strength string }
type thread struct {
	id, driver, instance string
	legacy               bool
	providers            []provider
}
type inventory struct {
	ids map[string]bool
	err error
}

func engine(d string) string {
	switch d {
	case "codex", "pi", "antigravity":
		return d
	case "claudeAgent":
		return "claude"
	}
	return ""
}
func nativeKey(driver, id string) string {
	if driver == "pi" {
		p := clean(id)
		if p == "" {
			return ""
		}
		physical, err := legacy.PhysicalPath(p)
		if err != nil || !sameLocation(physical, p) {
			return ""
		}
		return physical
	}
	return id
}
func nativeValid(driver string, v any) bool {
	if driver == "pi" {
		return clean(str(v)) != ""
	}
	return valid(v)
}
func (t *thread) backend() string {
	if d := engine(t.driver); d != "" {
		return d
	}
	if t.driver != t.instance || len(t.providers) == 0 {
		return ""
	}
	d := engine(t.providers[0].driver)
	for _, p := range t.providers {
		if p.instance != t.instance || engine(p.driver) != d {
			return ""
		}
	}
	return d
}

func (s *selection) load(r reader) error {
	projects := map[string]bool{}
	e := r.rows("SELECT project_id FROM projection_projects", func(row object) error {
		if !valid(row["project_id"]) {
			return unverified
		}
		projects[str(row["project_id"])] = true
		return nil
	})
	if e != nil {
		return e
	}
	e = r.rows("SELECT thread_id,project_id FROM projection_threads", func(row object) error {
		id := str(row["thread_id"])
		if !valid(id) || !projects[str(row["project_id"])] {
			return unverified
		}
		s.data[id] = &thread{id: id, legacy: true}
		return nil
	})
	if e != nil {
		return e
	}
	e = r.rows("SELECT thread_id,project_id,default_provider,provider_instance_id,json_extract(payload_json,'$.lineage.parentThreadId') AS parent FROM "+v2+"threads", func(row object) error {
		id := str(row["thread_id"])
		if !valid(id) || !projects[str(row["project_id"])] || row["parent"] != nil && !valid(row["parent"]) {
			return unverified
		}
		if _, old := s.data[id]; old {
			return nil
		}
		d := str(row["default_provider"])
		i := first(str(row["provider_instance_id"]), d)
		if !valid(i) {
			return unverified
		}
		s.data[id] = &thread{id: id, driver: d, instance: i}
		return nil
	})
	if e != nil {
		return e
	}
	e = r.rows(`SELECT thread_id,provider_thread_id,provider,driver,provider_instance_id,
        json_extract(payload_json,'$.nativeThreadRef.driver') AS ref_driver,
        json_extract(payload_json,'$.nativeThreadRef.nativeId') AS native,
        json_extract(payload_json,'$.nativeThreadRef.strength') AS strength FROM `+v2+"provider_threads", func(row object) error {
		t := s.data[str(row["thread_id"])]
		if t == nil || !valid(row["provider_thread_id"]) {
			return unverified
		}
		p := provider{str(row["driver"]), str(row["provider"]), str(row["provider_instance_id"]), str(row["native"]), str(row["strength"])}
		if row["native"] != nil && (!nativeValid(str(row["ref_driver"]), row["native"]) || str(row["ref_driver"]) != first(p.driver, p.name)) {
			return unverified
		}
		t.providers = append(t.providers, p)
		return nil
	})
	if e != nil {
		return e
	}
	return r.rows("SELECT DISTINCT thread_id FROM projection_thread_messages UNION SELECT DISTINCT thread_id FROM "+v2+"messages UNION SELECT DISTINCT thread_id FROM projection_thread_sessions", func(row object) error {
		if s.data[str(row["thread_id"])] == nil {
			return unverified
		}
		return nil
	})
}

func envValue(instance object, name string) (string, error) {
	v, hasEnv := instance["environment"]
	if !hasEnv {
		return "", nil
	}
	var values []any
	matches := func(key string) bool {
		return key == name || filepath.Separator == '\\' && strings.EqualFold(key, name)
	}
	switch d := v.(type) {
	case map[string]any:
		for key, value := range d {
			if matches(key) {
				values = append(values, value)
			}
		}
	case []any:
		for _, entry := range d {
			if kv, ok := entry.(map[string]any); ok && matches(str(kv["name"])) {
				values = append(values, kv["value"])
			}
		}
	default:
		return "", problem("provider_environment_unverified")
	}
	if len(values) == 0 {
		return "", nil
	}
	if len(values) != 1 || strings.TrimSpace(str(values[0])) == "" {
		return "", problem("provider_environment_unverified")
	}
	return str(values[0]), nil
}

func (s *selection) inventory(b store) inventory {
	key := b.engine + "\x00" + b.root + "\x00" + b.agent
	if hit, ok := s.cache[key]; ok {
		return hit
	}
	inv := inventory{ids: map[string]bool{}}
	if b.engine == "codex" {
		inv.ids, inv.err = native.BindingIDs(b.root)
	} else {
		rows, e := records.BindingHandles(b.engine, b.root, b.agent)
		inv.err = e
		for _, row := range rows {
			id := str(row["record_id"])
			if b.engine == "pi" {
				id = nativeKey("pi", str(row["path"]))
				if str(row["cwd"]) == "" || id == "" || inv.ids[id] {
					inv.err = unverified
				}
			}
			inv.ids[id] = true
		}
	}
	s.cache[key] = inv
	return inv
}

type catalogFailure struct{ backend, root string }

func (e catalogFailure) Error() string { return "native_inventory_incomplete" }

func (s *selection) bindAll() error {
	failures := blockList{}
	byRoot := map[catalogFailure]object{}
	for _, id := range listKeys(s.data) {
		t := s.data[id]
		b, e := s.bind(t)
		if e == nil {
			s.stores[id] = b
			continue
		}
		var cf catalogFailure
		if errors.As(e, &cf) {
			failure := byRoot[cf]
			if failure == nil {
				details := object{"engine": cf.backend, "root": cf.root, "stage": "native_catalog",
					"errors": []object{{"source": "native_catalog", "error_type": "native_inventory_incomplete"}}}
				failure = object{"blocker_code": "native_inventory_incomplete", "details": details, "affected_thread_ids": []string{}}
				byRoot[cf] = failure
				failures = append(failures, failure)
			}
			failure["affected_thread_ids"] = append(failure["affected_thread_ids"].([]string), id)
			continue
		}
		msg := "native_binding_unverified"
		var p problem
		if errors.As(e, &p) {
			msg = string(p)
		}
		failures = append(failures, object{"blocker_code": msg, "thread_id": id})
	}
	if len(failures) > 0 {
		return failures
	}
	return nil
}
func (s *selection) bind(t *thread) (store, error) {
	b := store{id: t.id, engine: t.backend(), instance: t.instance}
	if t.legacy {
		return b, problem("legacy_thread_binding_unverified")
	}
	imported := s.imports[t.id]
	if imported != nil {
		if imported.engine != b.engine || imported.instance != b.instance {
			return b, problem("import_provider_binding_unproven")
		}
		for _, p := range t.providers {
			if p.id != "" && p.id != imported.native {
				return b, problem("import_provider_binding_unproven")
			}
		}
		root, present, e := imported.root()
		if e != nil {
			return b, e
		}
		b.root = root
		b.imported = imported
		inv := s.inventory(b)
		if inv.err != nil {
			return b, catalogFailure{b.engine, b.root}
		}
		b.ids = inv.ids
		if present && !inv.ids[imported.native] {
			return b, problem("import_transcript_native_identity_unproven")
		}
		return b, nil
	}
	inst, ok := s.settings[t.instance].(map[string]any)
	if !ok && !has(s.settings, t.instance) && (t.instance == "pi" || t.instance == "codex" || t.instance == "claudeAgent") {
		inst = object{"driver": t.instance}
		ok = true
	}
	driver := str(inst["driver"])
	if !ok || driver == "" || t.driver != driver && t.driver != t.instance {
		return b, problem("provider_instance_unverified")
	}
	if b.engine == "" {
		return b, problem("provider_cleanup_unsupported")
	}
	if b.engine != engine(driver) {
		return b, problem("provider_instance_unverified")
	}
	cfg, ok := defaultObject(inst, "config")
	if !ok {
		return b, problem("provider_configuration_unverified")
	}
	if b.engine == "antigravity" {
		return s.antigravity(b, t, inst, cfg, true)
	}
	strong := map[string]bool{}
	for _, p := range t.providers {
		if p.strength == "strong" && p.id != "" {
			strong[nativeKey(b.engine, p.id)] = true
		}
	}
	var e error
	if b.engine == "pi" {
		if cfg["launchArgs"] != nil && str(cfg["launchArgs"]) != "" {
			return b, problem("pi_launch_arguments_require_explicit_binding")
		}
		if x, exists := cfg["launchArgs"]; exists && x != nil {
			if _, ok := x.(string); !ok {
				return b, problem("pi_launch_arguments_require_explicit_binding")
			}
		}
		agent, e := envValue(inst, "PI_CODING_AGENT_DIR")
		if e != nil {
			return b, e
		}
		root, e := envValue(inst, "PI_CODING_AGENT_SESSION_DIR")
		if e != nil {
			return b, e
		}
		b.agent, e = ordinary(first(agent, filepath.Join(s.home, ".pi", "agent")))
		if e != nil {
			return b, e
		}
		b.root, e = ordinary(first(root, filepath.Join(b.agent, "sessions")))
		if e != nil {
			return b, e
		}
		if len(strong) == 0 && agent == "" && root == "" {
			return b, problem("native_root_unproven")
		}
	} else {
		homePath := str(cfg["homePath"])
		if cfg["homePath"] != nil && strings.TrimSpace(homePath) == "" {
			return b, problem("provider_home_unverified")
		}
		envKey, fallback := "CODEX_HOME", ".codex"
		if b.engine == "claude" {
			envKey, fallback = "CLAUDE_CONFIG_DIR", ".claude"
		}
		root := homePath
		if root == "" {
			root, e = envValue(inst, envKey)
			if e != nil {
				return b, e
			}
		}
		if len(strong) == 0 && homePath == "" {
			return b, problem("native_root_unproven")
		}
		b.root, e = ordinary(first(root, filepath.Join(s.home, fallback)))
		if e != nil {
			return b, e
		}
		if b.engine == "codex" && cfg["binaryPath"] != nil {
			raw := str(cfg["binaryPath"])
			if raw == "" && cfg["binaryPath"] != "" {
				return b, problem("provider_binary_unverified")
			}
			if raw != "" {
				if clean(raw) == "" {
					return b, problem("provider_binary_unverified")
				}
				physical, err := filepath.EvalSymlinks(raw)
				if err != nil {
					return b, err
				}
				if !sameLocation(raw, physical) {
					return b, problem("provider_binary_unverified")
				}
				info, err := observe(physical, "file")
				if err != nil {
					return b, err
				}
				if _, err := proof(physical, info); err != nil {
					return b, err
				}
				b.binary, err = legacy.PhysicalPath(physical)
				if err != nil || !sameLocation(b.binary, raw) {
					return b, unverified
				}
			}
		}
	}
	inv := s.inventory(b)
	if inv.err != nil {
		return b, catalogFailure{b.engine, b.root}
	}
	b.ids = inv.ids
	for id := range strong {
		if !inv.ids[id] {
			return b, problem("native_ids_not_in_configured_home")
		}
	}
	return b, nil
}
