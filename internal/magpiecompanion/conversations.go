package magpiecompanion

import (
	"path/filepath"
	"strings"
)

func (s *selection) conversations() error {
	root := filepath.Join(s.config, "gateway-conversations")
	days, e := s.fs.names(root)
	if e != nil {
		return e
	}
	claimed, unbound := map[string]bool{}, map[string]bool{}
	for k := range s.keys {
		claimed[keyDigest(k)] = true
	}
	for k := range s.unbound {
		unbound[keyDigest(k)] = true
	}
	for _, day := range days {
		if !dayName.MatchString(day) {
			return fail("conversation_layout_unqualified")
		}
		p := filepath.Join(root, day)
		buckets, e := s.fs.names(p)
		if e != nil {
			return e
		}
		for _, hash := range buckets {
			if !hexKey.MatchString(hash) {
				return fail("conversation_identity_invalid")
			}
			if unbound[hash] {
				return fail("gateway_identity_unmapped")
			}
			if !claimed[hash] {
				continue
			}
			bucket := filepath.Join(p, hash)
			names, e := s.fs.names(bucket)
			if e != nil {
				return e
			}
			check := func(row obj) error {
				k := Key{asString(row["agent"]), asString(row["session"])}
				if _, ok := s.keys[k]; !ok || keyDigest(k) != hash {
					return fail("conversation_identity_conflict")
				}
				return nil
			}
			for _, name := range names {
				data, present, e := s.fs.file(filepath.Join(bucket, name), true)
				if e != nil {
					return e
				}
				if !present {
					return fail("store_changed")
				}
				switch {
				case name == "turns.jsonl":
					e = lines(data, false, check)
				case strings.HasSuffix(name, ".json"):
					var v any
					v, e = decode(data)
					if e == nil {
						e = check(asMap(v))
					}
				default:
					return fail("conversation_file_unqualified")
				}
				if e != nil {
					return e
				}
			}
			if e = s.removeTree(bucket); e != nil {
				return e
			}
			s.counts["recorded_conversations"]++
		}
	}
	return nil
}

func (s *selection) trash() error {
	root := filepath.Join(s.config, "trash", "sessions")
	agents, e := s.fs.names(root)
	if e != nil {
		return e
	}
	for _, group := range agents {
		groupdir := filepath.Join(root, group)
		members, e := s.fs.names(groupdir)
		if e != nil {
			return e
		}
		for _, member := range members {
			p := filepath.Join(groupdir, member)
			data, ok, e := s.fs.file(filepath.Join(p, "session.json"), true)
			if e != nil {
				return e
			}
			if !ok {
				return fail("trash_manifest_missing")
			}
			v, e := decode(data)
			if e != nil {
				return e
			}
			row := asMap(v)
			items, ok := row["items"].([]any)
			if !ok || !hasOnly(row, "key", "agent", "id", "title", "cwd", "last", "deleted", "size", "items", "gateway", "forgot", "codex_catalog") {
				return fail("trash_manifest_unqualified")
			}
			for _, v := range items {
				item := asMap(v)
				if len(item) != 2 || !hasOnly(item, "from", "name") {
					return fail("trash_manifest_unqualified")
				}
			}
			selected, e := s.trashMatch(group, row, items)
			if e != nil {
				return e
			}
			if !selected {
				continue
			}
			if e = s.catalog(row); e != nil {
				return e
			}
			if e = s.removeTree(p); e != nil {
				return e
			}
			s.counts["trash_sessions"]++
		}
	}
	return nil
}

func (s *selection) trashMatch(group string, row obj, items []any) (bool, error) {
	k := Key{asString(row["agent"]), asString(row["id"])}
	_, selected := s.keys[k]
	gateway, forgot := truth(row["gateway"]), truth(row["forgot"])
	if gateway && s.unbound[k] {
		return false, fail("gateway_identity_unmapped")
	}
	gqual, _ := row["gateway"].(bool)
	fqual, _ := row["forgot"].(bool)
	matched := selected && (gqual || fqual)
	if matched && gateway {
		if group != "gateway" {
			return false, fail("trash_gateway_layout_unqualified")
		}
		for _, v := range items {
			from := asString(asMap(v)["from"])
			if nativePath(from) == "" {
				return false, fail("absolute_local_path_required")
			}
			parent := filepath.Dir(from)
			if filepath.Base(from) != keyDigest(k) || !dayName.MatchString(filepath.Base(parent)) || nativePath(filepath.Dir(parent)) != nativePath(filepath.Join(s.config, "gateway-conversations")) {
				return false, fail("trash_gateway_mapping_unproven")
			}
			if _, e := local(from); e != nil {
				return false, e
			}
		}
	}
	if matched && forgot && len(items) != 0 {
		return false, fail("trash_forgot_items_unqualified")
	}
	if gateway || forgot {
		return matched, nil
	}
	for _, r := range s.records {
		if backend(k.Agent) != r.Engine || r.ID != k.ID {
			continue
		}
		if len(items) == 0 {
			return false, fail("trash_native_mapping_unproven")
		}
		for _, v := range items {
			from := asString(asMap(v)["from"])
			if nativePath(from) == "" {
				return false, fail("absolute_local_path_required")
			}
			if !within(from, r.Root) {
				return false, fail("trash_native_mapping_unproven")
			}
			if r.Engine == "pi" && !s.source[nativePath(from)] {
				return false, fail("trash_pi_source_path_unproven")
			}
			if _, e := local(from); e != nil {
				return false, e
			}
		}
		matched = true
	}
	return matched, nil
}

func (s *selection) catalog(row obj) error {
	raw, exists := row["codex_catalog"]
	if !exists {
		return nil
	}
	items, ok := raw.([]any)
	if !ok || len(items) > 0 && (asString(row["agent"]) != "codex" || truth(row["gateway"]) || truth(row["forgot"])) {
		return fail("trash_catalog_scope_unproven")
	}
	allowed := map[string]bool{}
	for _, r := range s.records {
		if r.Engine == "codex" {
			allowed[r.ID] = true
		}
	}
	for _, v := range items {
		saved := asMap(v)
		if len(saved) != 3 || !hasOnly(saved, "db", "cols", "vals") {
			return fail("trash_catalog_scope_unproven")
		}
		db := asString(saved["db"])
		if nativePath(db) == "" {
			return fail("absolute_local_path_required")
		}
		if name := filepath.Base(db); name != "codex.db" && name != "codex-dev.db" {
			return fail("trash_catalog_scope_unproven")
		}
		cols, ok := saved["cols"].([]any)
		vals, vok := saved["vals"].([]any)
		if !ok || !vok || len(cols) != len(vals) {
			return fail("trash_catalog_scope_unproven")
		}
		seen := map[string]bool{}
		thread := -1
		for i, v := range cols {
			name, ok := v.(string)
			value := asMap(vals[i])
			if !ok || seen[name] || value == nil || len(value) > 1 || !hasOnly(value, "s", "i", "r", "b") {
				return fail("trash_catalog_scope_unproven")
			}
			seen[name] = true
			if name == "thread_id" {
				thread = i
			}
		}
		if thread < 0 {
			return fail("trash_catalog_scope_unproven")
		}
		if !allowed[asString(asMap(vals[thread])["s"])] {
			return fail("trash_catalog_retained_record")
		}
	}
	return nil
}
