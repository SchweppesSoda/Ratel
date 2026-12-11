// Package herdr verifies persisted v3 layout fingerprints. Values such as cwd
// and launch_argv are hashed as inert data; they never select a native store.
package herdr

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type obj = map[string]any
type projection struct{ err error }

func (p *projection) fail(code string) {
	if p.err == nil {
		p.err = errors.New("herdr_" + code)
	}
}
func (p *projection) object(v any) obj {
	m, ok := v.(map[string]any)
	if !ok {
		p.fail("snapshot_schema_unverified")
	}
	return m
}
func (p *projection) array(v any, limit int) []any {
	a, ok := v.([]any)
	if !ok || limit > 0 && len(a) > limit {
		p.fail("snapshot_collection_invalid")
		return nil
	}
	return a
}
func (p *projection) text(v any) string {
	s, ok := v.(string)
	if !ok || utf8.RuneCountInString(s) > 16384 {
		p.fail("snapshot_text_invalid")
	}
	return s
}
func (p *projection) requiredText(v any, max int) string {
	s := p.text(v)
	if s == "" || len(s) > max || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		p.fail("snapshot_text_invalid")
	}
	return s
}
func (p *projection) integer(v any, bits int) uint64 {
	n, ok := v.(json.Number)
	if !ok {
		p.fail("snapshot_integer_invalid")
		return 0
	}
	u, e := strconv.ParseUint(string(n), 10, bits)
	if e != nil && string(n) != "-0" {
		p.fail("snapshot_integer_invalid")
	}
	return u
}
func (p *projection) float32(v any) float64 {
	n, ok := v.(json.Number)
	if !ok {
		p.fail("snapshot_float_invalid")
		return 0
	}
	f, e := strconv.ParseFloat(string(n), 64)
	if e != nil || math.IsInf(float64(float32(f)), 0) || math.IsNaN(f) {
		p.fail("snapshot_float_invalid")
		return 0
	}
	// A JSON integer -0 parses as zero in the Python candidate.
	if string(n) == "-0" {
		return 0
	}
	return float64(float32(f))
}
func (p *projection) boolean(v any) bool {
	b, ok := v.(bool)
	if !ok {
		p.fail("snapshot_schema_unverified")
	}
	return b
}
func (p *projection) strings(v any) []any {
	a := p.array(v, 0)
	out := make([]any, 0, len(a))
	for _, x := range a {
		out = append(out, p.text(x))
	}
	return out
}
func (p *projection) optionalText(v any) any {
	if v == nil {
		return nil
	}
	return p.text(v)
}
func (p *projection) optionalInt(v any, bits int) any {
	if v == nil {
		return nil
	}
	return p.integer(v, bits)
}
func (p *projection) optionalFloat(v any) any {
	if v == nil {
		return nil
	}
	return p.float32(v)
}
func field(m obj, k string, fallback any) any {
	if v, ok := m[k]; ok {
		return v
	}
	return fallback
}
func (p *projection) numbered(v any, convert func(any) any) obj {
	out := obj{}
	for k, x := range p.object(v) {
		if k == "" || strings.IndexFunc(k, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			p.fail("snapshot_map_key_invalid")
			continue
		}
		n, e := strconv.ParseUint(k, 10, 32)
		if e != nil {
			p.fail("snapshot_map_key_invalid")
			continue
		}
		key := strconv.FormatUint(n, 10)
		if _, exists := out[key]; exists {
			p.fail("snapshot_map_key_duplicate")
			continue
		}
		out[key] = convert(x)
	}
	return out
}

func (p *projection) layout(v any, depth int, panes obj, seen map[uint64]bool) obj {
	if depth > 32 {
		p.fail("snapshot_layout_invalid")
		return nil
	}
	m := p.object(v)
	if len(m) != 1 {
		p.fail("snapshot_layout_invalid")
		return nil
	}
	if v, ok := m["Pane"]; ok {
		id := p.integer(v, 32)
		if _, ok := panes[strconv.FormatUint(id, 10)]; !ok || seen[id] {
			p.fail("snapshot_layout_pane_missing")
		}
		seen[id] = true
		return obj{"Pane": id}
	}
	s := p.object(m["Split"])
	if len(s) != 4 || (s["direction"] != "Horizontal" && s["direction"] != "Vertical") {
		p.fail("snapshot_layout_invalid")
		return nil
	}
	return obj{"Split": obj{"direction": s["direction"], "ratio": p.float32(s["ratio"]), "first": p.layout(s["first"], depth+1, panes, seen), "second": p.layout(s["second"], depth+1, panes, seen)}}
}
func absoluteNativePath(path string) bool {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || strings.HasPrefix(path, "//") {
		return false
	}
	if runtime.GOOS == "windows" {
		s := strings.ReplaceAll(path, "/", `\`)
		s = strings.TrimPrefix(s, `\\?\`)
		return len(s) >= 3 && s[1:3] == `:\` && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z'))
	}
	return strings.HasPrefix(path, "/")
}
func (p *projection) pane(v any) any {
	m := p.object(v)
	out := obj{"cwd": p.requiredText(m["cwd"], 4096)}
	for _, k := range []string{"label", "agent_name", "managed_agent_kind"} {
		if m[k] != nil {
			out[k] = p.text(m[k])
		}
	}
	if m["agent_session"] != nil {
		a := p.object(m["agent_session"])
		src := p.requiredText(a["source"], 512)
		agent := p.requiredText(a["agent"], 512)
		kind := p.text(a["kind"])
		size := 4096
		if kind == "id" {
			size = 512
		}
		val := p.requiredText(a["value"], size)
		if src != "herdr:"+agent || (agent != "codex" && agent != "claude" && agent != "pi") || (kind != "id" && (kind != "path" || agent != "pi" || !absoluteNativePath(val))) {
			p.fail("snapshot_agent_session_unsupported")
		}
		out["agent_session"] = obj{"source": src, "agent": agent, "kind": kind, "value": val}
	}
	if m["agent_resume"] != nil {
		a := p.object(m["agent_resume"])
		out["agent_resume"] = obj{"source": p.text(a["source"]), "agent": p.text(a["agent"]), "argv": p.strings(a["argv"])}
	}
	if m["launch_argv"] != nil {
		out["launch_argv"] = p.strings(m["launch_argv"])
	}
	return out
}

func (p *projection) tab(v any) any {
	m := p.object(v)
	panes := p.numbered(m["panes"], p.pane)
	if len(panes) > 4096 {
		p.fail("snapshot_panes_invalid")
	}
	return obj{"layout": p.layout(m["layout"], 0, panes, map[uint64]bool{}), "panes": panes, "custom_name": p.optionalText(m["custom_name"]), "zoomed": p.boolean(m["zoomed"]), "focused": p.optionalInt(m["focused"], 32), "root_pane": p.optionalInt(m["root_pane"], 32)}
}
func (p *projection) workspace(v any) any {
	m := p.object(v)
	tabs := []any{}
	for _, t := range p.array(m["tabs"], 4096) {
		tabs = append(tabs, p.tab(t))
	}
	nums := []any{}
	for _, n := range p.array(field(m, "public_tab_numbers", []any{}), 0) {
		nums = append(nums, p.integer(n, 64))
	}
	out := obj{"id": p.optionalText(m["id"]), "custom_name": p.optionalText(m["custom_name"]), "identity_cwd": p.requiredText(m["identity_cwd"], 4096),
		"tabs": tabs, "active_tab": p.integer(field(m, "active_tab", json.Number("0")), 64), "public_tab_numbers": nums,
		"public_pane_numbers":     p.numbered(field(m, "public_pane_numbers", obj{}), func(v any) any { return p.integer(v, 64) }),
		"next_public_tab_number":  p.integer(field(m, "next_public_tab_number", json.Number("0")), 64),
		"next_public_pane_number": p.integer(field(m, "next_public_pane_number", json.Number("0")), 64)}
	if m["worktree_space"] != nil {
		a := p.object(m["worktree_space"])
		s := obj{"is_linked_worktree": p.boolean(a["is_linked_worktree"])}
		for _, k := range []string{"key", "label", "repo_root", "checkout_path"} {
			s[k] = p.text(a[k])
		}
		out["worktree_space"] = s
	}
	return out
}
func (p *projection) snapshot(v any) obj {
	m := p.object(v)
	if p.integer(m["version"], 32) != 3 {
		p.fail("snapshot_version_unsupported")
	}
	if _, ok := m["active"]; !ok {
		p.fail("snapshot_active_missing")
	}
	ws := []any{}
	for _, w := range p.array(m["workspaces"], 4096) {
		ws = append(ws, p.workspace(w))
	}
	unique := map[string]bool{}
	for _, x := range p.array(field(m, "collapsed_space_keys", []any{}), 0) {
		unique[p.text(x)] = true
	}
	keys := make([]string, 0, len(unique))
	for k := range unique {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return obj{"version": uint64(3), "workspaces": ws, "active": p.optionalInt(m["active"], 64), "selected": p.integer(m["selected"], 64), "sidebar_width": p.optionalInt(m["sidebar_width"], 16), "sidebar_section_split": p.optionalFloat(m["sidebar_section_split"]), "collapsed_space_keys": keys}
}

// Fingerprint reproduces Herdr's serde_json SHA-256 after validating the
// supported snapshot, typed defaults, pane relationships and finite f32s.
func Fingerprint(raw []byte) (string, error) {
	if len(raw) > 16<<20 || !utf8.Valid(raw) || !validEscapes(raw) {
		return "", errors.New("herdr_json_invalid")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	nodes := 0
	value, err := readValue(d, 0, &nodes)
	if err != nil {
		return "", err
	}
	if _, err := d.Token(); err != io.EOF {
		return "", errors.New("herdr_json_invalid")
	}
	p := projection{}
	normalized := p.snapshot(value)
	if p.err != nil {
		return "", p.err
	}
	var stream bytes.Buffer
	appendCanonical(&stream, normalized)
	hash := sha256.Sum256(stream.Bytes())
	return hex.EncodeToString(hash[:]), nil
}
