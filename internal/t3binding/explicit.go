package t3binding

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

// ExplicitReferences projects v2 provider handles and all historical restore
// handles from the same database snapshot used to render the frontend rows.
// A binding names a store even when its former native record is now absent.
func ExplicitReferences(ctx context.Context, tx *sql.Tx, root string, engines map[string]string, agy map[string]map[string]any, config map[string]any) (map[string][]string, error) {
	r := reader{ctx: ctx, tx: tx}
	if _, e := t3schema.InventoryVersion(ctx, tx); e != nil {
		return nil, errors.New("t3code_offline_restore_schema_unverified")
	}
	s := selection{root: root, data: map[string]*thread{}, imports: map[string]*provenance{}, stores: map[string]store{}}
	if e := s.load(r); e != nil {
		return nil, e
	}
	if e := s.readImports(r); e != nil {
		return nil, e
	}
	for id, t := range s.data {
		backend := engines[id]
		if t.legacy || backend == "" {
			return nil, errors.New("t3code_thread_native_root_unbound")
		}
		if t.backend() != backend {
			return nil, errors.New("provider_binding_conflict")
		}
		for _, p := range t.providers {
			if engine(first(p.driver, p.name)) != backend {
				return nil, errors.New("provider_binding_conflict")
			}
		}
		s.stores[id] = store{id: id, engine: backend, instance: t.instance}
	}
	out := map[string][]string{}
	seen := map[[2]string]bool{}
	err := s.history(r, func(h handle) error {
		key := [2]string{h.thread, h.id}
		if !seen[key] {
			out[h.thread] = append(out[h.thread], h.id)
			seen[key] = true
		}
		return nil
	})
	if err == nil && len(agy) > 0 {
		// The original manifest can outlive a deleted thread. Read-only
		// inventory still verifies the launch of every surviving instance.
		active := map[string]object{}
		for id, binding := range agy {
			if s.data[id] != nil {
				active[id] = binding
			}
		}
		err = s.explicitAntigravity(r, active, config, out)
	}
	return out, err
}

// JointProvider is the one native store participating in this transaction.
// Pi's agent directory and session root are independent locations.
type JointProvider struct {
	PiBinary                            *string
	Engine, Root, AgentDir, CodexBinary string
	Runtimes                            []string
	Antigravity                         map[string]map[string]any
}

func (p JointProvider) matches(instance object) bool {
	cfg, ok := defaultObject(instance, "config")
	if !ok || engine(str(instance["driver"])) != p.Engine || cfg["launchArgs"] != nil && cfg["launchArgs"] != "" {
		return false
	}
	// Nightly discards the instance settings when environment is an object.
	if _, supplied := instance["environment"]; supplied && p.Engine != "codex" {
		if _, ok := instance["environment"].([]any); !ok {
			return false
		}
	}
	if p.Engine == "antigravity" {
		// explicitAntigravity also checks competing per-instance copies.
		return len(p.Antigravity) != 0
	}
	bin := clean(str(cfg["binaryPath"]))
	if p.Engine == "codex" {
		if !sameLocation(bin, p.CodexBinary) {
			return false
		}
	} else if !slices.ContainsFunc(p.Runtimes, func(path string) bool { return sameLocation(path, bin) }) {
		return false
	}
	if p.Engine == "pi" {
		agent, e := envValue(instance, "PI_CODING_AGENT_DIR")
		sessions, err := envValue(instance, "PI_CODING_AGENT_SESSION_DIR")
		return e == nil && err == nil && sameLocation(clean(agent), p.AgentDir) && sameLocation(clean(sessions), p.Root) &&
			(cfg["homePath"] == nil || cfg["homePath"] == "")
	}
	key := "CODEX_HOME"
	if p.Engine == "claude" {
		key = "CLAUDE_CONFIG_DIR"
	}
	override, err := envValue(instance, key)
	return err == nil && (override == "" || sameLocation(clean(override), p.Root)) && sameLocation(clean(str(cfg["homePath"])), p.Root)
}

// JointReferences qualifies current handles against every restore source in
// the same replica. The caller checks relationships, workflow and settle state.
func JointReferences(ctx context.Context, tx *sql.Tx, profile, settingsDigest string, provider JointProvider, approved []string) (map[string][]string, error) {
	if _, err := t3schema.InventoryVersion(ctx, tx); err != nil {
		return nil, errors.New("t3code_offline_restore_schema_unverified")
	}
	raw, source, err := readRes(filepath.Join(profile, "userdata", "settings.json"), 1<<20, true)
	if err != nil || source.stamp.Digest != settingsDigest {
		return nil, errors.New("t3code_provider_settings_unverified")
	}
	// Discovery may infer a default from legacy settings. A joint approval
	// needs the actual persisted instance named by every provider thread.
	decoded, err := hostfs.DecodeJSON(raw)
	cfgDoc, _ := decoded.(object)
	instances, ok := cfgDoc["providerInstances"].(object)
	if err != nil || !ok {
		return nil, errors.New("t3code_provider_instances_required")
	}
	r := reader{ctx: ctx, tx: tx}
	s := selection{root: profile, data: map[string]*thread{}, imports: map[string]*provenance{}, stores: map[string]store{}}
	if err = s.load(r); err != nil {
		return nil, errors.New("t3code_thread_ownership_unverified")
	}
	if err = s.readImports(r); err != nil {
		return nil, errors.New("t3code_import_history_unverified")
	}
	out := map[string][]string{}
	for id, t := range s.data {
		instance, ok := instances[t.instance].(object)
		if t.legacy || t.backend() != provider.Engine || !ok || !provider.matches(instance) {
			return nil, errors.New("t3code_provider_instance_binding_conflict")
		}
		if provider.Engine == "pi" && provider.PiBinary != nil {
			cfg, _ := defaultObject(instance, "config")
			bin := clean(str(cfg["binaryPath"]))
			if *provider.PiBinary != "" && !sameLocation(*provider.PiBinary, bin) {
				return nil, errors.New("t3code_mixed_pi_runtimes")
			}
			*provider.PiBinary = bin
		}
		s.stores[id] = store{id: id, engine: provider.Engine, instance: t.instance}
		out[id] = nil
		for _, p := range t.providers {
			driver := first(p.driver, p.name)
			if p.instance != t.instance || engine(driver) != provider.Engine || p.strength != "strong" || !nativeValid(driver, p.id) {
				return nil, errors.New("t3code_strong_provider_reference_required")
			}
			out[id] = append(out[id], p.id)
		}
		if imp := s.imports[id]; imp != nil {
			origin, present, err := imp.root()
			if err != nil || imp.instance != t.instance || imp.engine != provider.Engine || !sameLocation(origin, provider.Root) ||
				len(imp.paths) != 1 || !present && !slices.Contains(approved, imp.native) {
				return nil, errors.New("t3code_import_provider_binding_conflict")
			}
			for _, ref := range out[id] {
				if ref != imp.native {
					return nil, errors.New("t3code_import_native_handle_conflict")
				}
			}
		}
	}
	err = s.history(r, func(h handle) error {
		if h.instance != "" && h.instance != s.stores[h.thread].instance || !slices.Contains(out[h.thread], h.id) {
			return errors.New("t3code_historical_handle_conflict")
		}
		return nil
	})
	if err != nil {
		return nil, errors.New("t3code_historical_handle_unverified")
	}
	if err = s.explicitAntigravity(r, provider.Antigravity, cfgDoc, out); err != nil {
		return nil, err
	}
	return out, nil
}
