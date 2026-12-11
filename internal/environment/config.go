package environment

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func (inv *inventory) metadata(root, relative, label string) (Row, Row) {
	path := join(root, relative)
	v := inv.probe.Inspect(path, label, "file")
	ob := Row{"path": path, "path_status": v.Status, "schema_status": "unknown"}
	if v.Info == nil {
		return ob, nil
	}
	if v.Info.Size() > 256*1024 {
		inv.probe.Warn(label, "metadata_budget_exceeded", path)
		return ob, nil
	}
	raw, e := hostfs.ReadMetadata(path, v.Info, 256*1024)
	var value any
	if e == nil {
		value, e = hostfs.DecodeJSON(raw)
	}
	if e != nil {
		inv.probe.Warn(label, "metadata_unreadable_or_invalid", path)
		return ob, nil
	}
	data, ok := value.(map[string]any)
	if !ok {
		inv.probe.Warn(label, "metadata_schema_unknown", path)
		return ob, nil
	}
	return ob, Row(data)
}

type hint struct {
	engine       string
	binary, home *string
	enabled      *bool
}

func optString(o map[string]any, k string) *string {
	if s, ok := o[k].(string); ok {
		return &s
	}
	return nil
}
func (inv *inventory) hints(c, root string) (Row, []hint) {
	label := c + "_config"
	f := "config.json"
	if c == "t3code" {
		f = "userdata/settings.json"
	}
	ob, data := inv.metadata(root, f, label)
	var hints []hint
	if data == nil {
		return ob, nil
	}
	var providers map[string]any
	var keys [][2]string
	if c == "paseo" {
		agents, _ := data["agents"].(map[string]any)
		providers, _ = agents["providers"].(map[string]any)
		if data["version"] != json.Number("1") {
			providers = nil
		}
		keys = [][2]string{{"codex", "codex"}, {"claude", "claude"}, {"pi", "pi"}, {"antigravity", "antigravity-cli"}}
	} else {
		providers, _ = data["providerInstances"].(map[string]any)
		if _, exists := data["version"]; exists {
			providers = nil
		}
		keys = [][2]string{{"codex", "codex"}, {"claudeAgent", "claude"}, {"antigravity", "antigravity-acp"}}
	}
	if providers == nil {
		inv.probe.Warn(label, "metadata_schema_unknown", str(ob, "path"))
		return ob, nil
	}
	ob["schema_status"] = "known_projection"
	for _, key := range keys {
		r, ok := providers[key[0]].(map[string]any)
		if !ok {
			continue
		}
		h := hint{engine: key[1]}
		if c == "paseo" {
			if _, exists := r["extends"]; exists {
				continue
			}
			if r["command"] != nil {
				cmd, _ := r["command"].([]any)
				if len(cmd) == 0 {
					inv.probe.Warn(label, "provider_command_shape_unknown", str(ob, "path"))
					continue
				}
				b, ok := cmd[0].(string)
				if !ok {
					inv.probe.Warn(label, "provider_command_shape_unknown", str(ob, "path"))
					continue
				}
				h.binary = &b
			}
			if b, ok := r["enabled"].(bool); ok {
				h.enabled = &b
			}
		} else {
			if r["driver"] != key[0] {
				continue
			}
			cfg := map[string]any{}
			valid := true
			if v, p := r["config"]; p {
				cfg, valid = v.(map[string]any)
			}
			if v, p := r["environment"]; p {
				_, ok := v.(map[string]any)
				valid = valid && ok
			}
			enabled := true
			for _, obj := range []map[string]any{r, cfg} {
				if v, p := obj["enabled"]; p {
					if v == nil {
						enabled = false
					} else if b, ok := v.(bool); ok {
						enabled = enabled && b
					} else {
						valid = false
					}
				}
			}
			h.binary = optString(cfg, "binaryPath")
			h.home = optString(cfg, "homePath")
			if !valid || cfg["binaryPath"] != nil && h.binary == nil || cfg["homePath"] != nil && h.home == nil {
				inv.probe.Warn(label, "provider_setting_shape_unknown", str(ob, "path"))
				continue
			}
			if h.engine == "antigravity-acp" {
				h.home = nil
			}
			h.enabled = &enabled
		}
		hints = append(hints, h)
	}
	return ob, hints
}
func (inv *inventory) configure(client, profile string, ob Row, h hint) {
	engine := h.engine
	via := client + "_config"
	opts := bindingOptions{config: maps.Clone(ob), profile: profile, selection: "configured_hint", scope: "configured_native_profile", enabled: h.enabled}
	var row Row
	if h.binary != nil {
		raw := *h.binary
		path := hostfs.Local(raw)
		var allowed []string
		if engine == "antigravity-acp" {
			allowed = append(allowed, acpNames...)
			for _, n := range []string{"agy", "antigravity"} {
				for _, s := range []string{"", ".exe", ".cmd", ".bat"} {
					allowed = append(allowed, n+s)
				}
			}
		} else {
			for _, n := range commands[engine] {
				for _, s := range suffixes {
					allowed = append(allowed, n+s)
				}
			}
		}
		name := strings.ToLower(filepath.Base(strings.ReplaceAll(raw, "\\", "/")))
		cliACP := engine == "antigravity-acp" && slices.Contains(allowed, name) && !slices.Contains(acpNames, name)
		switch {
		case path != "" && slices.Contains(allowed, strings.ToLower(filepath.Base(path))):
			actual := engine
			if cliACP {
				actual = "antigravity-cli"
			}
			row = inv.runtime(client, actual, path, via, runtimeOptions{owner: "unverified", includeMissing: true})
			opts.config["binary_setting"] = "absolute_path"
		case raw == "" || slices.Contains(allowed, strings.ToLower(raw)):
			opts.config["binary_setting"] = "default_or_command_name"
		default:
			opts.config["binary_setting"] = "unverified"
		}
		if cliACP && opts.config["binary_setting"] != "unverified" {
			opts.config["launch_mode_hint"] = "cli_acp"
			opts.config["native_cleanup_status"] = "unsupported_cli_acp"
			opts.scope = "unknown"
		}
	}
	store := ""
	if h.home != nil && *h.home != "" {
		store = hostfs.Local(*h.home)
		s := "absolute_path"
		if store == "" {
			s = "unverified"
		}
		opts.config["home_setting"] = s
	}
	inv.bind(client, engine, store, via, []Row{row}, opts)
	if row != nil && row["path_status"] != "present" && (h.enabled == nil || *h.enabled) {
		sev := "info"
		if row["path_status"] == "missing" {
			sev = "warning"
		}
		key := identifier("binding", client, engine, store, str(row, "id"), profile, via)
		inv.finding("configured_executable_unavailable", sev, client+" has a configured "+engine+" executable that was not verified.", row, inv.byBinding[key])
	}
}
func (inv *inventory) frontend(client, root, local, roaming string) {
	desktop := "Paseo"
	if client == "t3code" {
		desktop = "T3 Code"
	}
	inv.executables(client, client, join(local, "Programs/"+desktop), client+"_desktop", []string{desktop + ".exe"}, runtimeOptions{})
	if client == "t3code" {
		inv.executables(client, client, join(local, "Programs/t3code"), client+"_desktop", []string{"T3 Code.exe", "T3 Code (Nightly).exe"}, runtimeOptions{})
	}
	var rows []Row
	for _, r := range inv.runtimes {
		if r["client"] == client && r["engine"] == client {
			rows = append(rows, r)
		}
	}
	if root != "" {
		ob, hints := inv.hints(client, root)
		inv.bind(client, client, root, client+"_profile", rows, bindingOptions{config: ob, scope: "frontend_profile"})
		for _, h := range hints {
			inv.configure(client, root, ob, h)
		}
	}
	names := []string{desktop}
	if client == "t3code" {
		names = append(names, "t3code-v2")
	}
	if roaming != "" {
		for _, name := range names {
			inv.bind(client, client, join(roaming, name), client+"_desktop_profile", nil, bindingOptions{scope: "frontend_profile"})
		}
	}
	if client == "paseo" && root != "" {
		label := "paseo_antigravity_backup"
		backup := join(root, "antigravity-provider.bak")
		s := inv.probe.Inspect(backup, label, "dir").Status
		if s != "missing" {
			opts := bindingOptions{scope: "unclassified_artifact", profile: root}
			if s == "present" {
				ob, m := inv.metadata(backup, "paseo-plugin.json", label)
				opts.config = ob
				if m["id"] == "antigravity-provider" {
					opts.scope = "legacy_plugin_candidate"
					ob["schema_status"] = "known_projection"
				}
			}
			inv.bind(client, client, backup, label, nil, opts)
		}
	}
}
