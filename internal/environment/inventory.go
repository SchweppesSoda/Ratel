// Package environment inventories candidate executables without launching them.
package environment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type Row map[string]any
type Options struct {
	Home, AppData, LocalAppData string
	PathValue                   *string
	Clients                     []string
	// An explicit environment replaces the inherited one, including an empty map.
	Env       map[string]string
	Processes []string
	Probe     *hostfs.Probe
}
type inventory struct {
	probe     *hostfs.Probe
	runtimes  []Row
	bindings  []Row
	findings  []Row
	byRuntime map[string]Row
	byBinding map[string]Row
	processes map[string]bool
	aliases   map[string][]Row
}

var clients = []string{"codex", "codex-desktop", "claude", "pi", "cindy", "paseo", "t3code", "antigravity-cli", "antigravity-desktop"}
var brands = []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"}
var suffixes = []string{".exe", ".com", ".cmd", ".bat", ".ps1", ""}
var commands = map[string][]string{"codex": {"codex"}, "claude": {"claude"}, "pi": {"pi"}, "paseo": {"paseo"}, "t3code": {"t3", "t3code"}, "antigravity-cli": {"agy"}}
var semver = regexp.MustCompile(`^v?[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(?:-[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*)?(?:\+[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*)?$`)
var suggestions = map[string]string{
	"multiple_path_candidates":          "Compare executable paths in the shell or client that launches this engine.",
	"multiple_runtime_candidates":       "Check the client's selected executable or installer state before changing an installation.",
	"same_observed_file":                "Compare the observed names and link count with the owning installer before changing a file.",
	"client_not_observed":               "Check the host profile, PATH, or the client's installation settings.",
	"configured_executable_unavailable": "Check the configured path on the host running this client.",
	"managed_acp_helper_unavailable":    "Check the runtime and helper together in T3 Code's provider settings.",
	"inventory_partial":                 "Review coverage issues and inspect the skipped location in its owning client.",
}
var limits = []string{
	"Known local layouts and absolute PATH entries only; unverified redirects and remote paths are skipped.",
	"No binaries run, signatures checked, or live processes enumerated.",
	"PATH order and filesystem presence do not prove launch selection, version, or usability.",
	"Configured paths are observations of known built-in provider fields only; effective settings may differ.",
	"File identities cover observed paths only; equal content, sign-in, and record identity are not inferred.",
	"Authentication files, record databases, transcripts, and environment secrets are not read.",
}

func identifier(kind string, values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return kind + ":" + hex.EncodeToString(sum[:12])
}
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func str(r Row, k string) string { v, _ := r[k].(string); return v }
func join(base, relative string) string {
	if base == "" {
		return ""
	}
	return filepath.Join(base, relative)
}
func names(stem string) []string { return []string{stem + ".exe", stem} }
func release(value string, installer bool) string {
	if installer {
		for _, target := range []string{"-x86_64-pc-windows-msvc", "-aarch64-pc-windows-msvc"} {
			value = strings.TrimSuffix(value, target)
		}
	}
	if len(value) <= 64 && semver.MatchString(value) {
		return strings.TrimPrefix(value, "v")
	}
	return ""
}
func (inv *inventory) root(raw, label, home string) string {
	if raw == "" {
		return ""
	}
	if home != "" && (strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~\\")) {
		raw = home + string(filepath.Separator) + raw[2:]
	}
	path := hostfs.Local(raw)
	if path == "" {
		inv.probe.Warn(label, "nonlocal_or_opaque_path", "")
	}
	return path
}
func (inv *inventory) finding(code, severity, message string, rows ...Row) {
	ids := []string{}
	for _, row := range rows {
		ids = append(ids, str(row, "id"))
	}
	sort.Strings(ids)
	inv.findings = append(inv.findings, Row{"code": code, "severity": severity, "message": message, "affected_ids": slices.Compact(ids), "suggestion": suggestions[code]})
}

type runtimeOptions struct {
	version, source, kind, owner string
	includeMissing               bool
}

func (inv *inventory) runtime(client, engine, path, via string, opts runtimeOptions) Row {
	key := engine + "\x00" + path
	r := inv.byRuntime[key]
	if r == nil {
		v := inv.probe.Inspect(path, via, "file")
		if hostfs.Local(path) == "" || (v.Status == "missing" || v.Status == "path_budget_exceeded") && !opts.includeMissing {
			return nil
		}
		owner := opts.owner
		if owner == "" {
			owner = client
			if slices.Contains([]string{"codex", "pi", "claude", "antigravity-cli"}, client) {
				owner = "standalone"
			}
		}
		kind := opts.kind
		if kind == "" {
			kind = "executable"
		}
		source := opts.source
		if opts.version == "" {
			source = "unknown"
		} else if source == "" {
			source = "layout_version_label"
		}
		selection := "unknown"
		if v.Status == "present" && inv.processes[path] {
			selection = "observed_process_path"
		}
		r = Row{"id": identifier("runtime", engine, path), "client": client, "engine": engine, "owner": owner, "kind": kind, "path": path, "path_status": v.Status, "version": nullable(opts.version), "version_source": source, "selection": selection, "discovered_via": []string{}}
		if v.Info != nil {
			if id, ok := hostfs.Identity(path, v.Info); ok {
				r["file_identity"] = Row{"device_id": id.Device, "file_id": json.Number(id.File), "nlink": id.Links, "observed_runtime_ids": []string{}, "alias_coverage_complete": false}
			}
		}
		inv.byRuntime[key] = r
		inv.runtimes = append(inv.runtimes, r)
	}
	if vias := r["discovered_via"].([]string); !slices.Contains(vias, via) {
		r["discovered_via"] = append(vias, via)
	}
	return r
}
func (inv *inventory) executables(client, engine, dir, via string, ns []string, opts runtimeOptions) []Row {
	var rows []Row
	if dir == "" || inv.probe.Inspect(dir, via, "dir").Status != "present" {
		return rows
	}
	for _, name := range ns {
		if row := inv.runtime(client, engine, join(dir, name), via, opts); row != nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// Cindy's Pi self-updater appends a per-install randomUUID to the
// release directory. Retain the full path in runtime identity only.
var piInstallSuffix = regexp.MustCompile(`-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func (inv *inventory) versioned(client, engine, dir, via string, ns, subdirs []string, unversioned, installer bool) []Row {
	var rows []Row
	if dir == "" {
		return rows
	}
	for _, path := range inv.probe.Children(dir, via, 128) {
		label := filepath.Base(path)
		if via == "cindy_pi" {
			label = piInstallSuffix.ReplaceAllString(label, "")
		}
		v := release(label, installer)
		if v == "" && !unversioned {
			continue
		}
		if inv.probe.Inspect(path, via, "dir").Status != "present" {
			continue
		}
		for _, sub := range subdirs {
			rows = append(rows, inv.executables(client, engine, join(path, sub), via, ns, runtimeOptions{version: v})...)
		}
	}
	return rows
}
func (inv *inventory) alias(path string, target Row, via string) Row {
	row := Row{"id": identifier("runtime", "codex", path), "client": "codex", "engine": "codex", "owner": "standalone", "kind": "installer_alias", "path": path, "path_status": "present", "version": target["version"], "version_source": "unknown", "discovered_via": []string{via}, "alias_target_id": target["id"], "selection": "installer_pointer"}
	if target["version"] != nil {
		row["version_source"] = "installer_alias_target_label"
	}
	if inv.processes[path] {
		row["selection"] = "observed_process_path"
	}
	inv.byRuntime["codex\x00"+path] = row
	inv.runtimes = append(inv.runtimes, row)
	dir := filepath.Dir(path)
	inv.aliases[dir] = append(inv.aliases[dir], row)
	return row
}
func (inv *inventory) codex(home, local, store, visible string) {
	bin := join(local, "Programs/OpenAI/Codex/bin")
	if visible != "" {
		bin = inv.root(visible, "CODEX_INSTALL_DIR", home)
	}
	ns := names("codex")
	inv.executables("codex", "codex", join(home, ".local/bin"), "codex_native_bin", ns, runtimeOptions{})
	base := join(store, "packages/standalone")
	current, releases := join(base, "current"), join(base, "releases")
	rows := inv.versioned("codex", "codex", releases, "codex_native_release", ns, []string{"", "bin"}, false, true)
	currentRows := map[string][]Row{}
	if current != "" {
		if target, link := inv.probe.Link(current, "codex_native_current"); link {
			if target != "" && filepath.Dir(target) == releases && release(filepath.Base(target), true) != "" {
				for _, r := range rows {
					path := str(r, "path")
					dir := filepath.Dir(path)
					sub := ""
					if dir != target {
						sub = "bin"
					}
					if dir != join(target, sub) || r["path_status"] != "present" {
						continue
					}
					if r["selection"] == "unknown" {
						r["selection"] = "installer_pointer"
					}
					currentRows[sub] = append(currentRows[sub], inv.alias(join(join(current, sub), filepath.Base(path)), r, "codex_installer_current_alias"))
				}
			}
			if len(currentRows) == 0 {
				inv.probe.Warn("codex_native_current", "unverified_installer_pointer", current)
			}
		} else {
			for _, sub := range []string{"", "bin"} {
				currentRows[sub] = inv.executables("codex", "codex", join(current, sub), "codex_native_current", ns, runtimeOptions{})
			}
		}
	}
	if bin == "" {
		return
	}
	if target, link := inv.probe.Link(bin, "codex_native_bin"); link {
		matched := false
		for _, sub := range []string{"", "bin"} {
			if current != "" && target == join(current, sub) {
				for _, r := range currentRows[sub] {
					if r["path_status"] == "present" {
						inv.alias(join(bin, filepath.Base(str(r, "path"))), r, "codex_installer_visible_alias")
						matched = true
					}
				}
			}
		}
		if !matched {
			inv.probe.Warn("codex_native_bin", "unverified_installer_pointer", bin)
		}
	} else {
		inv.executables("codex", "codex", bin, "codex_native_bin", ns, runtimeOptions{})
	}
}
func (inv *inventory) config(root, file, label string) Row {
	if root == "" {
		return nil
	}
	p := join(root, file)
	return Row{"path": p, "path_status": inv.probe.Inspect(p, label, "file").Status, "schema_status": "unknown"}
}

type bindingOptions struct {
	config                    Row
	profile, scope, selection string
	markers                   []Row
	enabled                   *bool
}

func (inv *inventory) bind(client, engine, store, via string, rows []Row, o bindingOptions) {
	if len(rows) == 0 {
		rows = []Row{nil}
	}
	status := "unknown"
	if store != "" {
		status = inv.probe.Inspect(store, via, "dir").Status
	}
	for _, r := range rows {
		if r == nil && status == "missing" && (o.config == nil || o.config["path_status"] == "missing") && o.profile == "" {
			continue
		}
		id := str(r, "id")
		key := identifier("binding", client, engine, store, id, o.profile, via)
		if o.scope == "" {
			o.scope = "native_profile"
		}
		if o.selection == "" {
			o.selection = "unknown"
		}
		b := Row{"id": key, "client": client, "engine": engine, "executable_id": nullable(id), "store_path": nullable(store), "store_status": status, "store_scope": o.scope, "profile_path": nullable(o.profile), "evidence": []string{via}, "selection": o.selection, "configuration": o.config}
		if o.markers != nil {
			b["storage_artifacts"] = o.markers
		}
		if o.enabled != nil {
			b["configured_enabled"] = *o.enabled
		}
		if _, ok := inv.byBinding[key]; !ok {
			inv.bindings = append(inv.bindings, b)
		}
		inv.byBinding[key] = b
	}
}
func under(path, parent string) bool {
	if parent == "" {
		return false
	}
	rel, e := filepath.Rel(parent, path)
	return e == nil && (rel == "." || filepath.IsLocal(rel))
}

type ownerRoot struct{ client, path string }

func (inv *inventory) pathEntries(value string, selected []string, managed []ownerRoot) {
	if value == "" {
		return
	}
	anyCommands := false
	for _, c := range selected {
		if len(commands[c]) != 0 {
			anyCommands = true
		}
	}
	if !anyCommands {
		return
	}
	if len([]rune(value)) > 32768 {
		inv.probe.Warn("path", "path_value_budget_exceeded", "")
		return
	}
	sep := string(filepath.ListSeparator)
	if strings.Contains(value, ";") {
		sep = ";"
	}
	entries := strings.Split(value, sep)
	if len(entries) > 128 {
		inv.probe.Warn("path", "path_entry_budget_exceeded", "")
		entries = entries[:128]
	}
	seen := map[string]bool{}
	for i, s := range entries {
		s = strings.TrimSpace(s)
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			s = s[1 : len(s)-1]
		}
		dir := inv.root(s, "path", "")
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		owner := ""
		for _, o := range managed {
			if under(dir, o.path) {
				owner = o.client
				break
			}
		}
		if owner != "" && !slices.Contains(selected, owner) {
			continue
		}
		mark := func(r Row) {
			if r != nil {
				if _, exists := r["path_index"]; !exists {
					r["path_index"] = i
				}
			}
		}
		if aliases := inv.aliases[dir]; len(aliases) > 0 {
			for _, a := range aliases {
				mark(inv.runtime(str(a, "client"), str(a, "engine"), str(a, "path"), "path", runtimeOptions{}))
			}
			continue
		}
		if inv.probe.Inspect(dir, "path", "dir").Status != "present" {
			continue
		}
		for _, c := range selected {
			client := owner
			if client == "" {
				client = c
			}
			for _, stem := range commands[c] {
				for _, suf := range suffixes {
					kind := "executable"
					if suf == ".cmd" || suf == ".bat" || suf == ".ps1" {
						kind = "command_wrapper"
					}
					mark(inv.runtime(client, c, join(dir, stem+suf), "path", runtimeOptions{kind: kind}))
				}
			}
		}
	}
}
func (inv *inventory) finish(selected []string, explicit bool) {
	type group struct {
		key  string
		rows []Row
	}
	groups := func(rows []Row, key func(Row) string) []group {
		var gs []group
		idx := map[string]int{}
		for _, r := range rows {
			k := key(r)
			if k == "" {
				continue
			}
			i, ok := idx[k]
			if !ok {
				i = len(gs)
				idx[k] = i
				gs = append(gs, group{key: k})
			}
			gs[i].rows = append(gs[i].rows, r)
		}
		return gs
	}
	observed := map[string]bool{}
	active := []Row{}
	for _, r := range inv.runtimes {
		if r["path_status"] == "present" {
			observed[str(r, "client")] = true
			active = append(active, r)
		}
	}
	for _, g := range groups(inv.runtimes, func(r Row) string {
		if id, ok := r["file_identity"].(Row); ok {
			return fmt.Sprint(id["device_id"], "/", id["file_id"])
		}
		return ""
	}) {
		ids := []string{}
		for _, r := range g.rows {
			ids = append(ids, str(r, "id"))
		}
		sort.Strings(ids)
		paths := map[string]bool{}
		for _, r := range g.rows {
			r["file_identity"].(Row)["observed_runtime_ids"] = ids
			paths[str(r, "path")] = true
		}
		if len(paths) > 1 {
			inv.finding("same_observed_file", "info", "Multiple observed runtime paths report the same file identity.", g.rows...)
		}
	}
	for _, g := range groups(active, func(r Row) string {
		if r["path_index"] != nil {
			return str(r, "engine")
		}
		return ""
	}) {
		dirs := map[string]bool{}
		for _, r := range g.rows {
			dirs[filepath.Dir(str(r, "path"))] = true
		}
		if len(dirs) > 1 {
			inv.finding("multiple_path_candidates", "warning", "More than one PATH directory contains a "+g.key+" command candidate.", g.rows...)
		}
	}
	for _, g := range groups(active, func(r Row) string { return str(r, "client") + " / " + str(r, "engine") }) {
		v := map[string]bool{}
		for _, r := range g.rows {
			if r["version"] != nil {
				v[str(r, "version")] = true
			}
		}
		if len(v) > 1 {
			inv.finding("multiple_runtime_candidates", "info", "Several version labels are visible for "+g.key+"; selection is unverified.", g.rows...)
		}
	}
	for _, b := range inv.bindings {
		conf, _ := b["configuration"].(Row)
		if b["store_status"] == "present" || conf["path_status"] == "present" {
			observed[str(b, "client")] = true
		}
	}
	if explicit {
		for _, c := range selected {
			if !observed[c] {
				inv.finding("client_not_observed", "info", "No "+c+" runtime or profile was observed in the inspected locations.")
			}
		}
	}
	if len(inv.probe.Issues) > 0 {
		inv.finding("inventory_partial", "info", "Some environment probes could not be completed.")
	}
}
func Collect(o Options) Row {
	probe := o.Probe
	if probe == nil {
		probe = hostfs.NewProbe()
	}
	inv := inventory{probe: probe, runtimes: []Row{}, bindings: []Row{}, findings: []Row{}, byRuntime: map[string]Row{}, byBinding: map[string]Row{}, aliases: map[string][]Row{}, processes: map[string]bool{}}
	env := func(k string) string {
		if o.Env != nil {
			return o.Env[k]
		}
		return os.Getenv(k)
	}
	rootsEnv := func(k string) string {
		if o.Home != "" && o.Env == nil {
			return ""
		}
		return env(k)
	}
	selected := []string{}
	for _, c := range clients {
		if o.Clients == nil || slices.Contains(o.Clients, c) || strings.HasPrefix(c, "antigravity-") && slices.Contains(o.Clients, "antigravity") {
			selected = append(selected, c)
		}
	}
	val := o.Home
	if val == "" {
		key := "HOME"
		if runtime.GOOS == "windows" {
			key = "USERPROFILE"
		}
		val = env(key)
		if val == "" {
			probe.Warn("user_home", "home_not_supplied", "")
		}
	}
	home := inv.root(val, "user_home", "")
	profileDir := func(option, key, def, label string) string {
		if option == "" {
			option = rootsEnv(key)
		}
		if option == "" {
			option = join(home, def)
		}
		return inv.root(option, label, "")
	}
	roaming := profileDir(o.AppData, "APPDATA", "AppData/Roaming", "appdata")
	local := profileDir(o.LocalAppData, "LOCALAPPDATA", "AppData/Local", "local_appdata")
	pf := inv.root(rootsEnv("ProgramFiles"), "program_files", "")
	if len(o.Processes) > 256 {
		probe.Warn("process_observations", "process_path_budget_exceeded", "")
	}
	for _, s := range o.Processes[:min(256, len(o.Processes))] {
		if p := inv.root(s, "process_observations", ""); p != "" {
			inv.processes[p] = true
		}
	}
	effective := func(k, defaultPath string) (string, string) {
		if value := rootsEnv(k); value != "" {
			return inv.root(value, k, home), "environment_root"
		}
		return join(home, defaultPath), "default_root"
	}
	has := func(c string) bool { return slices.Contains(selected, c) }
	t3 := ""
	if has("t3code") {
		t3, _ = effective("T3CODE_HOME", ".t3")
	}
	codex, via := "", ""
	if has("codex") {
		codex, via = effective("CODEX_HOME", ".codex")
	}
	inv.installations(selected, home, local, roaming, pf, t3, codex, rootsEnv("CODEX_INSTALL_DIR"))
	td := t3
	if td == "" {
		td = join(home, ".t3")
	}
	managed := []ownerRoot{{"codex-desktop", join(local, "OpenAI/Codex/bin")}, {"t3code", join(td, "tools")}}
	for _, b := range brands {
		managed = append(managed, ownerRoot{"cindy", join(roaming, b)})
	}
	path := env("PATH")
	if o.PathValue != nil {
		path = *o.PathValue
	}
	inv.pathEntries(path, selected, managed)
	for _, c := range []string{"codex", "antigravity-cli", "claude", "pi"} {
		if !has(c) {
			continue
		}
		store, source, file := codex, via, "config.toml"
		opts := bindingOptions{}
		switch c {
		case "antigravity-cli":
			store, source, file = join(home, ".gemini/antigravity-cli"), "default_root", "settings.json"
			opts.markers = inv.markers(store, "antigravity_cli_store")
		case "claude":
			store, source = effective("CLAUDE_CONFIG_DIR", ".claude")
			file = "settings.json"
		case "pi":
			store, source = effective("PI_CODING_AGENT_DIR", ".pi/agent")
			file = "settings.json"
		}
		opts.config = inv.config(store, file, source)
		var rows []Row
		for _, r := range inv.runtimes {
			if r["client"] == c && r["engine"] == c {
				rows = append(rows, r)
			}
		}
		inv.bind(c, c, store, source, rows, opts)
	}
	if has("pi") && rootsEnv("PI_CODING_AGENT_SESSION_DIR") != "" {
		inv.bind("pi", "pi", inv.root(rootsEnv("PI_CODING_AGENT_SESSION_DIR"), "PI_CODING_AGENT_SESSION_DIR", home), "environment_session_root", nil, bindingOptions{scope: "session_directory"})
	}
	if has("t3code") {
		inv.frontend("t3code", t3, local, roaming)
	}
	if has("paseo") {
		p, _ := effective("PASEO_HOME", ".paseo")
		inv.frontend("paseo", p, local, roaming)
	}
	inv.finish(selected, o.Clients != nil)
	sortRows := func(rows []Row, key string) {
		sort.SliceStable(rows, func(i, j int) bool {
			for _, k := range []string{"client", "engine", key} {
				a, b := str(rows[i], k), str(rows[j], k)
				if a != b {
					return a < b
				}
			}
			return false
		})
	}
	sortRows(inv.runtimes, "path")
	sortRows(inv.bindings, "id")
	status := "bounded"
	if len(probe.Issues) > 0 {
		status = "partial"
	}
	return Row{"schema_version": "larj.environment-inventory.v1", "observed_at": time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"), "roots": Row{"user_home": nullable(home), "appdata": nullable(roaming), "local_appdata": nullable(local)}, "runtimes": inv.runtimes, "bindings": inv.bindings, "findings": inv.findings, "coverage": Row{"status": status, "clients": selected, "probes": Row{"path_metadata": probe.Count(), "process_observations_supplied": o.Processes != nil, "max_path_probes": 4096, "max_path_entries": 128, "max_directory_entries": 128}, "issues": probe.Issues, "limitations": limits}}
}
