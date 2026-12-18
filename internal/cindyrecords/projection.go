package cindyrecords

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func unnull(m doc) doc {
	out := doc{}
	for k, v := range m {
		if v == nil {
			continue
		}
		if nested, ok := v.(doc); ok {
			out[k] = unnull(nested)
		} else {
			out[k] = v
		}
	}
	return out
}
func ascii(b []byte) string {
	var out strings.Builder
	for _, v := range string(b) {
		if v < 127 {
			out.WriteRune(v)
			continue
		}
		if v <= 0xffff {
			fmt.Fprintf(&out, "\\u%04x", v)
		} else {
			a, b := utf16.EncodeRune(v)
			fmt.Fprintf(&out, "\\u%04x\\u%04x", a, b)
		}
	}
	return out.String()
}
func (b binding) refKind() string {
	if b.boundary != nil {
		return "agent_switch"
	}
	return "current"
}
func (b binding) bindingKey() string {
	return b.keyFor(canonical(b.database))
}
func (b binding) keyFor(database string) string {
	ids := []any{"cindy", database, b.id, b.engine, b.handle, b.refKind(), b.boundary}
	if b.host != "local" {
		ids = append(ids, b.host, b.foreign)
	}
	raw, _ := legacy.CanonicalJSON(ids)
	return ascii(raw)
}
func (b binding) approval(d inventoryDatabase) doc {
	m := doc{"schema_version": 1, "platform": "cindy", "database": d.db, "platform_session_id": b.id, "thread_id": b.handle, "backend": b.engine,
		"status": b.status, "updated_at_ms": b.updated, "is_live": strings.ToLower(str(b.status)) != "deleted", "reference_kind": b.refKind(), "boundary_id": b.boundary, "boundary_created_at_ms": b.created, "boundary_rewind_at_ms": b.rewind, "cindy_profile_root": b.root, "owner_client": "cindy", "owner_process_root": d.root}
	if b.host != "local" {
		m["execution_host"] = b.host
		m["remote_native_locator"] = b.foreign
	}
	return m
}
func (b binding) session(d inventoryDatabase) doc {
	m := b.approval(d)
	m["owner_process_root"] = b.root
	locator := doc{"cindy_session_id": b.id}
	reference := doc{"schema_version": 1, "platform": "cindy", "database": b.database, "operation": "clear_session_sdk_session_id", "table": "sessions", "locator": locator, "expected": doc{"native_session_id": b.handle, "agent_kind": b.kind, "reference_kind": b.refKind()}, "session_schema_fingerprint": b.sessionSchema, "session_row_fingerprint": b.sessionHash, "exact": b.host == "local"}
	if b.boundary != nil {
		reference["operation"] = "remove_agent_switch_from_sdk_session_id"
		reference["table"] = "messages"
		reference["locator"] = doc{"cindy_session_id": b.id, "message_id": b.boundary}
		reference["message_schema_fingerprint"] = b.messageSchema
		reference["message_row_fingerprint"] = b.messageHash
		reference["message_content_sha256"] = b.messageContent
	}
	terminal := strings.ToLower(str(b.status))
	var normalized any
	if terminal != "" {
		normalized = terminal
	}
	deletion := doc{"schema_version": 1, "platform": "cindy", "database": b.database, "operation": "delete_terminal_session", "table": "sessions", "locator": locator, "expected": doc{"session_status": normalized, "agent_kind": b.kind}, "session_schema_fingerprint": b.sessionSchema, "session_row_fingerprint": b.sessionHash, "exact": b.host == "local" && terminal == "deleted"}
	detail := doc{"agent_kind": b.kind, "source": b.source, "created_at": b.sessionCreated, "parent_session_id": b.parent, "working_dir": b.cwd, "reference_kind": b.refKind(), "historical": b.boundary != nil, "boundary_id": b.boundary, "boundary_created_at_ms": b.created, "boundary_rewind_at_ms": b.rewind, "cindy_profile_root": b.root, "frontend_reference": reference, "frontend_session": deletion}
	if b.agyProviderID != "" {
		detail["provider_id"] = b.agyProviderID
	}
	if b.host != "local" {
		detail["execution_host"] = b.host
		detail["remote_native_locator"] = b.foreign
	}
	m["details"] = detail
	return unnull(m)
}
func snapshot(path string, d inventoryDatabase, refs []binding) doc {
	sorted := append([]binding{}, refs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].id != sorted[j].id {
			return sorted[i].id < sorted[j].id
		}
		return str(sorted[i].handle) < str(sorted[j].handle)
	})
	approval := []doc{}
	for _, b := range sorted {
		approval = append(approval, b.approval(d))
	}
	raw, _ := legacy.CanonicalJSON(approval)
	sessions := []doc{}
	live := map[string]bool{}
	for _, b := range refs {
		sessions = append(sessions, b.session(d))
		if b.handle != nil && strings.ToLower(str(b.status)) != "deleted" {
			live[str(b.handle)] = true
		}
	}
	ids := []string{}
	for s := range live {
		ids = append(ids, s)
	}
	sort.Strings(ids)
	return doc{"client": "cindy", "database": path, "fingerprint": "v1:" + sum(raw), "records": sessions, "live_native_ids": ids}
}
func classifications() map[string]int {
	return map[string]int{"healthy": 0, "orphan_native": 0, "orphan_frontend": 0, "orphan_project": 0, "broken_relation": 0, "stale_index": 0, "partial_remote": 0, "corrupt_unreadable": 0, "unknown_operation": 0, "unverified": 0}
}
func capability(engine string, remote bool) doc {
	reason := "Cindy frontend references do not establish a native store or authorize a mutation"
	code := "native_root_unverified"
	if remote {
		reason = "Cindy native history belongs to the provider's execution host"
		code = "cindy_execution_host_required"
	}
	return doc{"client": "cindy", "engine": engine, "inventory": true, "native_delete": false, "frontend_session_delete": false, "frontend_reference_delete": false, "frontend_project_delete": false, "remote_delete": false, "verify": false, "mode": "inventory_only", "reason": reason, "blocker_codes": []string{code}, "blockers": []doc{{"blocker_code": code, "message": reason}}}
}
func (b binding) project() doc {
	p := str(b.cwd)
	if hostfs.Local(p) == "" || b.host == "unknown" || strings.HasPrefix(b.host, "ssh:") {
		return nil
	}
	p = filepath.Clean(p)
	return doc{"client": "cindy", "kind": "path", "value": p, "display_name": filepath.Base(p), "stable_id": "cindy:path:" + p}
}
func (b binding) target() doc {
	cap := capability(b.engine, b.host != "local")
	k := b.key
	lifecycle := "live"
	if strings.ToLower(str(b.status)) == "deleted" {
		lifecycle = "deleted"
	}
	kind := "current"
	loc := b.id
	if b.boundary != nil {
		kind = "history"
		loc = str(b.boundary)
	}
	namespace := "local"
	if b.host != "local" {
		namespace = "opaque"
	}
	ref := unnull(doc{"client": "cindy", "source": b.database, "frontend_id": b.id, "native_id": b.handle, "raw_backend": b.kind, "engine": b.engine, "binding_key": k, "kind": kind, "lifecycle": lifecycle, "source_locator": loc, "evidence_complete": b.host == "local", "host": b.host, "path_namespace": namespace, "opaque_native_locator": b.foreign})
	if b.agyProviderID != "" {
		ref["provider_id"] = b.agyProviderID
	}
	t := doc{"client": "cindy", "engine": b.engine, "record_id": b.id, "record_kind": "conversation", "is_subagent": false, "parent_thread_ids": []string{}, "descendant_thread_ids": []string{}, "lineage_status": "root", "cleanup_eligible": false, "frontend_reference_ids": []string{"cindy:" + b.id}, "frontend_binding_keys": []string{k}, "classification": "unverified", "capability": cap, "action_ids": []string{}, "blocker_codes": cap["blocker_codes"], "blockers": cap["blockers"], "project_row_evidence": []any{}, "references": []doc{ref}, "relations": []any{}}
	if b.handle != nil {
		t["native_thread_id"] = b.handle
	}
	if p := b.project(); p != nil {
		t["project_key"] = p
	}
	if b.host != "local" {
		t["record_metadata"] = unnull(doc{"execution_host": b.host, "session_status": b.status, "working_dir": b.cwd, "boundary_id": b.boundary})
	}
	return t
}
