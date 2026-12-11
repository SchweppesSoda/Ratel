// Package magpie prepares a binding manifest from an approved native plan and
// the launcher's explicit profile. It never opens a production default profile.
package magpie

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	mc "github.com/SchweppesSoda/Ratel/internal/magpiecompanion"
)

type doc = map[string]any
type options = map[string][]string

func object(x any) doc    { v, _ := x.(map[string]any); return v }
func items(x any) []any   { v, _ := x.([]any); return v }
func scalar(x any) string { v, _ := x.(string); return v }
func option(o options, k string) string {
	a := o[k]
	if len(a) == 0 {
		return ""
	}
	return a[len(a)-1]
}
func blocked(k string) error { return errors.New("magpie_" + k) }
func name(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= 4096 && !strings.ContainsFunc(s, func(c rune) bool { return c < 32 })
}
func path(s string) bool { return hostfs.Local(s) != "" && filepath.Clean(s) == s }
func key(s string) string {
	if q, e := legacy.PhysicalPath(s); e == nil {
		return q
	}
	return s
}
func within(p, root string) bool {
	if !path(p) || !path(root) {
		return false
	}
	r, e := filepath.Rel(root, p)
	return e == nil && (r == "." || filepath.IsLocal(r))
}

// Keep the first content and physical identity separate. A change between
// discovery and the completed restore-surface scan invalidates the result.
type witness struct {
	id      hostfs.IdentityInfo
	digest  [32]byte
	missing bool
}

func source(p string, optional bool) ([]byte, witness, error) {
	ob := hostfs.NewProbe().Inspect(p, "Magpie source", "file")
	if optional && ob.Status == "missing" {
		return nil, witness{missing: true}, nil
	}
	if ob.Info == nil {
		return nil, witness{}, errors.New("client_file_evidence_changed")
	}
	id, ok := hostfs.Identity(p, ob.Info)
	if !ok || id.Links != 1 {
		return nil, witness{}, errors.New("client_file_evidence_changed")
	}
	raw, e := hostfs.ReadMetadata(p, ob.Info, 16<<20)
	return raw, witness{id: id, digest: sha256.Sum256(raw)}, e
}

func roots(o options, env doc) (string, string, string, error) {
	c, b := option(o, "config_root"), option(o, "cache_root")
	if c != "" || b != "" {
		if c == "" || b == "" {
			return "", "", "", blocked("both_roots_required")
		}
		if !path(c) || !path(b) {
			return "", "", "", blocked("absolute_local_path_required")
		}
		return c, b, "explicit", nil
	}
	home := option(o, "home")
	if !path(home) {
		return "", "", "", blocked("absolute_local_path_required")
	}
	base := filepath.Dir(o["runtime_binary"][0])
	mark := hostfs.NewProbe().Inspect(filepath.Join(base, ".portable"), "Magpie portable marker", "file")
	if mark.Status != "missing" {
		if mark.Info == nil {
			return "", "", "", errors.New("client_file_evidence_changed")
		}
		c = filepath.Join(base, "data")
		return c, filepath.Join(c, "cache"), "portable_marker", nil
	}
	if ob := hostfs.NewProbe().Inspect(filepath.Join(base, "data"), "Magpie portable directory", "dir"); ob.Status != "missing" {
		return "", "", "", blocked("portable_roots_require_explicit_binding")
	}
	v := func(k, fallback string) (string, error) {
		if x, ok := env[k]; ok && x != "" {
			p := scalar(x)
			if !path(p) {
				return "", blocked("absolute_local_path_required")
			}
			return p, nil
		}
		return filepath.Join(home, fallback), nil
	}
	c, e := v("XDG_CONFIG_HOME", ".config")
	if e != nil {
		return "", "", "", e
	}
	b, e = v("XDG_CACHE_HOME", ".cache")
	return filepath.Join(c, "magpie"), filepath.Join(b, "magpie"), "launch_environment", e
}

type target struct{ engine, root, id string }

func nativeTargets(plan doc) ([]mc.Record, []string, error) {
	scope := object(plan["scope"])
	if plan["document_type"] != "operation_plan" || plan["goal_status"] != "ready" {
		return nil, nil, blocked("ready_native_plan_required")
	}
	if !slices.Contains([]string{"native", "cindy", "t3code", "paseo", "pi", "claude"}, scalar(scope["client"])) || scope["t3code_only"] == true || scope["paseo_only"] == true {
		return nil, nil, blocked("native_cleanup_scope_required")
	}
	stores := map[string]string{}
	for _, s := range items(plan["storages"]) {
		d := object(s)
		k := scalar(d["storage_id"])
		if _, dup := stores[k]; dup {
			return nil, nil, blocked("native_binding_scope_mismatch")
		}
		stores[k] = scalar(d["path"])
	}
	seen := map[target]bool{}
	paths := map[string]bool{}
	rows := []mc.Record{}
	for _, x := range items(plan["actions"]) {
		a := object(x)
		kind := scalar(a["kind"])
		if kind == "delete_magpie_records" {
			return nil, nil, blocked("ready_native_plan_required")
		}
		t, i := object(a["target"]), object(a["impact"])
		payload := object(i["external_action_payload"])
		for _, k := range []string{"t3code_evidence", "paseo_evidence"} {
			for _, n := range items(object(payload[k])["native_targets"]) {
				if !slices.Contains([]string{"codex", "claude", "pi"}, scalar(object(n)["engine"])) {
					return nil, nil, blocked("native_engine_scope_unqualified")
				}
			}
		}
		engine := map[string]string{"delete_conversation": "codex", "delete_pi_session": "pi", "delete_claude_session": "claude"}[kind]
		if engine == "" {
			continue
		}
		root := scalar(i["external_storage_root"])
		if engine == "pi" {
			root = scalar(payload["session_root"])
		}
		if root == "" {
			root = stores[scalar(t["storage_id"])]
		}
		if !path(root) {
			return nil, nil, blocked("absolute_local_path_required")
		}
		root = key(root)
		refs := append(slices.Clone(items(i["rollout_paths"])), items(i["external_artifact_paths"])...)
		refs = append(refs, items(payload["transcript_paths"])...)
		if p := scalar(payload["path"]); p != "" {
			refs = append(refs, p)
		}
		for _, x := range items(payload["manifest"]) {
			if p := scalar(object(x)["path"]); p != "" {
				refs = append(refs, p)
			}
		}
		for _, x := range refs {
			p := scalar(x)
			if !path(p) {
				return nil, nil, blocked("absolute_local_path_required")
			}
			if within(p, root) {
				paths[p] = true
			}
		}
		ids := append([]any{t["thread_id"]}, items(i["affected_thread_ids"])...)
		ids = append(ids, items(i["descendant_thread_ids"])...)
		local := map[string]bool{}
		for _, y := range ids {
			id := scalar(y)
			if !name(id) {
				return nil, nil, blocked("identity_invalid")
			}
			if local[id] {
				continue
			}
			local[id] = true
			k := target{engine, root, id}
			if seen[k] {
				return nil, nil, blocked("duplicate_native_action")
			}
			seen[k] = true
			rows = append(rows, mc.Record{Engine: engine, Root: root, ID: id, GatewayKeys: []mc.Key{{Agent: engine, ID: id}}})
		}
	}
	if len(rows) == 0 {
		return nil, nil, blocked("record_binding_required")
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Engine != b.Engine {
			return a.Engine < b.Engine
		}
		if a.Root != b.Root {
			return a.Root < b.Root
		}
		return a.ID < b.ID
	})
	all := make([]string, 0, len(paths))
	for p := range paths {
		all = append(all, p)
	}
	sort.Strings(all)
	return rows, all, nil
}

func agent(raw any) (string, error) {
	s := scalar(raw)
	if s == "" {
		if raw != nil && raw != "" {
			return "", blocked("identity_invalid")
		}
		return "other", nil
	}
	if !name(s) {
		return "", blocked("identity_invalid")
	}
	s, _, _ = strings.Cut(strings.TrimSpace(s), "/")
	s, _, _ = strings.Cut(s, " ")
	aliases := map[string]string{"codex": "codex", "codex_cli_rs": "codex", "codex-cli": "codex", "claude": "claude", "claude-code": "claude", "claude-cli": "claude", "pi": "pi", "pi-coding-agent": "pi", "cindy": "cindy", "agy": "agy"}
	if a := aliases[strings.ToLower(s)]; a != "" {
		return a, nil
	}
	return s, nil
}
func bindKeys(rows []mc.Record, paths []string, summary, usage []byte) error {
	add := func(i int, k mc.Key) error {
		if !name(k.ID) || !name(k.Agent) {
			return blocked("identity_invalid")
		}
		if !slices.Contains(rows[i].GatewayKeys, k) {
			rows[i].GatewayKeys = append(rows[i].GatewayKeys, k)
		}
		return nil
	}
	if summary != nil {
		index, e := mc.ReadSummary(summary)
		if e != nil {
			return e
		}
		fs := index.Files
		names := make([]string, 0, len(fs))
		for s := range fs {
			names = append(names, s)
		}
		sort.Strings(names)
		approved := map[string]bool{}
		for _, p := range paths {
			approved[key(p)] = true
		}
		for _, p := range names {
			row := object(fs[p])
			if row == nil {
				return blocked("summary_cache_row_invalid")
			}
			a, id := scalar(row["agent"]), scalar(row["id"])
			engine := map[string]string{"codex": "codex", "claude": "claude", "pi": "pi", "cindy": "pi", "agy": "antigravity"}[a]
			for i, r := range rows {
				if r.ID == id && r.Engine == engine {
					if !within(p, r.Root) {
						return blocked("native_identity_ambiguous_across_homes")
					}
					if !approved[key(p)] {
						return blocked("native_source_path_unproven")
					}
					if e = add(i, mc.Key{Agent: a, ID: id}); e != nil {
						return e
					}
				}
			}
		}
	}
	for line := range bytes.SplitSeq(usage, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		v, e := hostfs.DecodeJSON(line)
		if e != nil {
			return blocked("json_invalid")
		}
		d := object(v)
		if d == nil {
			return blocked("record_shape_invalid")
		}
		a, e := agent(d["agent"])
		if e != nil {
			return e
		}
		match := -1
		for i, r := range rows {
			if d["native_session"] == r.ID || d["session"] == r.ID && a == r.Engine {
				if match >= 0 {
					return blocked("gateway_identity_ambiguous_across_homes")
				}
				match = i
			}
		}
		if match >= 0 {
			if e = add(match, mc.Key{Agent: a, ID: scalar(d["session"])}); e != nil {
				return e
			}
		}
	}
	seen := map[mc.Key]bool{}
	for _, r := range rows {
		for _, k := range r.GatewayKeys {
			if seen[k] {
				return blocked("gateway_identity_shared")
			}
			seen[k] = true
		}
	}
	return nil
}

func prepare(o options) (doc, error) {
	bs := o["runtime_binary"]
	if len(bs) == 0 {
		return nil, blocked("runtime_binding_required")
	}
	binaries := map[string]witness{}
	for _, p := range bs {
		if !path(p) {
			return nil, blocked("absolute_local_path_required")
		}
		ob := hostfs.NewProbe().Inspect(p, "Magpie binary", "file")
		if ob.Status == "missing" {
			return nil, errors.New("magpie_discovery_failed")
		}
		if ob.Info == nil {
			return nil, errors.New("client_file_evidence_changed")
		}
		id, ok := hostfs.Identity(p, ob.Info)
		h := sha256.New()
		if !ok || hostfs.CopyVerified(p, ob.Info, 512<<20, h) != nil {
			return nil, errors.New("client_file_evidence_changed")
		}
		binaries[key(p)] = witness{id: id, digest: [32]byte(h.Sum(nil))}
	}
	for _, p := range bs {
		ext := filepath.Ext(p)
		if !slices.Contains([]string{".exe", ".com"}, strings.ToLower(ext)) {
			return nil, blocked("runtime_format_unqualified")
		}
		for _, e := range []string{".exe", ".com"} {
			q := strings.TrimSuffix(p, ext) + e
			v := hostfs.NewProbe().Inspect(q, "Magpie sibling", "file")
			if v.Status != "missing" {
				if _, ok := binaries[key(q)]; !ok || v.Info == nil {
					return nil, blocked("runtime_sibling_unbound")
				}
			}
		}
	}
	plan, e := legacy.ReadPlan(option(o, "native_plan"))
	if e != nil {
		return nil, blocked("ready_native_plan_required")
	}
	rows, paths, e := nativeTargets(plan)
	if e != nil {
		return nil, e
	}
	env := doc{}
	if file := option(o, "launch_environment"); file != "" {
		abs, e := filepath.Abs(file)
		if e != nil {
			return nil, e
		}
		raw, _, e := source(abs, false)
		if e != nil {
			return nil, e
		}
		v, e := hostfs.DecodeJSON(raw)
		env = object(v)
		if e != nil || env == nil {
			return nil, blocked("launch_environment_unqualified")
		}
		for k := range env {
			if k != "XDG_CONFIG_HOME" && k != "XDG_CACHE_HOME" {
				return nil, blocked("launch_environment_unqualified")
			}
		}
	}
	config, cache, selection, e := roots(o, env)
	if e != nil {
		return nil, e
	}
	ci, bi := hostfs.NewProbe().Inspect(config, "Magpie config", "dir"), hostfs.NewProbe().Inspect(cache, "Magpie cache", "dir")
	if ci.Info == nil || bi.Info == nil {
		return nil, errors.New("client_file_evidence_changed")
	}
	if os.SameFile(ci.Info, bi.Info) {
		return nil, blocked("shared_profile_root")
	}
	sumFile, useFile := filepath.Join(cache, "sessions.json"), filepath.Join(config, "usage.jsonl")
	sum, sw, e := source(sumFile, true)
	if e != nil {
		return nil, e
	}
	usage, uw, e := source(useFile, true)
	if e != nil {
		return nil, e
	}
	if e = bindKeys(rows, paths, sum, usage); e != nil {
		return nil, e
	}
	counts, e := mc.Counts(config, cache, rows, paths)
	if e != nil {
		return nil, e
	}
	for p, w := range map[string]witness{sumFile: sw, useFile: uw} {
		_, now, e := source(p, true)
		if e != nil || now != w {
			return nil, errors.New("client_file_evidence_changed")
		}
	}
	for _, p := range bs {
		v := hostfs.NewProbe().Inspect(p, "Magpie binary", "file")
		if v.Info == nil {
			return nil, errors.New("client_file_evidence_changed")
		}
		i, ok := hostfs.Identity(p, v.Info)
		h := sha256.New()
		if !ok || hostfs.CopyVerified(p, v.Info, 512<<20, h) != nil || binaries[key(p)] != (witness{id: i, digest: [32]byte(h.Sum(nil))}) {
			return nil, errors.New("client_file_evidence_changed")
		}
	}
	current, e := legacy.ReadPlan(option(o, "native_plan"))
	if e != nil || !reflect.DeepEqual(plan, current) {
		return nil, blocked("ready_native_plan_required")
	}
	records := make([]doc, 0, len(rows))
	for _, r := range rows {
		keys := []doc{}
		for _, k := range r.GatewayKeys {
			keys = append(keys, doc{"agent": k.Agent, "id": k.ID})
		}
		records = append(records, doc{"engine": r.Engine, "root": r.Root, "id": r.ID, "gateway_keys": keys})
	}
	manifest := doc{"schema_version": "lam.magpie-bindings.v1", "profiles": []doc{{"config_root": config, "cache_root": cache, "records": records, "runtime_binaries": bs}}}
	result := doc{"schema_version": "lam.magpie-prepare.v1", "goal_status": "ready", "modified": false, "native_plan_sha256": plan["plan_sha256"], "root_selection": selection, "bindings": manifest, "counts": counts, "excluded": []string{"remote_sync_and_backups", "request_archives", "webview_and_os_caches", "other_profiles"}}
	if out := option(o, "out"); out != "" {
		dest, e := filepath.Abs(out)
		if e != nil {
			return nil, e
		}
		parent := filepath.Dir(dest)
		v := hostfs.NewProbe().Inspect(parent, "binding output", "dir")
		if v.Info == nil {
			return nil, errors.New("magpie_discovery_failed")
		}
		id, ok := hostfs.Identity(parent, v.Info)
		if !ok {
			return nil, errors.New("magpie_discovery_failed")
		}
		raw, e := json.MarshalIndent(manifest, "", "  ")
		if e != nil {
			return nil, e
		}
		if _, e = hostfs.PublishNew(dest, id, append(raw, '\n')); e != nil {
			return nil, blocked("discovery_failed")
		}
		result["bindings_path"] = dest
	}
	return result, nil
}
func Run(o options) (any, int) {
	d, e := prepare(o)
	if e == nil {
		return d, 0
	}
	k := e.Error()
	if !strings.HasPrefix(k, "magpie_") && k != "client_file_evidence_changed" {
		k = "magpie_discovery_failed"
	}
	return doc{"goal_status": "blocked", "modified": false, "blockers": []doc{{"blocker_code": k}}}, 2
}
