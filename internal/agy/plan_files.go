package agy

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
)

const maxFile = 512 << 20
const maxText = 16 << 20

func join(parts ...string) string { return filepath.Join(parts...) }
func asText(v any) string         { s, _ := v.(string); return s }
func equal(a, b any) bool {
	x, e := legacy.CanonicalJSON(a)
	if e != nil {
		return false
	}
	y, e := legacy.CanonicalJSON(b)
	return e == nil && bytes.Equal(x, y)
}
func namesIn(root, rel string) (object, []string, error) {
	path := join(root, filepath.FromSlash(rel))
	p := hostfs.NewProbe()
	v := p.Inspect(path, "Antigravity", "dir")
	if v.Status == "missing" {
		return object{"path": rel, "absent": true}, nil, nil
	}
	if v.Info == nil {
		return nil, nil, failure("profile_layout_unqualified")
	}
	id, ok := hostfs.Identity(path, v.Info)
	if !ok {
		return nil, nil, failure("root_replaced")
	}
	ns := []string{}
	for _, s := range p.Children(path, "Antigravity", rowLimit) {
		ns = append(ns, filepath.Base(s))
	}
	if len(p.Issues) > 0 {
		return nil, nil, failure("profile_budget_exceeded")
	}
	sort.Strings(ns)
	return object{"path": rel, "identity": []any{id.Device, json.Number(id.File)}, "entries": ns}, ns, nil
}

var escapedUnit = regexp.MustCompile("\\\\u([0-9a-fA-F]{4})")

func refers(raw []byte, ids []string) bool {
	decoded := escapedUnit.ReplaceAllFunc(raw, func(v []byte) []byte {
		n, e := strconv.ParseUint(string(v[2:]), 16, 16)
		if e != nil {
			return v
		}
		return []byte(string(rune(n)))
	})
	for _, id := range ids {
		if bytes.Contains(raw, []byte(id)) || bytes.Contains(decoded, []byte(id)) {
			return true
		}
	}
	return false
}
func protectedTree(root string, tree object, ids []string) error {
	files, _ := tree["files"].([]map[string]any)
	for _, f := range files {
		p := asText(f["path"])
		if refers([]byte(p), ids) {
			return failure("preserved_profile_restore_reference")
		}
		fresh, b, e := maintenance.FrozenFile(root, p, maxFile, maxFile)
		if e != nil || !equal(f, fresh) {
			return failure("preserved_file_changed")
		}
		if refers(b, ids) {
			return failure("preserved_profile_restore_reference")
		}
	}
	return nil
}
func guardSources(o map[string][]string) ([]object, error) {
	return discoverSources(o, "", "")
}

func discoverSources(o map[string][]string, client, profile string) ([]object, error) {
	h, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	sources := []object{}
	for _, g := range []struct{ client, dir, env, opt string }{{"t3code", ".t3", "T3CODE_HOME", "t3code_root"}, {"paseo", ".paseo", "PASEO_HOME", "paseo_root"}} {
		roots := map[string]string{}
		list := append([]string{join(h, g.dir)}, o[g.opt]...)
		if v, ok := os.LookupEnv(g.env); ok {
			if v == "" {
				return nil, failure("guard_discovery_unqualified")
			}
			list = append(list, v)
		}
		for _, p := range list {
			if hostfs.Local(p) == "" {
				return nil, failure("guard_discovery_unqualified")
			}
			roots[filepath.Clean(p)] = p
		}
		names := []string{}
		for k := range roots {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			root := roots[k]
			if client == g.client && legacy.PathSpelling(profile) == legacy.PathSpelling(root) {
				continue
			}
			if hostfs.NewProbe().Inspect(root, "Antigravity", "dir").Status != "missing" {
				return nil, failure("frontend_guard_requires_bound_snapshot")
			}
			sources = append(sources, object{"client": g.client, "root": root, "absent": true})
		}
	}
	roaming := os.Getenv("APPDATA")
	if roaming == "" {
		roaming = join(h, "AppData", "Roaming")
	}
	if hostfs.Local(roaming) == "" {
		return nil, failure("guard_discovery_unqualified")
	}
	for _, r := range []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"} {
		root := join(roaming, r)
		if client == "cindy" && legacy.PathSpelling(profile) == legacy.PathSpelling(root) {
			continue
		}
		if client != "" {
			sources = append(sources, object{"client": "cindy", "root": root, "absent": true})
		}
		if hostfs.NewProbe().Inspect(root, "Antigravity", "dir").Status != "missing" {
			return nil, failure("cindy_guard_requires_bound_snapshot")
		}
	}
	for _, key := range []string{"cindy_db", "cindy_root", "appdata", "cindy_codex_home", "herdr_bindings", "t3code_bindings", "paseo_bindings", "magpie_bindings"} {
		if len(o[key]) > 0 {
			return nil, failure("frontend_guard_requires_bound_snapshot")
		}
	}
	return sources, nil
}
func cacheProjection(raw []byte, ids []string) ([]byte, error) {
	parsed, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, failure("json_invalid")
	}
	m, ok := parsed.(map[string]any)
	if !ok || len(m) > rowLimit {
		return nil, failure("resume_cache_unqualified")
	}
	// Python preserves insertion order while rewriting this JSON map.
	d := json.NewDecoder(bytes.NewReader(raw))
	open, e := d.Token()
	if e != nil || open != json.Delim('{') {
		return nil, failure("resume_cache_unqualified")
	}
	saved := []string{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, e
		}
		path := asText(k)
		if hostfs.Local(path) == "" {
			return nil, failure("resume_cache_workspace_unqualified")
		}
		var id string
		if e = d.Decode(&id); e != nil || !validID.MatchString(id) {
			return nil, failure("session_id_invalid")
		}
		if !containsID(ids, id) {
			p, _ := legacy.CanonicalJSON(path)
			v, _ := legacy.CanonicalJSON(id)
			saved = append(saved, "  "+string(p)+": "+string(v))
		}
	}
	if len(saved) == 0 {
		return []byte("{}\n"), nil
	}
	return []byte("{\n" + strings.Join(saved, ",\n") + "\n}\n"), nil
}
func containsID(ids []string, v string) bool {
	for _, x := range ids {
		if x == v {
			return true
		}
	}
	return false
}

var annotation = regexp.MustCompile("^\\s*title\\s*:\\s*\"(?:[^\"\\\\\\r\\n]|\\\\[^\\r\\n])*\"\\s*$")

func fileEvidence(root, runtime string, requested []string) (object, error) {
	if seen, _, e := boundInstance(root); seen || e != nil {
		return nil, failure("instance_cleanup_writer_unqualified")
	}
	header, names, e := namesIn(root, "")
	if e != nil || header["identity"] == nil {
		return nil, failure("root_invalid")
	}
	allowed := []string{"conversation_summaries.db", "conversations", "brain", "cache", "annotations", "presence", "settings.json", "config.json", "installation_id", "last_check.timestamp"}
	filtered := []string{}
	for _, n := range names {
		if n == ".local-agent-manager" || n == ".local-agent-record-janitor" {
			if hostfs.NewProbe().Inspect(join(root, n), "Antigravity", "dir").Status != "present" {
				return nil, failure("profile_layout_unqualified")
			}
			continue
		}
		if !containsID(allowed, n) {
			return nil, failure("profile_layout_unqualified")
		}
		filtered = append(filtered, n)
	}
	binary, _, e := maintenance.FrozenFile(filepath.Dir(runtime), filepath.Base(runtime), maxFile, 0)
	if e != nil {
		return nil, failure("runtime_binding_unqualified")
	}
	summaryPath := "conversation_summaries.db"
	summary, _, e := maintenance.FrozenFile(root, summaryPath, maxFile, 0)
	if e != nil {
		return nil, failure("database_unavailable")
	}
	sumView, e := inspectPlanSummary(root, requested)
	if e != nil {
		return nil, e
	}
	dirs, changes, preserved := []object{}, []object{}, []object{}
	dirNames := map[string][]string{}
	for _, rel := range []string{"conversations", "brain", "cache", "annotations", "presence"} {
		info, ns, e := namesIn(root, rel)
		if e != nil {
			return nil, e
		}
		dirs = append(dirs, info)
		dirNames[rel] = ns
	}
	observed := map[string]bool{}
	for _, n := range dirNames["conversations"] {
		id := strings.TrimSuffix(n, ".db")
		if !validID.MatchString(id) || !strings.HasSuffix(n, ".db") {
			return nil, failure("conversation_layout_unqualified")
		}
		observed[id] = true
	}
	if len(observed) != len(sumView.parents) {
		return nil, failure("summary_session_set_mismatch")
	}
	for id := range sumView.parents {
		if !observed[id] {
			return nil, failure("summary_session_set_mismatch")
		}
	}
	for _, rel := range []string{"conversations", "brain", "annotations", "presence"} {
		for _, name := range dirNames[rel] {
			id := name
			switch rel {
			case "conversations":
				id = strings.TrimSuffix(name, ".db")
			case "annotations":
				id = strings.TrimSuffix(name, ".pbtxt")
			case "presence":
				id = strings.TrimSuffix(name, ".lock")
			}
			if !validID.MatchString(id) || !observed[id] {
				return nil, failure("auxiliary_session_owner_unproven")
			}
			owned := containsID(sumView.ids, id)
			p := rel + "/" + name
			if rel == "annotations" || rel == "presence" {
				_, raw, e := maintenance.FrozenFile(root, p, maxText, maxText)
				if e != nil {
					return nil, e
				}
				if rel == "annotations" && (!strings.HasSuffix(name, ".pbtxt") || !annotation.Match(raw)) {
					return nil, failure("annotation_format_unqualified")
				}
				if rel == "presence" && (!strings.HasSuffix(name, ".lock") || len(raw) != 0) {
					return nil, failure("presence_format_unqualified")
				}
			}
			if rel == "conversations" {
				if e = checkTrajectory(root, id, owned, sumView.ids); e != nil {
					return nil, e
				}
			}
			tree, e := maintenance.FrozenTree(root, p)
			if e != nil {
				return nil, failure("session_artifact_unqualified")
			}
			if owned {
				changes = append(changes, tree)
			} else {
				if rel == "brain" || rel == "annotations" {
					if e = protectedTree(root, tree, sumView.ids); e != nil {
						return nil, e
					}
				}
				preserved = append(preserved, tree)
			}
		}
	}
	var cache any
	for _, n := range dirNames["cache"] {
		if n != "last_conversations.json" {
			return nil, failure("resume_cache_layout_unqualified")
		}
		p := "cache/" + n
		before, raw, e := maintenance.FrozenFile(root, p, maxText, maxText)
		if e != nil {
			return nil, e
		}
		after, e := cacheProjection(raw, sumView.ids)
		if e != nil {
			return nil, e
		}
		cache = object{"kind": "rewrite", "before": before, "after_sha256": fmt.Sprintf("%x", sha256.Sum256(after)), "after_size": len(after)}
	}
	for _, n := range filtered {
		if !containsID([]string{"conversations", "brain", "cache", "annotations", "presence", summaryPath}, n) {
			tree, e := maintenance.FrozenTree(root, n)
			if e != nil {
				return nil, e
			}
			if e = protectedTree(root, tree, sumView.ids); e != nil {
				return nil, e
			}
			preserved = append(preserved, tree)
		}
	}
	return object{"schema_version": "lam.antigravity-cli-files.v1", "root": root, "root_identity": header["identity"], "root_entries": filtered, "requested_ids": requested, "ids": sumView.ids, "parents": sumView.parents, "runtime": object{"root": filepath.Dir(runtime), "file": binary}, "summary_files": []object{summary}, "summary_before": sumView.before, "summary_after": sumView.after, "summary_schema_sha256": sumView.schema, "summary_raw_hashes": sumView.rawHashes, "rewrites": []any{}, "log_link": nil, "cache": cache, "directories": dirs, "changes": changes, "preserved": preserved}, nil
}
