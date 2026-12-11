package records

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var claudeShared = []string{"credentials/settings/plugins/skills/agents/commands", "project memory/CLAUDE.md/.claude.json", "stats-cache/shared history/shared index"}

type nativeAction struct {
	engine                    string
	record, approval, display doc
}
type nativePlan struct {
	engine      string
	actions     []nativeAction
	fingerprint string
	view        doc
}

func copyDoc(v doc) doc {
	out := doc{}
	for k, x := range v {
		out[k] = x
	}
	return out
}

func protectionPaths(o options, home string) ([]string, error) {
	return otherProtectionPaths(o, home, "", "")
}

func otherProtectionPaths(o options, home, client, profile string) ([]string, error) {
	// Explicitly supplied frontend bindings are part of approval scope. They
	// cannot be judged by existence of the independently discovered defaults.
	for _, k := range []string{"orca_root", "herdr_root", "herdr_bindings", "paseo_bindings", "paseo_root", "t3code_root", "t3code_bindings", "cindy_root", "cindy_db", "cindy_codex_home", "magpie_bindings", "codex_home", "codex_bin", "workbuddy_root", "qwenwork_root", "qwenwork_sdk_root", "t3code_only", "paseo_only", "orca_controller_only", "cindy_controller_only", "orca_remote_plan", "cindy_remote_plan"} {
		if len(o[k]) > 0 {
			return nil, fmt.Errorf("the %s protection source needs its own adapter", k)
		}
	}
	appdata := first(arg(o, "appdata"), os.Getenv("APPDATA"), filepath.Join(home, "AppData", "Roaming"))
	roaming := appdata
	if runtime.GOOS == "darwin" {
		roaming = filepath.Join(home, "Library", "Application Support")
	}
	if runtime.GOOS == "linux" {
		roaming = first(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	}
	for _, p := range []string{home, appdata, roaming} {
		if hostfs.Local(p) == "" {
			return nil, errors.New("a frontend home is not an absolute local directory")
		}
	}
	// Only an exact match for the participating adapter can be guarded by
	// its transaction. Other clients pointing at the same path still block.
	var paths []string
	add := func(owner, path string) {
		if owner != client || profile == "" || norm(path) != norm(profile) {
			paths = append(paths, path)
		}
	}
	add("orca", filepath.Join(home, ".orca"))
	add("orca", filepath.Join(roaming, "orca"))
	add("t3code", filepath.Join(home, ".t3"))
	add("paseo", filepath.Join(home, ".paseo"))
	// Dedicated desktop data can contain additional recovery references.
	paths = append(paths, filepath.Join(roaming, "T3 Code"), filepath.Join(roaming, "t3code-v2"), filepath.Join(roaming, "Paseo"))
	for _, base := range []string{appdata, roaming} {
		for _, name := range []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"} {
			add("cindy", filepath.Join(base, name))
		}
	}
	herdr := appdata
	if runtime.GOOS != "windows" {
		herdr = filepath.Join(home, ".config")
	}
	if x, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		if hostfs.Local(x) == "" {
			return nil, errors.New("the configured Herdr root cannot be established")
		}
		herdr = x
	}
	add("herdr", filepath.Join(herdr, "herdr"))
	add("herdr", filepath.Join(herdr, "herdr-dev"))
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		if hostfs.Local(v) == "" {
			return nil, errors.New("the configured Orca daemon home cannot be established")
		}
		add("orca", filepath.Join(v, "Orca"))
	}
	for _, name := range []string{"PASEO_HOME", "T3CODE_HOME", "ORCA_USER_DATA", "ORCA_USER_DATA_PATH"} {
		if v, ok := os.LookupEnv(name); ok {
			if hostfs.Local(v) == "" {
				return nil, fmt.Errorf("%s is not a proved local frontend path", name)
			}
			if strings.HasPrefix(name, "ORCA_") {
				if client == "orca" && norm(v) == norm(profile) {
					continue
				}
				return nil, fmt.Errorf("%s requires its own explicit protection check", name)
			}
			if name == "PASEO_HOME" {
				add("paseo", v)
			} else {
				add("t3code", v)
			}
		}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, p := range paths {
		if !seen[norm(p)] {
			seen[norm(p)] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}
func checkProtectionPaths(paths []string) error {
	if len(paths) == 0 {
		return errors.New("missing frozen protection-source locations")
	}
	for _, p := range paths {
		if hostfs.Local(p) == "" {
			return errors.New("a protection-source root is not an absolute local path")
		}
		if _, exists, e := observe(p, "dir"); e != nil || exists {
			return fmt.Errorf("a protection-source directory requires independent inspection: %s", p)
		}
	}
	return nil
}

// CheckFrontendRoots requires all unbound protection sources to be absent.
func CheckFrontendRoots(o map[string][]string, home string) error {
	return providerGuard(o, home)
}

func providerGuard(o options, home string) error {
	paths, e := protectionPaths(o, home)
	if e != nil {
		return e
	}
	return checkProtectionPaths(paths)
}
func acceptedOptions(o options, names string) error {
	allowed := map[string]bool{"json": true, "format": true}
	for _, k := range strings.Fields(names) {
		allowed[k] = true
	}
	var unexpected []string
	for k, vs := range o {
		if len(vs) > 0 && !allowed[k] {
			unexpected = append(unexpected, "--"+strings.ReplaceAll(k, "_", "-"))
		}
	}
	sort.Strings(unexpected)
	if len(unexpected) > 0 {
		return fmt.Errorf("the native operation cannot qualify these options: %s", strings.Join(unexpected, ", "))
	}
	return nil
}
func nativeRootOptions(engine string) string {
	if engine == "pi" {
		return " appdata pi_agent_dir pi_session_dir"
	}
	return " appdata claude_config_dir"
}

func actionFor(engine string, r doc) (nativeAction, error) {
	a := nativeAction{engine: engine, record: r}
	blocks, _ := r["blockers"].([]string)
	if r["deletable"] != true || len(blocks) > 0 {
		return a, fmt.Errorf("native record is unavailable: %s", strings.Join(blocks, ", "))
	}
	switch engine {
	case "pi":
		file := r["file"].(doc)
		p, root := stringAt(r, "_file"), stringAt(r, "_root")
		rel, e := filepath.Rel(root, p)
		if e != nil || !filepath.IsLocal(rel) || rel == "." {
			return a, errors.New("Pi transcript is outside its session root")
		}
		children := r["child_paths"].([]string)
		normalized := []string{}
		for _, child := range children {
			normalized = append(normalized, norm(child))
		}
		stat := doc{}
		for _, key := range []string{"dev", "ino", "mode", "size", "mtime_ns", "ctime_ns", "file_attributes"} {
			stat[key] = file["st_"+key]
		}
		header := doc{}
		for _, key := range []string{"session_id", "version", "timestamp", "cwd", "parent_session"} {
			header[key] = r[key]
		}
		a.approval = doc{"schema_version": 1, "action_id": r["action_id"], "pi_root": r["agent_dir"], "session_root": r["session_root"], "path": file["path"],
			"relative_path": filepath.ToSlash(rel), "session_id": r["session_id"], "header": header, "child_paths": normalized, "active": r["active"], "deletable": r["deletable"], "blockers": blocks,
			"stat": stat, "sha256": file["sha256"], "catalog_blocking_failures": []string{}, "storage_kind": "standalone", "cindy_profile_root": nil,
			"reference_classification": r["reference_classification"], "cindy_references": []any{}, "risk": "high"}
		hashBody := copyDoc(a.approval)
		delete(hashBody, "schema_version")
		delete(hashBody, "header")
		for k, v := range header {
			hashBody[k] = v
		}
		a.display = copyDoc(a.approval)
		a.display["snapshot_fingerprint"] = "sha256:" + hashJSON(hashBody)
		a.display["preserved_child_references"] = children
	case "claude":
		a.approval = doc{}
		for _, key := range []string{"kind", "schema_version", "action_id", "config_dir", "session_id", "transcript_paths", "frontend_reference_snapshot", "classification", "deletable", "blockers"} {
			a.approval[key] = r[key]
		}
		manifest := []doc{}
		for _, m := range r["manifest"].([]doc) {
			m = copyDoc(m)
			if _, ok := m["sha256"]; !ok {
				m["sha256"] = nil
			}
			manifest = append(manifest, m)
		}
		a.approval["manifest"] = manifest
		a.approval["catalog_blocking_failures"] = []string{}
		a.approval["risk"] = "high"
		a.display = copyDoc(a.approval)
		a.display["snapshot_fingerprint"] = "sha256:" + hashJSON(a.approval)
		a.display["preserved_shared_records"] = claudeShared
	default:
		return a, errors.New("unsupported provider")
	}
	// A second unenumerated link can keep session contents alive and make
	// absence of the approved name an insufficient native completion proof.
	for _, p := range r["_files"].([]string) {
		info, exists, e := observe(p, "file")
		if e != nil || !exists {
			return a, errors.New("approved file identity is unavailable")
		}
		id, ok := hostfs.Identity(p, info)
		if !ok || id.Links != 1 {
			return a, errors.New("approved file has an unqualified hardlink or physical identity")
		}
	}
	a.display["available"] = true
	a.display["unavailable_reasons"] = []string{}
	return a, nil
}
func previewFor(engine string, o options) (nativePlan, error) {
	result := nativePlan{engine: engine}
	home, e := os.UserHomeDir()
	if e != nil {
		return result, e
	}
	if e = providerGuard(o, home); e != nil {
		return result, e
	}
	var rows, fail []doc
	if engine == "pi" {
		rows, fail = piCatalog(o, home)
	} else if engine == "claude" {
		rows, fail = claudeCatalog(o, home)
	} else {
		return result, errors.New("unsupported native provider")
	}
	if len(fail) > 0 {
		return result, fmt.Errorf("provider inventory incomplete: %s", stringAt(fail[0], "message"))
	}
	if len(o["thread_id"]) > 0 || len(o["action_id"]) > 0 && len(o["session_id"]) > 0 {
		return result, errors.New("choose one explicit action or native session selector")
	}
	selectors := o["action_id"]
	if len(selectors) == 0 {
		selectors = o["session_id"]
	}
	if len(selectors) == 0 {
		return result, errors.New("a full action ID or native session ID is required")
	}
	seen := map[string]bool{}
	for _, selector := range selectors {
		if strings.TrimSpace(selector) == "" || strings.EqualFold(selector, "all") {
			return result, errors.New("bulk or empty native selectors are unavailable")
		}
		var matches []doc
		for _, r := range rows {
			if r["action_id"] == selector {
				matches = append(matches, r)
			}
		}
		if len(matches) == 0 {
			for _, r := range rows {
				if r["session_id"] == selector {
					matches = append(matches, r)
				}
			}
		}
		if len(matches) != 1 {
			return result, fmt.Errorf("native selector matched %d storage-qualified records", len(matches))
		}
		a, e := actionFor(engine, matches[0])
		if e != nil {
			return result, e
		}
		aid := stringAt(a.record, "action_id")
		if seen[aid] {
			return result, errors.New("a native action was selected more than once")
		}
		seen[aid] = true
		result.actions = append(result.actions, a)
	}
	sort.Slice(result.actions, func(i, j int) bool {
		return stringAt(result.actions[i].record, "action_id") < stringAt(result.actions[j].record, "action_id")
	})
	approved, actions := []doc{}, []doc{}
	for _, a := range result.actions {
		approved = append(approved, a.approval)
		actions = append(actions, a.display)
	}
	original := doc{"schema_version": 1, "actions": approved}
	if engine == "claude" {
		original["kind"] = "claude_delete_plan"
	}
	result.fingerprint = "sha256:" + hashJSON(original)
	result.view = doc{"command": "delete", "platform": engine, "confirmation_required": true, "plan": doc{"selected": true, "plan_fingerprint": result.fingerprint, "errors": []any{}, "actions": actions},
		"plan_fingerprint": result.fingerprint, "selected_actions": actions}
	if engine == "claude" {
		result.view["shared_records_preserved"] = true
	}
	return result, nil
}
func directDelete(engine string, o options) (any, int) {
	if e := acceptedOptions(o, "platform action_id session_id yes clients_closed plan_fingerprint"+nativeRootOptions(engine)); e != nil {
		return doc{"command": "delete", "platform": engine, "error": doc{"type": "ActionSelectionError", "kind": "native_scope_unverified", "message": e.Error()}}, 1
	}
	if len(o["platform"]) != 1 {
		return doc{"command": "delete", "error": "exactly one native platform is required"}, 1
	}
	p, e := previewFor(engine, o)
	if e != nil {
		return doc{"command": "delete", "platform": engine, "error": doc{"type": "ActionSelectionError", "kind": "native_scope_unverified", "message": e.Error()}}, 1
	}
	if arg(o, "yes") != "true" {
		return p.view, 2
	}
	p.view["confirmation_required"] = false
	kind, msg := "native_writer_unavailable", "the native mutation admission protocol is unavailable"
	if arg(o, "clients_closed") != "true" {
		kind = "clients_not_closed"
		msg = "Local deletion requires a clients-closed confirmation"
	}
	if arg(o, "plan_fingerprint") == "" {
		kind = "fingerprint_required"
		msg = "Noninteractive deletion requires --plan-fingerprint."
	} else if arg(o, "plan_fingerprint") != p.fingerprint {
		kind = "fingerprint_mismatch"
		msg = "The fingerprint no longer matches the Pi files. Review a new preview."
		if engine == "claude" {
			msg = "The fingerprint no longer matches the Claude session manifest. Review a new preview."
		}
	}
	if arg(o, "clients_closed") == "true" && arg(o, "plan_fingerprint") == p.fingerprint && nativeDisposal {
		return applyDirect(p, o)
	}
	p.view["error"] = doc{"type": "ActionSelectionError", "kind": kind, "message": msg}
	return p.view, 1
}
