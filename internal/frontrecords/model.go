// Package frontrecords renders bounded frontend metadata for the public
// records command. Provider handles describe restoration, not native ownership.
package frontrecords

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
)

type doc = map[string]any
type options = map[string][]string
type target struct {
	id, engine, root, cwd, kind, class string
	database                           string
	sub                                bool
	refs                               []doc
	blockers                           []string
	metadata                           doc
}
type inventory struct {
	client  string
	binding *explicitManifest
	rows    []target
	errors  []doc
	roots   []string
	engines map[string]bool
}

func text(v any) string { s, _ := v.(string); return s }
func last(o options, k string) string {
	vs := o[k]
	if len(vs) == 0 {
		return ""
	}
	return vs[len(vs)-1]
}
func sorted[T any](m map[string]T) []string {
	r := make([]string, 0, len(m))
	for k := range m {
		r = append(r, k)
	}
	sort.Strings(r)
	return r
}
func stringList(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}
func rows(a []doc) []doc {
	if a == nil {
		return []doc{}
	}
	return a
}
func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func python(v any, ascii bool) []byte {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return nil
	}
	var out bytes.Buffer
	inside, escape := false, false
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if ascii && r > 127 {
			for _, x := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&out, "\\u%04x", x)
			}
		} else {
			out.WriteRune(r)
		}
		if escape {
			escape = false
			continue
		}
		if inside && r == '\\' {
			escape = true
			continue
		}
		if r == '"' {
			inside = !inside
		}
		if !inside && (r == ':' || r == ',') {
			out.WriteByte(' ')
		}
	}
	return out.Bytes()
}
func compact(m doc) doc {
	r := doc{}
	for k, v := range m {
		if v != nil {
			r[k] = v
		}
	}
	return r
}
func engine(client, v string) string {
	switch v {
	case "codex", "pi":
		return v
	case "claude":
		if client == "paseo" {
			return v
		}
	case "claudeAgent":
		if client == "t3code" {
			return "claude"
		}
	case "":
		return "unknown"
	}
	return "unsupported:" + strings.ToLower(strings.TrimSpace(v))
}
func tally() map[string]int {
	m := map[string]int{}
	for _, k := range strings.Fields("healthy orphan_native orphan_frontend orphan_project broken_relation stale_index partial_remote corrupt_unreadable unknown_operation unverified") {
		m[k] = 0
	}
	return m
}
func capability(c, e string) doc {
	reason := "Paseo registry metadata only; native roots, daemon writers and deletion effects are unverified"
	if c == "t3code" {
		reason = "T3 Code metadata; native homes and full local restoration closure require qualification"
	}
	if c == "qwenwork" {
		reason = "QwenWork CN metadata. On Windows, an exact Desk plan separately checks the historical identity, SDK transcript and application stores."
	} else if c == "workbuddy" {
		reason = "WorkBuddy database metadata and recognized local references; cleanup requires verified writers and recovery sources."
	}
	if e == "unsupported:antigravity" {
		if c == "t3code" {
			reason = "T3 Code exposes Antigravity-labelled thread metadata. Native ownership and storage schema are unverified. Full local cleanup is unsupported."
		} else {
			reason = "Paseo exposes Antigravity-labelled registry metadata. Native ownership and storage schema require a qualified CLI binding before full local cleanup."
		}
	}
	return doc{"client": c, "engine": e, "inventory": true, "native_delete": false, "frontend_session_delete": false, "frontend_reference_delete": false, "frontend_project_delete": false, "remote_delete": false, "verify": false, "mode": "inventory_only", "reason": reason, "blocker_codes": []string{}, "blockers": []doc{}}
}
func (t target) store(client string) doc {
	kind := "paseo_registry"
	if client == "t3code" {
		kind = "t3code_database"
	} else if client == "qwenwork" {
		kind = "office_profile"
	} else if client == "workbuddy" {
		kind = "workbuddy_root"
	}
	if t.database != "" {
		return doc{"backend": client, "kind": "office_database", "path": t.root, "canonical_path": t.root, "database": t.database, "value": client + ":office_database:" + t.database}
	}
	return doc{"backend": client, "kind": kind, "path": t.root, "canonical_path": t.root, "value": client + ":" + kind + ":" + t.root}
}
func (t target) key(c string) string { return text(t.store(c)["value"]) + ":" + t.kind + ":" + t.id }
func (t target) project(c string) doc {
	if t.cwd == "" {
		return nil
	}
	return doc{"client": c, "kind": "path", "value": t.cwd, "display_name": nil, "stable_id": c + ":path:" + t.cwd}
}
func (t target) render(c string) doc {
	k := doc{"store": t.store(c), "record_id": t.id, "kind": t.kind, "value": t.key(c)}
	kind := "conversation"
	if t.sub {
		kind = "subagent"
	}
	refs := []string{}
	for _, ref := range t.refs {
		refs = append(refs, text(ref["binding_key"]))
	}
	d := doc{"client": c, "engine": t.engine, "record_key": k, "record_id": t.id, "record_kind": kind, "is_subagent": t.sub, "parent_thread_ids": []string{}, "descendant_thread_ids": []string{}, "lineage_status": "unknown", "cleanup_eligible": false, "frontend_reference_ids": []string{t.id}, "frontend_binding_keys": refs, "classification": "unverified", "capability": capability(c, t.engine), "action_ids": []string{}, "blocker_codes": stringList(t.blockers), "blockers": []doc{}, "project_row_evidence": []doc{}, "references": rows(t.refs), "relations": []doc{}, "record_metadata": t.metadata}
	if proj := t.project(c); proj != nil {
		d["project_key"] = compact(proj)
	}
	if t.class != "" {
		d["classification"] = t.class
	}
	if c == "qwenwork" || c == "workbuddy" {
		d["native_thread_id"] = t.id
		d["lineage_status"] = "root"
		d["frontend_reference_ids"] = refs
	}
	if t.database != "" {
		delete(d, "native_thread_id")
		d["lineage_status"] = "unknown"
	}
	if c == "workbuddy" {
		blocks := []doc{}
		for _, code := range t.blockers {
			blocks = append(blocks, doc{"blocker_code": code, "scope": "workbuddy_session"})
		}
		d["blockers"] = blocks
		d["capability"].(doc)["blockers"] = blocks
		d["capability"].(doc)["blocker_codes"] = stringList(t.blockers)
	}
	return d
}
func reference(client, source, id, provider, locator, value, kind, key string) doc {
	namespace := "local"
	if kind == "path" && !filepath.IsAbs(value) {
		namespace = "opaque"
	}
	r := doc{"client": client, "source": source, "frontend_id": id, "raw_backend": provider, "engine": engine(client, provider), "binding_key": key, "kind": "restore", "lifecycle": "restorable", "source_locator": locator, "evidence_complete": false, "host": "local", "path_namespace": namespace, "opaque_native_locator": value}
	if kind == "id" {
		r["native_id"] = value
	}
	return r
}
func (i *inventory) issue(root, path, msg string, blocking bool) {
	typ := "T3CodeInventoryIncomplete"
	if i.client == "paseo" {
		typ = "PaseoInventoryIncomplete"
		if !blocking {
			typ = "PaseoCleanupUnavailable"
		}
	}
	d := doc{"source": path, "database": path, "profile_root": root, "message": msg, "error_type": typ, "blocks_delete": true, "blocks_inventory": blocking}
	if i.client == "qwenwork" {
		d["error_type"] = "OfficeInventoryIncomplete"
		if !blocking {
			d["error_type"] = "OfficeUnassignedReference"
		}
		d["store"] = (target{root: root}).store(i.client)
	} else if i.client == "workbuddy" {
		d["error_type"] = "WorkBuddyInventoryIncomplete"
		d["store"] = (target{root: root}).store(i.client)
	}
	i.errors = append(i.errors, d)
}
