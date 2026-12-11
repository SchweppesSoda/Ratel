package t3binding

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
)

var explicitUnbound = errors.New("t3code_antigravity_instance_binding_conflict")

// A bound restore handle can survive the original conversation. Check the
// per-instance launch and any competing copies, not transcript contents.
func (s *selection) explicitAntigravity(r reader, bindings map[string]map[string]any, config object, handles map[string][]string) error {
	if len(bindings) == 0 {
		return nil
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return explicitUnbound
	}
	s.home = home
	s.binaries = map[string]resource{}
	s.metadata = map[string]resource{}
	instances, _ := config["providerInstances"].(map[string]any)
	for _, b := range bindings {
		inst, _ := instances[str(b["provider_instance_id"])].(map[string]any)
		if inst["driver"] != "antigravity" {
			return errors.New("antigravity_cli_provider_selection_unproven")
		}
	}
	// Generic discovery may fall back to the default provider name. Here
	// the persisted instance itself must match the manifest.
	if err := r.rows("SELECT thread_id,provider_instance_id FROM "+v2+"threads", func(row object) error {
		b := bindings[str(row["thread_id"])]
		if b != nil && row["provider_instance_id"] != b["provider_instance_id"] {
			return explicitUnbound
		}
		return nil
	}); err != nil {
		return err
	}
	for id, b := range bindings {
		t := s.data[id]
		instance := str(b["provider_instance_id"])
		if t == nil || t.instance != instance || t.backend() != "antigravity" {
			return explicitUnbound
		}
		for _, p := range t.providers {
			if p.instance != instance {
				return explicitUnbound
			}
		}
		inst, _ := instances[instance].(map[string]any)
		cfg, ok := defaultObject(inst, "config")
		if !ok || cfg["homePath"] != nil && cfg["homePath"] != "" || cfg["launchArgs"] != nil && cfg["launchArgs"] != "" {
			return errors.New("antigravity_cli_provider_command_unqualified")
		}
		// Check all historical handles on the same snapshot, including those
		// no longer present in provider_threads.
		history := thread{}
		for _, native := range handles[id] {
			if !trajectoryID.MatchString(native) {
				return explicitUnbound
			}
			history.providers = append(history.providers, provider{id: native, strength: "strong"})
		}
		expected := str(b["cli_binary"])
		acp, _ := b["acp_runtime_binaries"].([]any)
		if len(acp) != 0 {
			expected = filepath.Join(filepath.Dir(str(acp[0])), "agy_acp_server.exe")
		} else if clean(str(cfg["binaryPath"])) == "" {
			return errors.New("antigravity_cli_runtime_resolution_unproven")
		}
		if named := str(cfg["binaryPath"]); named != "" && clean(named) != clean(expected) {
			return errors.New("antigravity_cli_provider_selection_changed")
		}
		selected, err := s.antigravity(s.stores[id], &history, inst, cfg, false)
		if err != nil || !sameLocation(selected.root, clean(str(b["root"]))) {
			return explicitUnbound
		}
		if len(acp) != 0 {
			if len(selected.acp) != 2 || len(acp) != 2 {
				return explicitUnbound
			}
			for _, path := range acp {
				if !slices.Contains(selected.acp, clean(str(path))) {
					return explicitUnbound
				}
			}
		} else if selected.layout != str(b["native_layout"]) || selected.cli != clean(expected) || !sameLocation(selected.cliHome, clean(str(b["cli_user_home"]))) {
			return explicitUnbound
		}
	}
	for name, old := range s.metadata {
		_, now, err := readRes(name, 256<<10, true)
		if err != nil || old != now {
			return explicitUnbound
		}
	}
	return nil
}
