// Package herdrrecords projects Herdr v3 conversation references without
// resolving a native home or opening a history file, socket, or runtime.
package herdrrecords

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"math"
	"strconv"
	"strings"
	"unicode"
)

type doc = map[string]any
type observation struct {
	locator, source, agent, kind, value string
	supported                           bool
}

const maxItems = 4096

func unique(list []string, value string) []string {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}
func text(v any) string { s, _ := v.(string); return s }
func boundedText(v any, maximum int) bool {
	s, ok := v.(string)
	return ok && s != "" && len(s) <= maximum && strings.IndexFunc(s, unicode.IsControl) < 0
}
func unsigned(v any, bits int) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	if n.String() == "-0" {
		return 0, true
	}
	result, e := strconv.ParseUint(n.String(), 10, bits)
	return result, e == nil
}
func list(v any) ([]any, bool) { items, ok := v.([]any); return items, ok && len(items) <= maxItems }
func paneLayout(node any, depth int, seen map[uint64]bool) string {
	obj, ok := node.(doc)
	if !ok || len(obj) != 1 || depth > 32 {
		return "snapshot_layout_invalid"
	}
	if v, ok := obj["Pane"]; ok {
		id, valid := unsigned(v, 32)
		if !valid {
			return "snapshot_integer_invalid"
		}
		if seen[id] || len(seen) >= maxItems {
			return "snapshot_layout_invalid"
		}
		seen[id] = true
		return ""
	}
	split, ok := obj["Split"].(doc)
	if !ok || len(split) != 4 {
		return "snapshot_layout_invalid"
	}
	dir := text(split["direction"])
	ratio, ok := split["ratio"].(json.Number)
	if !ok || dir != "Horizontal" && dir != "Vertical" {
		return "snapshot_layout_invalid"
	}
	r, e := ratio.Float64()
	if e != nil || math.IsNaN(r) || math.IsInf(r, 0) || math.Abs(r) > 3.4028235e38 {
		return "snapshot_layout_invalid"
	}
	if code := paneLayout(split["first"], depth+1, seen); code != "" {
		return code
	}
	return paneLayout(split["second"], depth+1, seen)
}

// The validated JSON tree stores object members in maps. Recover the pane
// order from the original bytes because it contributes to public snapshot IDs.
func rawField(raw json.RawMessage, key string) json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	return obj[key]
}
func rawList(raw json.RawMessage) []json.RawMessage {
	var a []json.RawMessage
	_ = json.Unmarshal(raw, &a)
	return a
}
func orderedPanes(raw json.RawMessage) []string {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil
	}
	out := []string{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil
		}
		name, ok := k.(string)
		if !ok {
			return nil
		}
		var ignored json.RawMessage
		if d.Decode(&ignored) != nil {
			return nil
		}
		out = append(out, name)
	}
	return out
}
func supportedEngine(source, agent string) bool {
	return source == "herdr:"+agent && (agent == "codex" || agent == "claude" || agent == "pi")
}
func readAgent(v any, locator string) (observation, string) {
	o, ok := v.(doc)
	if !ok {
		return observation{}, "snapshot_agent_session_invalid"
	}
	if !boundedText(o["source"], 512) || !boundedText(o["agent"], 512) {
		return observation{}, "snapshot_text_invalid"
	}
	kind := text(o["kind"])
	if kind != "id" && kind != "path" {
		return observation{}, "snapshot_agent_session_kind_unsupported"
	}
	limit := 512
	if kind == "path" {
		limit = 4096
	}
	if !boundedText(o["value"], limit) {
		return observation{}, "snapshot_text_invalid"
	}
	a := observation{locator: locator, source: text(o["source"]), agent: text(o["agent"]), kind: kind, value: text(o["value"])}
	a.supported = supportedEngine(a.source, a.agent) && (a.kind == "id" || a.agent == "pi" && localLocator(a.value))
	return a, ""
}
func tabPanes(v any, keys []string) (doc, string) {
	t, ok := v.(doc)
	if !ok {
		return nil, "snapshot_tab_invalid"
	}
	if _, ok = t["zoomed"].(bool); !ok {
		return nil, "snapshot_tab_invalid"
	}
	panes, ok := t["panes"].(doc)
	if !ok || len(panes) > maxItems || len(keys) != len(panes) {
		return nil, "snapshot_panes_invalid"
	}
	ids := map[uint64]bool{}
	for _, key := range keys {
		if key == "" || strings.IndexFunc(key, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return nil, "snapshot_panes_invalid"
		}
		id, e := strconv.ParseUint(key, 10, 32)
		if e != nil {
			return nil, "snapshot_integer_invalid"
		}
		if ids[id] {
			return nil, "snapshot_panes_invalid"
		}
		ids[id] = true
	}
	layout := map[uint64]bool{}
	if code := paneLayout(t["layout"], 0, layout); code != "" {
		return nil, code
	}
	for id := range layout {
		if !ids[id] {
			return nil, "snapshot_layout_pane_missing"
		}
	}
	for _, field := range []string{"focused", "root_pane"} {
		if t[field] != nil {
			if _, ok := unsigned(t[field], 32); !ok {
				return nil, "snapshot_integer_invalid"
			}
		}
	}
	return panes, ""
}
func workspaceTabs(v any) ([]any, string) {
	w, ok := v.(doc)
	if !ok {
		return nil, "snapshot_workspace_invalid"
	}
	if !boundedText(w["identity_cwd"], 4096) {
		return nil, "snapshot_text_invalid"
	}
	tabs, ok := list(w["tabs"])
	if !ok {
		return nil, "snapshot_collection_invalid"
	}
	if a, found := w["active_tab"]; found {
		if _, ok := unsigned(a, 64); !ok {
			return nil, "snapshot_integer_invalid"
		}
	}
	return tabs, ""
}
func readTab(raw json.RawMessage, tab any, wi, ti int, items *[]observation, codes *[]string) {
	keys := orderedPanes(rawField(raw, "panes"))
	panes, code := tabPanes(tab, keys)
	if code != "" {
		*codes = unique(*codes, code)
		return
	}
	for _, key := range keys {
		p, ok := panes[key].(doc)
		if !ok {
			*codes = unique(*codes, "snapshot_pane_invalid")
			continue
		}
		if !boundedText(p["cwd"], 4096) {
			*codes = unique(*codes, "snapshot_text_invalid")
			continue
		}
		if p["agent_session"] != nil {
			a, c := readAgent(p["agent_session"], fmt.Sprintf("workspaces/%d/tabs/%d/panes/%s/agent_session", wi, ti, key))
			if c != "" {
				*codes = unique(*codes, c)
				continue
			}
			*items = append(*items, a)
			if !a.supported {
				*codes = unique(*codes, "snapshot_agent_session_unsupported")
			}
		}
		if p["agent_resume"] != nil || p["launch_argv"] != nil {
			*codes = unique(*codes, "snapshot_argv_restore_not_covered")
		}
		if p["agent_session"] == nil && (p["agent_name"] != nil || p["managed_agent_kind"] != nil) {
			*codes = unique(*codes, "snapshot_agent_metadata_not_covered")
		}
	}
}
func parse(raw []byte) ([]observation, []string) {
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		return nil, []string{"snapshot_unavailable_or_invalid"}
	}
	tree, e := hostfs.DecodeJSON(raw)
	if e != nil {
		code := "snapshot_unavailable_or_invalid"
		if e.Error() == "duplicate key" {
			code = "snapshot_duplicate_field"
		} else if nonFiniteJSON(raw) {
			code = "snapshot_json_invalid"
		}
		return nil, []string{code}
	}
	obj, _ := tree.(doc)
	version, ok := unsigned(obj["version"], 64)
	if !ok || version != 3 {
		return nil, []string{"snapshot_version_unsupported"}
	}
	workspaces, ok := list(obj["workspaces"])
	if !ok {
		return nil, []string{"snapshot_collection_invalid"}
	}
	if _, ok := unsigned(obj["selected"], 64); !ok {
		return nil, []string{"snapshot_integer_invalid"}
	}
	if a, found := obj["active"]; !found {
		return nil, []string{"snapshot_active_missing"}
	} else if a != nil {
		if _, ok := unsigned(a, 64); !ok {
			return nil, []string{"snapshot_integer_invalid"}
		}
	}
	raws := rawList(rawField(raw, "workspaces"))
	var items []observation
	var codes []string
	for wi, w := range workspaces {
		tabs, code := workspaceTabs(w)
		if code != "" {
			codes = unique(codes, code)
			continue
		}
		rawTabs := rawList(rawField(raws[wi], "tabs"))
		for ti, t := range tabs {
			readTab(rawTabs[ti], t, wi, ti, &items, &codes)
		}
	}
	return items, codes
}

// Python's JSON decoder distinguishes its named non-finite constants from
// invalid JSON. Only consider tokens where a JSON value could start.
func nonFiniteJSON(raw []byte) bool {
	inside, escape := false, false
	for i, b := range raw {
		if inside {
			if escape {
				escape = false
			} else if b == '\\' {
				escape = true
			} else if b == '"' {
				inside = false
			}
			continue
		}
		if b == '"' {
			inside = true
			continue
		}
		if (b == 'N' && bytes.HasPrefix(raw[i:], []byte("NaN"))) || (b == 'I' && bytes.HasPrefix(raw[i:], []byte("Infinity"))) || (b == '-' && bytes.HasPrefix(raw[i:], []byte("-Infinity"))) {
			before := bytes.TrimSpace(raw[:i])
			if len(before) == 0 || bytes.ContainsRune([]byte("[:,"), rune(before[len(before)-1])) {
				return true
			}
		}
	}
	return false
}
