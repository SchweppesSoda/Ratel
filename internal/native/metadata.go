package native

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func display(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	for _, marker := range []string{"transcript start", "the following is the codex agent history", ">>> approval request", "reviewed codex session id:"} {
		if strings.Contains(strings.ToLower(s), marker) {
			return "Automatic review record"
		}
	}
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 240 {
		return string(r[:239]) + "…"
	}
	return string(r)
}
func safeSource(v any) any {
	if s, ok := v.(string); ok {
		if len(s) > 16384 {
			return nil
		}
		return s
	}
	m, ok := v.(doc)
	if !ok {
		return nil
	}
	d := doc{}
	for _, k := range []string{"subagent", "thread_spawn", "parent_thread_id", "agent_nickname", "agent_role", "agent_path"} {
		if item, ok := m[k]; ok {
			if val := safeSource(item); val != nil {
				d[k] = val
			}
		}
	}
	return d
}
func compact(d doc) doc {
	r := doc{}
	for k, v := range d {
		if v != nil {
			switch k {
			case "source":
				if v = safeSource(v); v == nil {
					continue
				}
			case "name", "title", "display_name", "thread_name":
				v = display(str(v))
				if v == nil {
					continue
				}
			}
			r[k] = v
		}
	}
	return r
}
func setFrom(x []string) map[string]bool {
	m := map[string]bool{}
	for _, s := range x {
		m[s] = true
	}
	return m
}
func tag(v any) (bool, []string) {
	if s, ok := v.(string); ok {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "subagent", "guardian", "guardian_review":
			return true, nil
		}
		var decoded doc
		if json.Unmarshal([]byte(s), &decoded) != nil {
			return false, nil
		}
		v = decoded
	}
	m, _ := v.(doc)
	p := map[string]bool{}
	child := false
	for _, f := range []string{"subagent", "thread_spawn"} {
		if a, ok := m[f]; ok {
			child = true
			container, _ := a.(doc)
			if f == "subagent" {
				container, _ = container["thread_spawn"].(doc)
			}
			if s := trim(container["parent_thread_id"]); s != "" {
				p[s] = true
			}
		}
	}
	return child, keys(p)
}
func (c *catalog) lineage() {
	gather := func(id, label string, v doc) {
		if p := trim(v["parent_thread_id"]); p != "" {
			c.edge(p, id)
		}
		for _, k := range []string{"source", "thread_source"} {
			_, parents := tag(v[k])
			for _, p := range parents {
				c.edge(p, id)
			}
		}
	}
	for id, row := range c.rows {
		gather(id, "threads", row)
	}
	for id, list := range c.rollouts {
		for _, r := range list {
			gather(id, "session_meta", r)
		}
	}
}
func (c *catalog) ids() []string {
	m := map[string]bool{}
	if c.desktop != nil {
		for id := range c.desktop.threads {
			m[id] = true
		}
	}
	for k := range c.rows {
		m[k] = true
	}
	for k := range c.rollouts {
		m[k] = true
	}
	for k := range c.legacy {
		m[k] = true
	}
	for k := range c.parents {
		m[k] = true
	}
	for k := range c.children {
		m[k] = true
	}
	return keys(m)
}

// publicRows projects the inventory columns without reading the database again.
// Physical writer evidence retains the original, complete rows.
func (c *catalog) publicRows(ids []string) *catalog {
	view := *c
	view.rows = map[string]doc{}
	for _, id := range ids {
		if raw := c.rows[id]; raw != nil {
			row := doc{}
			for _, key := range columns {
				if value, ok := raw[key]; ok {
					row[key] = value
				}
			}
			view.rows[id] = row
		}
	}
	return &view
}

func (c *catalog) descendants(id string) []string {
	seen := map[string]bool{id: true}
	work := []string{id}
	for len(work) > 0 {
		n := work[len(work)-1]
		work = work[:len(work)-1]
		for k := range c.children[n] {
			if !seen[k] {
				seen[k] = true
				work = append(work, k)
			}
		}
	}
	delete(seen, id)
	return keys(seen)
}

// On Windows Codex indexes the extended DOS path and writes the ordinary
// path in the rollout. Keep both spellings in the original evidence.
func sameWindowsCWD(indexed, rollout string) bool {
	if runtime.GOOS != "windows" || indexed != `\\?\`+rollout || filepath.Clean(rollout) != rollout {
		return false
	}
	plain, err := observed(rollout, "dir")
	if err != nil {
		return false
	}
	extended, err := os.Lstat(indexed)
	return err == nil && extended.IsDir() && os.SameFile(plain, extended)
}

func (c *catalog) summary(id string) doc {
	row := c.rows[id]
	refs := c.rollouts[id]
	srcs, conf := map[string]bool{}, map[string]bool{}
	var evidence []string
	if row != nil {
		evidence = append(evidence, "threads="+hash(row))
	}
	for _, v := range refs {
		srcs["session_meta"] = true
		evidence = append(evidence, "session_meta="+hash(v))
	}
	names := keys(c.legacy[id])
	if len(names) > 0 {
		srcs["session_index.thread_name"] = true
		evidence = append(evidence, "session_index.thread_name="+hash(names))
		if len(names) > 1 {
			conf["legacy thread_name has conflicting values: "+canonical(names)] = true
		}
	}
	sort.Strings(evidence)
	if evidence == nil {
		evidence = []string{}
	}
	for _, k := range []string{"name", "title", "cwd", "git_origin_url", "originator", "thread_source", "source", "archived", "agent_nickname", "agent_role", "agent_path"} {
		if _, ok := row[k]; ok {
			srcs["threads."+k] = true
		}
	}
	s := doc{"thread_id": id, "indexed": row != nil, "parent_thread_ids": keys(c.parents[id]), "metadata_evidence_fingerprints": evidence}
	for _, k := range []string{"cwd", "originator", "name", "title", "git_origin_url", "agent_nickname", "agent_role", "agent_path"} {
		d := trim(row[k])
		others := map[string]bool{}
		for _, r := range refs {
			if x := trim(r[k]); x != "" {
				if k == "cwd" && sameWindowsCWD(d, x) {
					x = d
				}
				others[x] = true
			}
		}
		if len(others) > 1 {
			conf[k+" has conflicting non-database values: "+canonical(keys(others))] = true
		}
		if d == "" && len(others) == 1 {
			d = keys(others)[0]
		} else if d != "" && (len(others) > 1 || len(others) == 1 && !others[d]) {
			conf[k+" differs between threads and other metadata: threads="+canonical([]string{d})+",other="+canonical(keys(others))] = true
		}
		s[k] = nullable(d)
	}
	parents := c.parents[id]
	child := len(parents) > 0
	for _, r := range append([]doc{row}, refs...) {
		for _, k := range []string{"source", "thread_source"} {
			is, _ := tag(r[k])
			child = child || is
		}
	}
	s["is_subagent"] = child
	var archived any
	if a, ok := row["archived"].(int64); ok && (a == 0 || a == 1) {
		archived = a == 1
	}
	arch := map[bool]bool{}
	for _, r := range refs {
		a, _ := r["archived"].(bool)
		arch[a] = true
	}
	if len(arch) > 1 {
		conf["archived has conflicting rollout values"] = true
	} else if len(arch) == 1 {
		for v := range arch {
			if archived == nil {
				archived = v
			} else if archived != v {
				conf["archived differs between threads and rollout metadata"] = true
			}
		}
	}
	s["archived"] = archived
	s["metadata_sources"] = keys(srcs)
	s["metadata_conflicts"] = keys(conf)
	approval := doc{"schema_version": 1}
	for k, v := range s {
		approval[k] = v
	}
	s["metadata_fingerprint"] = "v1:" + hash(approval)
	s["display_name"], s["display_name_source"], s["project_label"] = nil, nil, nil
	for _, k := range []string{"name", "title"} {
		if s[k] != nil {
			s["display_name"] = s[k]
			s["display_name_source"] = "threads." + k
			break
		}
	}
	if s["display_name"] == nil && len(names) > 0 {
		s["display_name"], s["display_name_source"] = names[0], "session_index.thread_name"
	}
	if cwd := str(s["cwd"]); cwd != "" {
		slash := strings.TrimRight(strings.ReplaceAll(cwd, "\\", "/"), "/")
		if slash != "" {
			label := filepath.Base(filepath.FromSlash(slash))
			if !strings.HasSuffix(label, ":") {
				s["project_label"] = label
			}
		}
	}
	return s
}
func (c *catalog) row(id string) doc {
	s := c.summary(id)
	list := []doc{}
	for _, r := range c.rollouts[id] {
		list = append(list, compact(r))
	}
	parents := keys(c.parents[id])
	line := "root"
	if s["is_subagent"] == true {
		line = "unknown"
		if len(parents) > 1 {
			line = "conflict"
		} else if len(parents) == 1 {
			p := parents[0]
			if p == id {
				line = "conflict"
			} else if c.rows[p] != nil || len(c.rollouts[p]) > 0 {
				line = "known"
			} else {
				line = "missing_parent"
			}
		}
	}
	artifact := c.rows[id] != nil || len(list) > 0
	class := "healthy"
	if line == "missing_parent" {
		class = "orphan_native"
	} else if line == "conflict" || line == "unknown" {
		class = "broken_relation"
	} else if !artifact && c.legacy[id] != nil {
		class = "stale_index"
	}
	blocks, codes := []string{}, []string{}
	for _, f := range c.failures {
		blocks = append(blocks, str(f["source"])+": "+str(f["message"]))
	}
	sort.Strings(blocks)
	if !artifact {
		codes = append(codes, "no_native_artifact")
		blocks = append(blocks, "No SQLite thread row or verifiable rollout remains")
	}
	if c.nativeCascadeUnknown() {
		codes = append(codes, "spawn_edge_open")
		blocks = append(blocks, "Cascade inventory is incomplete")
	}
	r := doc{"action_id": "record:v1:" + hash(doc{"schema": "managed-conversation-action-v1", "codex_home": c.root, "thread_id": id}), "codex_home": c.root, "thread_id": id,
		"summary": compact(s), "rollouts": list, "frontend_sessions": []doc{}, "descendant_thread_ids": c.descendants(id), "lineage_status": line, "indexed": c.rows[id] != nil,
		"legacy_indexed": c.legacy[id] != nil, "artifact_present": artifact, "desktop_state_present": false, "deletable": artifact && len(blocks) == 0,
		"cascade_unknown": c.nativeCascadeUnknown(), "blockers": blocks, "blocker_codes": codes, "codex_bin_hints": []string{}, "classification": class}
	if c.rows[id] != nil {
		r["thread_index"] = compact(c.rows[id])
	}
	c.desktopRecord(r)
	return r
}
