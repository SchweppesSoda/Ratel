package agy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
)

var groupNames = []string{"conversations", "brain", "cache", "annotations", "presence"}

func allowedChange(p string, ids []string) bool {
	parts := strings.Split(p, "/")
	if len(parts) != 2 {
		return false
	}
	name := parts[1]
	switch parts[0] {
	case "conversations":
		if !strings.HasSuffix(name, ".db") {
			return false
		}
		name = strings.TrimSuffix(name, ".db")
	case "annotations":
		if !strings.HasSuffix(name, ".pbtxt") {
			return false
		}
		name = strings.TrimSuffix(name, ".pbtxt")
	case "presence":
		if !strings.HasSuffix(name, ".lock") {
			return false
		}
		name = strings.TrimSuffix(name, ".lock")
	case "brain":
	default:
		return false
	}
	return slices.Contains(ids, name)
}
func (a approved) qualified() error {
	e := a.evidence
	keys := []string{"schema_version", "root", "root_identity", "root_entries", "requested_ids", "ids", "parents", "runtime", "summary_files", "summary_before", "summary_after", "summary_schema_sha256", "summary_raw_hashes", "rewrites", "log_link", "cache", "directories", "changes", "preserved"}
	if len(e) != len(keys) {
		return failure("profile_layout_unqualified")
	}
	for _, k := range keys {
		if _, ok := e[k]; !ok {
			return failure("profile_layout_unqualified")
		}
	}
	if e["schema_version"] != "lam.antigravity-cli-files.v1" || e["log_link"] != nil || !equal(e["rewrites"], []any{}) {
		return failure("shared_scope_invalid")
	}
	files, ok := objectsIn(e["summary_files"])
	if !ok || len(files) != 1 || asText(files[0]["path"]) != "conversation_summaries.db" {
		return failure("shared_scope_invalid")
	}
	if cache := obj(e["cache"]); e["cache"] != nil && (cache["kind"] != "rewrite" || asText(obj(cache["before"])["path"]) != "cache/last_conversations.json") {
		return failure("shared_scope_invalid")
	}
	dirs, ok := objectsIn(e["directories"])
	if !ok || len(dirs) != len(groupNames) {
		return failure("scope_invalid")
	}
	for i, d := range dirs {
		if asText(d["path"]) != groupNames[i] {
			return failure("scope_invalid")
		}
	}
	changed, ok := objectsIn(e["changes"])
	if !ok || len(changed) == 0 {
		return failure("scope_invalid")
	}
	seen := map[string]bool{}
	for _, u := range changed {
		path := asText(u["path"])
		if !relative(path) || !allowedChange(path, a.ids) || u["kind"] != "remove" || seen[path] {
			return failure("scope_invalid")
		}
		seen[path] = true
		for _, k := range []string{"files", "directories"} {
			ps, ok := objectsIn(u[k])
			if !ok {
				return failure("scope_invalid")
			}
			for _, proof := range ps {
				p := asText(proof["path"])
				if !relative(p) || p != path && !strings.HasPrefix(p, path+"/") {
					return failure("scope_invalid")
				}
			}
		}
	}
	for _, id := range a.ids {
		if !seen["conversations/"+id+".db"] {
			return failure("scope_invalid")
		}
	}
	protected, ok := objectsIn(e["preserved"])
	if !ok {
		return failure("scope_invalid")
	}
	for _, p := range protected {
		rel := asText(p["path"])
		if !relative(rel) || seen[rel] || p["kind"] != "remove" {
			return failure("scope_invalid")
		}
	}
	return nil
}
func (a approved) checkNamespace(removed map[string]bool) error {
	head, entries, e := namesIn(a.root, "")
	if e != nil || !equal(head["identity"], a.evidence["root_identity"]) {
		return failure("root_replaced")
	}
	actual := []string{}
	for _, s := range entries {
		if s == ".local-agent-manager" || s == ".local-agent-record-janitor" {
			if hostfs.NewProbe().Inspect(join(a.root, s), "Antigravity", "dir").Status != "present" {
				return failure("profile_layout_changed")
			}
			continue
		}
		actual = append(actual, s)
	}
	if !equal(actual, a.evidence["root_entries"]) {
		return failure("profile_layout_changed")
	}
	dirs, _ := objectsIn(a.evidence["directories"])
	for _, d := range dirs {
		rel := asText(d["path"])
		found, _, e := namesIn(a.root, rel)
		if e != nil {
			return e
		}
		exp := object{}
		for k, v := range d {
			exp[k] = v
		}
		if ns, ok := texts(d["entries"]); ok {
			kept := []string{}
			for _, n := range ns {
				if !removed[rel+"/"+n] {
					kept = append(kept, n)
				}
			}
			exp["entries"] = kept
		}
		if !equal(exp, found) {
			return failure("session_set_changed")
		}
	}
	return nil
}
func (a approved) retained() error {
	units, _ := objectsIn(a.evidence["preserved"])
	for _, u := range units {
		f, e := maintenance.FrozenTree(a.root, asText(u["path"]))
		if e != nil || !equal(f, u) {
			return failure("preserved_file_changed")
		}
	}
	return nil
}
func (a approved) physicalRemaining() (int, error) {
	if e := a.qualified(); e != nil {
		return 0, e
	}
	binary, _, e := maintenance.FrozenFile(filepath.Dir(a.runtime), filepath.Base(a.runtime), maxFile, 0)
	if e != nil || !equal(binary, obj(a.evidence["runtime"])["file"]) {
		return 0, failure("runtime_binding_changed")
	}
	count := 0
	removed := map[string]bool{}
	units, _ := objectsIn(a.evidence["changes"])
	for _, u := range units {
		rel := asText(u["path"])
		v := hostfs.NewProbe().Inspect(join(a.root, filepath.FromSlash(rel)), "Antigravity", "")
		if v.Status == "missing" {
			removed[rel] = true
			continue
		}
		f, e := maintenance.FrozenTree(a.root, rel)
		if e != nil || !equal(f, u) {
			return 0, failure("session_state_unknown")
		}
		count++
	}
	if e = a.checkNamespace(removed); e != nil {
		return 0, e
	}
	if e = a.retained(); e != nil {
		return 0, e
	}
	files, _ := objectsIn(a.evidence["summary_files"])
	summary, _, e := maintenance.FrozenFile(a.root, "conversation_summaries.db", maxFile, 0)
	if e != nil || !equal(summary["identity"], files[0]["identity"]) {
		return 0, failure("summary_state_unknown")
	}
	e = ReadReplica(join(a.root, "conversation_summaries.db"), func(ctx context.Context, db *sql.DB) error {
		edges, e := validateDatabase(ctx, db)
		if e != nil {
			return e
		}
		o, e := objects(ctx, db)
		if e != nil {
			return e
		}
		schema, e := schemaID(o)
		if e != nil || schema != asText(a.evidence["summary_schema_sha256"]) {
			return failure("summary_schema_changed")
		}
		actual, e := logicalHash(ctx, db)
		if e != nil {
			return e
		}
		if actual != asText(a.evidence["summary_after"]) {
			if actual != asText(a.evidence["summary_before"]) {
				return failure("summary_state_unknown")
			}
			count++
			return nil
		}
		rows, e := readRows(ctx, db, a.root, false, edges)
		if e != nil {
			return e
		}
		for _, r := range rows {
			if slices.Contains(a.ids, asText(r["record_id"])) || slices.Contains(a.ids, asText(r["parent_record_id"])) {
				return failure("summary_delete_unverified")
			}
		}
		return nil
	})
	if e != nil {
		return 0, e
	}
	if c := obj(a.evidence["cache"]); c != nil {
		before := obj(c["before"])
		f, _, e := maintenance.FrozenFile(a.root, asText(before["path"]), maxText, 0)
		if e != nil || !equal(f["identity"], before["identity"]) {
			return 0, failure("resume_cache_state_unknown")
		}
		if asText(f["sha256"]) != asText(c["after_sha256"]) || !equal(f["size"], c["after_size"]) {
			if !equal(f, before) {
				return 0, failure("resume_cache_state_unknown")
			}
			count++
		}
	}
	if e = a.checkNamespace(removed); e != nil {
		return 0, e
	}
	return count, nil
}
func contentTag(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
