package environment

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

var platformDirs = []string{"win32-x64", "win32-arm64", "linux-x64", "linux-arm64", "darwin-arm64", "darwin-x64"}

func (inv *inventory) installations(selected []string, home, local, roaming, pf, t3, codex, visible string) {
	has := func(s string) bool { return slices.Contains(selected, s) }
	if has("codex-desktop") {
		c := "codex-desktop"
		bin := join(local, "OpenAI/Codex/bin")
		ns := names("codex")
		rows := inv.executables(c, "codex", bin, "codex_desktop_bin", ns, runtimeOptions{})
		rows = append(rows, inv.versioned(c, "codex", bin, "codex_desktop_bundle", ns, []string{""}, true, false)...)
		if pf != "" {
			for _, d := range inv.probe.Children(join(pf, "WindowsApps"), "codex_desktop_windowsapps", 4096) {
				if strings.HasPrefix(strings.ToLower(filepath.Base(d)), "openai.codex_") {
					for _, sub := range []string{"app/resources", "resources"} {
						rows = append(rows, inv.executables(c, "codex", join(d, sub), "codex_desktop_windowsapps", ns, runtimeOptions{})...)
					}
				}
			}
		}
		inv.bind(c, "codex", join(roaming, "Codex"), "desktop_bundle_and_profile", rows, bindingOptions{scope: "frontend_profile"})
		if local != "" {
			for _, d := range inv.probe.Children(join(local, "Packages"), "codex_desktop_profile", 4096) {
				if strings.HasPrefix(strings.ToLower(filepath.Base(d)), "openai.codex_") {
					inv.bind(c, "codex", d, "desktop_package_profile", nil, bindingOptions{scope: "frontend_profile"})
				}
			}
		}
	}
	if has("cindy") {
		inv.cindy(roaming)
	}
	if has("t3code") && t3 != "" {
		inv.t3Tools(t3)
	}
	if has("codex") {
		inv.codex(home, local, codex, visible)
	}
	if has("claude") {
		inv.claude(home, roaming)
	}
	if has("antigravity-cli") {
		for _, d := range []string{join(local, "agy/bin"), join(home, ".local/bin"), join(pf, "Google/antigravity-cli")} {
			inv.executables("antigravity-cli", "antigravity-cli", d, "antigravity_cli_install", names("agy"), runtimeOptions{})
		}
	}
	if has("antigravity-desktop") {
		c := "antigravity-desktop"
		rows := inv.executables(c, c, join(local, "Programs/antigravity"), "antigravity_desktop_install", []string{"Antigravity.exe"}, runtimeOptions{})
		inv.bind(c, c, join(roaming, "Antigravity"), "antigravity_desktop_profile", rows, bindingOptions{scope: "frontend_profile"})
	}
}
func (inv *inventory) cindy(roaming string) {
	if roaming == "" {
		return
	}
	for _, brand := range brands {
		root := join(roaming, brand)
		status := inv.probe.Inspect(root, "cindy_profile", "dir").Status
		if status != "missing" {
			inv.bind("cindy", "cindy", root, "cindy_profile", nil, bindingOptions{scope: "frontend_profile"})
		}
		if status != "present" {
			continue
		}
		var codex []Row
		add := func(dir, version, label string) {
			for _, n := range names("codex") {
				path := join(dir, n)
				if inv.probe.Inspect(path, label, "file").Status == "present" {
					codex = append(codex, inv.runtime("cindy", "codex", path, label, runtimeOptions{version: version}))
				}
			}
		}
		label := "cindy_codex_package"
		for _, d := range inv.probe.Children(join(root, "codex-package"), label, 128) {
			if v := release(filepath.Base(d), false); v != "" {
				add(join(d, "bin"), v, label)
			}
		}
		label = "cindy_codex_legacy"
		base := join(root, "codex")
		if inv.probe.Inspect(base, label, "dir").Status == "present" {
			add(base, "", label)
		}
		for _, d := range inv.probe.Children(base, label, 128) {
			v := inv.probe.Inspect(d, label, "")
			if v.Info == nil || !v.Info.IsDir() {
				continue
			}
			version := release(filepath.Base(d), false)
			add(d, version, label)
			for _, sub := range inv.probe.Children(d, label, 128) {
				if slices.Contains(names("codex"), filepath.Base(sub)) {
					continue
				}
				v = inv.probe.Inspect(sub, label, "")
				if v.Info != nil && v.Info.IsDir() {
					sv := release(filepath.Base(sub), false)
					if sv == "" {
						sv = version
					}
					add(sub, sv, label)
				}
			}
		}
		claude := inv.versioned("cindy", "claude", join(root, "claude-code"), "cindy_claude_code", names("claude"), []string{"", "bin"}, false, false)
		pi := inv.versioned("cindy", "pi", join(root, "pi"), "cindy_pi", names("pi"), []string{""}, false, false)
		ch, ph := join(root, "codex-home"), join(root, "pi-agent-home")
		inv.bind("cindy", "codex", ch, "cindy_codex_home", codex, bindingOptions{profile: root, selection: "layout_hint", config: inv.config(ch, "config.toml", "cindy_codex_config")})
		inv.bind("cindy", "claude", join(root, "claude-home"), "cindy_claude_home_candidate", claude, bindingOptions{profile: root})
		inv.bind("cindy", "pi", ph, "cindy_pi_agent_home", pi, bindingOptions{profile: root, selection: "layout_hint", config: inv.config(ph, "settings.json", "cindy_pi_config")})
	}
}
func (inv *inventory) claude(home, roaming string) {
	ns := names("claude")
	inv.executables("claude", "claude", join(home, ".local/bin"), "claude_native_bin", ns, runtimeOptions{})
	if home != "" {
		label := "claude_native_versions"
		for _, d := range inv.probe.Children(join(home, ".local/share/claude/versions"), label, 128) {
			v := release(strings.TrimSuffix(filepath.Base(d), ".exe"), false)
			if v == "" {
				continue
			}
			s := inv.probe.Inspect(d, label, "")
			if s.Info != nil && s.Info.IsDir() {
				inv.executables("claude", "claude", d, label, ns, runtimeOptions{version: v})
			} else if s.Status == "present" || s.Status == "redirected" {
				inv.runtime("claude", "claude", d, label, runtimeOptions{version: v})
			}
		}
	}
	if roaming == "" {
		return
	}
	npm := join(roaming, "npm")
	label := "claude_npm"
	for _, arch := range platformDirs[:2] {
		pkg := "@anthropic-ai/claude-code-" + arch
		for _, base := range []string{"node_modules", "node_modules/@anthropic-ai/claude-code/node_modules"} {
			root := join(join(npm, base), pkg)
			if inv.probe.Inspect(root, label, "dir").Status != "present" {
				continue
			}
			_, doc := inv.metadata(root, "package.json", label)
			v := release(str(doc, "version"), false)
			if doc != nil && (doc["name"] != pkg || v == "") {
				inv.probe.Warn(label, "metadata_schema_unknown", join(root, "package.json"))
				v = ""
			}
			for _, d := range []string{root, join(root, "bin")} {
				inv.executables("claude", "claude", d, label, []string{"claude.exe"}, runtimeOptions{version: v, source: "npm_package_manifest"})
			}
		}
	}
	inv.executables("claude", "claude", npm, "claude_npm_shim", []string{"claude.cmd", "claude.ps1", "claude"}, runtimeOptions{kind: "command_wrapper"})
	inv.executables("claude", "claude", join(npm, "node_modules/@anthropic-ai/claude-code/bin"), label, []string{"claude.exe"}, runtimeOptions{})
}
func (inv *inventory) markers(store, label string) []Row {
	if store == "" || inv.probe.Inspect(store, label, "dir").Status != "present" {
		return nil
	}
	var rows []Row
	for _, m := range [][3]string{{"brain", "brain", "dir"}, {"conversations", "conversations", "dir"}, {"summary_catalog", "conversation_summaries.db", "file"}, {"summary_catalog_wal", "conversation_summaries.db-wal", "file"}, {"summary_catalog_shm", "conversation_summaries.db-shm", "file"}} {
		path := join(store, m[1])
		rows = append(rows, Row{"kind": m[0], "path": path, "path_status": inv.probe.Inspect(path, label, m[2]).Status})
	}
	return rows
}

var acpNames = []string{"agy_acp_server.exe", "agy_acp_server.par"}

func digestName(s string) bool { return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" }
func (inv *inventory) t3Tools(root string) {
	t := join(root, "tools/codex")
	label := "t3code_tools"
	ns := names("codex")
	rows := inv.executables("t3code", "codex", t, label, ns, runtimeOptions{})
	bases := []string{t}
	for _, p := range platformDirs {
		bases = append(bases, join(t, p+"/versions"))
	}
	for _, b := range bases {
		rows = append(rows, inv.versioned("t3code", "codex", b, label, ns, []string{"", "bin"}, false, true)...)
	}
	if len(rows) > 0 {
		inv.bind("t3code", "codex", "", label, rows, bindingOptions{profile: root, scope: "unknown", selection: "layout_hint"})
	}
	base := join(root, "tools/antigravity-acp")
	label = "t3_antigravity_acp"
	acp := inv.executables("t3code", "antigravity-acp", base, label, acpNames, runtimeOptions{})
	for _, p := range platformDirs {
		platform := join(base, p)
		acp = append(acp, inv.versioned("t3code", "antigravity-acp", join(platform, "versions"), label, acpNames, []string{""}, true, false)...)
		const installer = "t3_antigravity_installer"
		obs, ptr := inv.metadata(platform, "active.json", installer)
		if ptr == nil {
			continue
		}
		id := str(ptr, "releaseId")
		if !digestName(id) {
			inv.probe.Warn(installer, "metadata_schema_unknown", str(obs, "path"))
			continue
		}
		dir := join(platform, "versions/"+id)
		_, m := inv.metadata(dir, ".install-complete.json", installer)
		version := release(str(m, "version"), false)
		files := []string{"agy_acp_server.par", "localharness_external"}
		if strings.HasPrefix(p, "win32-") {
			files = []string{"agy_acp_server.exe", "localharness_external.exe"}
		}
		ok := m["releaseId"] == id && version != ""
		for i, key := range []string{"executable", "harness"} {
			if !ok {
				break
			}
			spec, _ := m[key].(map[string]any)
			bytes, _ := spec["bytes"].(json.Number)
			size, err := bytes.Int64()
			ok = spec["name"] == files[i] && err == nil && size > 0
			if ok {
				v := inv.probe.Inspect(join(dir, files[i]), installer, "file")
				ok = v.Info != nil && v.Info.Size() == size
			}
		}
		if !ok {
			inv.probe.Warn(installer, "unverified_installer_pointer", str(obs, "path"))
			continue
		}
		r := inv.runtime("t3code", "antigravity-acp", join(dir, files[0]), label, runtimeOptions{})
		if r != nil {
			r["version"] = version
			r["version_source"] = "t3_managed_install_manifest"
			if r["selection"] == "unknown" {
				r["selection"] = "installer_pointer"
			}
			if !slices.ContainsFunc(acp, func(q Row) bool { return q["id"] == r["id"] }) {
				acp = append(acp, r)
			}
		}
	}
	for _, r := range acp {
		path := str(r, "path")
		helper := "localharness_external"
		if filepath.Ext(path) == ".exe" {
			helper += ".exe"
		}
		f := join(filepath.Dir(path), helper)
		s := inv.probe.Inspect(f, label, "file").Status
		r["companion"] = Row{"path": f, "path_status": s}
		if r["path_status"] == "present" && s != "present" {
			inv.finding("managed_acp_helper_unavailable", "warning", "A T3 Antigravity ACP candidate lacks a verified companion executable.", r)
		}
	}
	profiles := join(root, "userdata/providers/antigravity")
	inv.bind("t3code", "antigravity-acp", profiles, "t3code_antigravity_profiles", acp, bindingOptions{scope: "provider_profiles", selection: "layout_hint"})
	label = "t3code_antigravity_instance_layout"
	for _, profile := range inv.probe.Children(profiles, label, 128) {
		if !digestName(filepath.Base(profile)) {
			continue
		}
		store := join(profile, "antigravity-acp")
		if inv.probe.Inspect(store, label, "dir").Status == "missing" {
			continue
		}
		inv.bind("t3code", "antigravity-acp", store, label, nil, bindingOptions{profile: profile, selection: "layout_hint", config: inv.config(store, "settings.json", label), markers: inv.markers(store, label)})
	}
}
