// Package magpiecompanion qualifies explicitly bound, local Magpie records.
// The returned counts are a read-only projection of the frozen native formats.
package magpiecompanion

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const maxRewrite = 16 << 20
const maxBytes = 512 << 20
const maxEntries = 20000

type Key struct {
	Agent string
	ID    string
}
type Record struct {
	Engine, Root, ID string
	GatewayKeys      []Key
}
type obj = map[string]any

func fail(c string) error { return errors.New("magpie_" + c) }

var invalidFile = errors.New("client_file_evidence_changed")

func asString(v any) string { x, _ := v.(string); return x }
func asMap(v any) obj       { x, _ := v.(obj); return x }
func text(v any) (string, error) {
	s, ok := v.(string)
	if !ok || s == "" || utf8.RuneCountInString(s) > 4096 || strings.IndexFunc(s, func(c rune) bool { return c < 32 }) >= 0 {
		return "", fail("identity_invalid")
	}
	return s, nil
}
func truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) != 0
	case obj:
		return len(x) != 0
	case json.Number:
		n, e := strconv.ParseFloat(string(x), 64)
		return e != nil || n != 0
	}
	return true
}
func plainName(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\:") || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.IndexFunc(s, func(c rune) bool { return c < 32 }) >= 0 {
		return false
	}
	part := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	switch part {
	case "CON", "NUL", "AUX", "PRN":
		return false
	}
	if len(part) == 4 && (strings.HasPrefix(part, "COM") || strings.HasPrefix(part, "LPT")) && part[3] >= '1' && part[3] <= '9' {
		return false
	}
	return true
}
func nativePath(s string) string {
	if hostfs.Local(s) == "" {
		return ""
	}
	return legacy.PathSpelling(filepath.Clean(s))
}
func within(s, root string) bool {
	p, r := nativePath(s), nativePath(root)
	if p == "" || r == "" {
		return false
	}
	rel, e := filepath.Rel(r, p)
	return e == nil && (rel == "." || filepath.IsLocal(rel))
}

type revision struct {
	present, dir bool
	device       uint64
	file         string
	mode         uint32
	size, mtime  int64
	digest       string
	entries      []string
}
type inspection struct{ known map[string]revision }

func (i *inspection) keep(path string, r revision) error {
	if last, exists := i.known[path]; exists && !reflect.DeepEqual(last, r) {
		return fail("store_changed")
	}
	i.known[path] = r
	return nil
}
func read(path, kind string, want bool, limit int64) (revision, []byte, error) {
	if hostfs.Local(path) == "" {
		return revision{}, nil, invalidFile
	}
	found := hostfs.NewProbe().Inspect(path, "magpie", kind)
	if found.Status == "missing" {
		return revision{}, nil, nil
	}
	if found.Status != "present" || found.Info == nil {
		return revision{}, nil, invalidFile
	}
	start := found.Info
	if !start.IsDir() && !start.Mode().IsRegular() {
		return revision{}, nil, invalidFile
	}
	id, ok := hostfs.Identity(path, start)
	if !ok || !start.IsDir() && id.Links != 1 {
		return revision{}, nil, invalidFile
	}
	r := revision{present: true, dir: start.IsDir(), device: id.Device, file: id.File, mode: uint32(start.Mode()), size: start.Size(), mtime: start.ModTime().UnixNano()}
	if r.dir {
		p := hostfs.NewProbe()
		children := p.Children(path, "magpie", maxEntries)
		if len(p.Issues) != 0 {
			for _, issue := range p.Issues {
				if strings.Contains(issue.Code, "budget") {
					return r, nil, fail("entry_budget_exceeded")
				}
			}
			return r, nil, invalidFile
		}
		r.entries = make([]string, 0, len(children))
		for _, child := range children {
			n := filepath.Base(child)
			if !plainName(n) {
				return r, nil, invalidFile
			}
			r.entries = append(r.entries, n)
		}
		sort.Strings(r.entries)
	} else {
		if start.Size() > limit {
			return r, nil, invalidFile
		}
		h := sha256.New()
		var data bytes.Buffer
		var w io.Writer = h
		if want {
			w = io.MultiWriter(h, &data)
		}
		if e := hostfs.CopyVerified(path, start, limit, w); e != nil {
			return r, nil, invalidFile
		}
		r.digest = hex.EncodeToString(h.Sum(nil))
		if want {
			end := hostfs.NewProbe().Inspect(path, "magpie", kind)
			if end.Info == nil || !os.SameFile(end.Info, start) || end.Info.Size() != r.size || end.Info.ModTime().UnixNano() != r.mtime {
				return r, nil, fail("store_changed")
			}
			return r, data.Bytes(), nil
		}
	}
	end := hostfs.NewProbe().Inspect(path, "magpie", kind)
	if end.Info == nil || !os.SameFile(start, end.Info) || end.Info.ModTime().UnixNano() != r.mtime || end.Info.Size() != r.size {
		return r, nil, fail("store_changed")
	}
	return r, nil, nil
}
func (i *inspection) file(p string, body bool) ([]byte, bool, error) {
	r, b, e := read(p, "file", body, maxRewrite)
	if e == nil {
		e = i.keep(p, r)
	}
	return b, r.present, e
}
func (i *inspection) names(p string) ([]string, error) {
	r, _, e := read(p, "dir", false, 0)
	if e == nil {
		e = i.keep(p, r)
	}
	return r.entries, e
}
func (i *inspection) check() error {
	for p, r := range i.known {
		typ := "file"
		if r.dir {
			typ = "dir"
		}
		if !r.present {
			typ = ""
		}
		current, _, e := read(p, typ, false, maxBytes)
		if e != nil || !reflect.DeepEqual(current, r) {
			return fail("store_changed")
		}
	}
	return nil
}
func (i *inspection) tree(path string) error {
	count := 0
	var used int64
	var visit func(string, int) error
	visit = func(path string, depth int) error {
		if depth > 128 || count >= maxEntries {
			return invalidFile
		}
		count++
		r, _, e := read(path, "", false, maxBytes-used)
		if e != nil || !r.present {
			return invalidFile
		}
		if e = i.keep(path, r); e != nil {
			return e
		}
		if !r.dir {
			used += r.size
			return nil
		}
		for _, c := range r.entries {
			if e = visit(filepath.Join(path, c), depth+1); e != nil {
				return e
			}
		}
		return nil
	}
	return visit(path, 0)
}
func decode(raw []byte) (any, error) {
	v, e := hostfs.DecodeJSON(raw)
	if e != nil {
		if strings.Contains(strings.ToLower(e.Error()), "duplicate") {
			return nil, fail("duplicate_json_key")
		}
		return nil, fail("json_invalid")
	}
	var valid func(any) bool
	valid = func(v any) bool {
		switch a := v.(type) {
		case json.Number:
			if strings.ContainsAny(string(a), ".eE") {
				_, e := strconv.ParseFloat(string(a), 64)
				return e == nil
			}
		case obj:
			for _, x := range a {
				if !valid(x) {
					return false
				}
			}
		case []any:
			for _, x := range a {
				if !valid(x) {
					return false
				}
			}
		}
		return true
	}
	if !valid(v) {
		return nil, fail("json_number_invalid")
	}
	return v, nil
}
func lines(raw []byte, compressed bool, consume func(obj) error) error {
	if compressed {
		z, e := gzip.NewReader(bytes.NewReader(raw))
		if e != nil {
			return fail("routing_gzip_invalid")
		}
		v, e := io.ReadAll(io.LimitReader(z, maxRewrite+1))
		ce := z.Close()
		if e != nil || ce != nil {
			return fail("routing_gzip_invalid")
		}
		raw = v
	}
	if len(raw) > maxRewrite {
		return fail("record_budget_exceeded")
	}
	for len(raw) > 0 {
		n := bytes.IndexAny(raw, "\r\n")
		line := raw
		if n < 0 {
			raw = nil
		} else {
			line = raw[:n]
			raw = raw[n+1:]
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		v, e := decode(line)
		if e != nil {
			return e
		}
		row := asMap(v)
		if row == nil {
			return fail("record_shape_invalid")
		}
		if e = consume(row); e != nil {
			return e
		}
	}
	return nil
}
func agent(v any) (string, error) {
	if s, ok := v.(string); ok && s == "" {
		return "other", nil
	}
	s, e := text(v)
	if e != nil {
		return "", e
	}
	s = strings.TrimFunc(s, unicode.IsSpace)
	s = strings.SplitN(strings.SplitN(s, "/", 2)[0], " ", 2)[0]
	switch strings.ToLower(s) {
	case "claude", "claude-code", "claude-cli":
		return "claude", nil
	case "codex", "codex_cli_rs", "codex-cli":
		return "codex", nil
	case "pi", "pi-coding-agent":
		return "pi", nil
	case "cindy":
		return "cindy", nil
	case "agy":
		return "agy", nil
	}
	return s, nil
}
func rowKey(r obj, id string) (Key, error) {
	v, exists := r["agent"]
	if !exists {
		v = "other"
	}
	name, e := agent(v)
	return Key{name, asString(r[id])}, e
}
func sum(raw []byte) string  { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func keyDigest(k Key) string { raw, _ := json.Marshal([]string{k.Agent, k.ID}); return sum(raw) }
func hasOnly(o obj, names ...string) bool {
	for k := range o {
		found := false
		for _, v := range names {
			if k == v {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
