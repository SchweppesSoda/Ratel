package magpiecompanion

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var derived = []string{"log-v1.bin", "requests-v1.bin", "page-v1.json", "heat-v1.json"}
var dayName = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}$")
var routeName = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}\\.jsonl(\\.gz)?$")
var hexKey = regexp.MustCompile("^[0-9a-f]{64}$")
var shardName = regexp.MustCompile("^[0-9a-f]{64}\\.(gob|rev)$")

type selection struct {
	config, cache               string
	records                     []Record
	keys                        map[Key]Record
	unbound                     map[Key]bool
	ids, source, shards, routes map[string]bool
	codexShards                 map[string]bool
	counts                      map[string]int
	fs                          inspection
	changes                     map[string][]byte
}

func backend(agent string) string {
	switch agent {
	case "pi", "cindy":
		return "pi"
	case "claude", "codex":
		return agent
	case "agy":
		return "antigravity"
	}
	return ""
}

func local(s string) (string, error) {
	if hostfs.Local(s) == "" {
		return "", fail("absolute_local_path_required")
	}
	p := filepath.Clean(s)
	if nativePath(s) == "" {
		return "", fail("path_alias")
	}
	v := hostfs.NewProbe().Inspect(p, "magpie", "")
	if v.Status != "present" && v.Status != "missing" {
		return "", invalidFile
	}
	return p, nil
}

func (s *selection) configure(paths []string) error {
	if s.config == "" || s.cache == "" {
		return fail("both_roots_required")
	}
	for _, p := range []string{s.config, s.cache} {
		if _, e := local(p); e != nil {
			return e
		}
		if hostfs.NewProbe().Inspect(p, "magpie", "dir").Status != "present" {
			return invalidFile
		}
	}
	if nativePath(s.config) == nativePath(s.cache) {
		return fail("shared_profile_root")
	}
	if len(s.records) == 0 {
		return fail("record_binding_required")
	}
	seen := map[[3]string]bool{}
	for _, r := range s.records {
		switch r.Engine {
		case "pi", "claude", "codex", "antigravity":
		default:
			return fail("engine_unqualified")
		}
		if _, e := local(r.Root); e != nil {
			return e
		}
		if _, e := text(r.ID); e != nil {
			return e
		}
		n := [3]string{r.Engine, nativePath(r.Root), r.ID}
		if seen[n] {
			return fail("duplicate_native_binding")
		}
		seen[n] = true
		s.ids[r.ID] = true
		s.unbound[Key{r.Engine, r.ID}] = true
		if r.Engine == "pi" {
			s.unbound[Key{"cindy", r.ID}] = true
		}
		for _, k := range r.GatewayKeys {
			if _, e := text(k.Agent); e != nil {
				return e
			}
			if _, e := text(k.ID); e != nil {
				return e
			}
			if _, dup := s.keys[k]; dup {
				return fail("gateway_identity_shared")
			}
			s.keys[k] = r
		}
	}
	for k := range s.keys {
		delete(s.unbound, k)
	}
	for _, p := range paths {
		bound := false
		for _, r := range s.records {
			if within(p, r.Root) {
				bound = true
				if r.Engine == "codex" {
					s.codexShards[sum([]byte(p))] = true
				}
				break
			}
		}
		if !bound {
			return fail("native_source_path_unproven")
		}
		if _, e := local(p); e != nil {
			return e
		}
		s.source[nativePath(p)] = true
		s.shards[sum([]byte(p))] = true
	}
	return nil
}

// Counts returns the number of selected records in each qualified Magpie store.
// All selected content and each observed namespace are rechecked before return.
func Counts(config, cache string, records []Record, paths []string) (map[string]int, error) {
	s := selection{config: config, cache: cache, records: records}
	return s.scan(paths)
}

func (s *selection) scan(paths []string) (map[string]int, error) {
	config, cache := s.config, s.cache
	s.keys, s.unbound = map[Key]Record{}, map[Key]bool{}
	s.ids, s.source, s.shards, s.routes = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	s.counts = map[string]int{}
	s.codexShards = map[string]bool{}
	s.fs = inspection{map[string]revision{}}
	if e := s.configure(paths); e != nil {
		return nil, e
	}
	// A portable cache may be a child of its config root.
	names, e := s.fs.names(config)
	if e != nil {
		return nil, e
	}
	for _, n := range names {
		if strings.HasPrefix(n, "usage.jsonl.") || strings.HasPrefix(n, "gateway-sessions-hidden.json.") {
			return nil, fail("history_sidecar_unqualified")
		}
	}
	caches, e := s.fs.names(cache)
	if e != nil {
		return nil, e
	}
	for _, n := range caches {
		if strings.HasPrefix(n, "sessions.json.") {
			return nil, fail("derived_cache_version_unqualified")
		}
		for _, p := range []string{"log-v", "requests-v", "page-v", "heat-v"} {
			if strings.HasPrefix(n, p) && !oneOf(n, derived) {
				return nil, fail("derived_cache_version_unqualified")
			}
		}
	}
	for _, n := range []string{"settings.json", "applied.json", "gateway.json"} {
		if _, _, e = s.fs.file(filepath.Join(config, n), false); e != nil {
			return nil, e
		}
	}
	for _, part := range []func() error{s.summary, s.usage, s.routing, s.hidden, s.conversations, s.trash} {
		if e = part(); e != nil {
			return nil, e
		}
	}
	for _, n := range caches {
		if strings.HasPrefix(n, "calls-v") && n != "calls-v15" {
			return nil, fail("call_cache_version_unqualified")
		}
	}
	root := filepath.Join(cache, "calls-v15")
	names, e = s.fs.names(root)
	if e != nil {
		return nil, e
	}
	for _, n := range names {
		if !shardName.MatchString(n) {
			return nil, fail("call_cache_layout_unqualified")
		}
		if s.shards[strings.SplitN(n, ".", 2)[0]] {
			if e = s.removeTree(filepath.Join(root, n)); e != nil {
				return nil, e
			}
			s.counts["call_shards"]++
		}
	}
	if err := s.codexWindows(); err != nil {
		return nil, err
	}
	for _, n := range derived {
		p := filepath.Join(cache, n)
		_, found, e := s.fs.file(p, false)
		if e != nil {
			return nil, e
		}
		if found {
			if e = s.removeTree(p); e != nil {
				return nil, e
			}
			s.counts["derived_indexes"]++
		}
	}
	if s.changes == nil {
		if e = s.fs.check(); e != nil {
			return nil, e
		}
	}
	return s.counts, nil
}

// Current Windows builds keep a second per-rollout cache beside calls-v15.
// Only a bound Codex path can own one of these MW1 shards.
func (s *selection) codexWindows() error {
	root := filepath.Join(s.cache, "codex-windows")
	names, err := s.fs.names(root)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !shardName.MatchString(name) || !strings.HasSuffix(name, ".gob") {
			return fail("codex_windows_layout_unqualified")
		}
		if !s.codexShards[strings.TrimSuffix(name, ".gob")] {
			continue
		}
		path := filepath.Join(root, name)
		b, ok, err := s.fs.file(path, true)
		if err != nil {
			return err
		}
		if !ok || !bytes.HasPrefix(b, []byte("\x00MW1")) {
			return fail("codex_windows_format_unqualified")
		}
		if err = s.removeTree(path); err != nil {
			return err
		}
		s.counts["codex_windows"]++
	}
	return nil
}

func (s *selection) removeTree(path string) error {
	if err := s.fs.tree(path); err != nil {
		return err
	}
	if s.changes != nil {
		s.changes[path] = nil
	}
	return nil
}

func oneOf(s string, list []string) bool {
	for _, v := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (s *selection) summary() error {
	data, ok, e := s.fs.file(filepath.Join(s.cache, "sessions.json"), true)
	if e != nil || !ok {
		return e
	}
	index, e := ReadSummary(data)
	if e != nil {
		return e
	}
	files := index.Files
	for p, value := range files {
		row := asMap(value)
		if row == nil {
			return fail("summary_cache_row_invalid")
		}
		selected := false
		for _, r := range s.records {
			if asString(row["id"]) != r.ID || backend(asString(row["agent"])) != r.Engine {
				continue
			}
			if nativePath(p) == "" {
				return fail("absolute_local_path_required")
			}
			if !within(p, r.Root) {
				return fail("native_identity_ambiguous_across_homes")
			}
			if !s.source[nativePath(p)] {
				return fail("native_source_path_unproven")
			}
			if _, e := local(p); e != nil {
				return e
			}
			selected = true
			if r.Engine == "codex" {
				s.codexShards[sum([]byte(p))] = true
			}
		}
		if selected {
			s.shards[sum([]byte(p))] = true
			s.counts["summary"]++
			delete(files, p)
		} else if s.source[nativePath(p)] {
			return fail("native_source_conflict")
		}
	}
	if s.changes != nil && s.counts["summary"] > 0 {
		s.changes[filepath.Join(s.cache, "sessions.json")], e = index.encode()
		return e
	}
	return nil
}

func (s *selection) usage() error {
	data, ok, e := s.fs.file(filepath.Join(s.config, "usage.jsonl"), true)
	if e != nil || !ok {
		return e
	}
	retained := map[string]bool{}
	e = lines(data, false, func(row obj) error {
		k, e := rowKey(row, "session")
		if e != nil {
			return e
		}
		where := retained
		if r, selected := s.keys[k]; selected {
			native, isString := row["native_session"].(string)
			if row["native_session"] != nil && !isString || native != "" && native != r.ID || native != r.ID && (k.ID != r.ID || backend(k.Agent) != r.Engine) {
				return fail("gateway_native_mapping_unproven")
			}
			if truth(row["archive"]) {
				return fail("request_archive_scope_unqualified")
			}
			s.counts["usage"]++
			where = s.routes
		} else if s.ids[asString(row["native_session"])] || s.ids[k.ID] {
			return fail("gateway_identity_unmapped")
		}
		if truth(row["route_id"]) {
			route, e := text(row["route_id"])
			if e != nil {
				return e
			}
			where[route] = true
		}
		return nil
	})
	if e != nil {
		return e
	}
	for r := range s.routes {
		if retained[r] {
			return fail("route_identity_shared")
		}
	}
	if s.changes != nil && s.counts["usage"] > 0 {
		return s.filterHistory(filepath.Join(s.config, "usage.jsonl"), data, false, "session")
	}
	return nil
}

func (s *selection) routing() error {
	root := filepath.Join(s.config, "routing")
	names, e := s.fs.names(root)
	if e != nil {
		return e
	}
	for _, n := range names {
		if !routeName.MatchString(n) {
			return fail("routing_layout_unqualified")
		}
		data, ok, e := s.fs.file(filepath.Join(root, n), true)
		if e != nil {
			return e
		}
		if !ok {
			return fail("store_changed")
		}
		format := "routing"
		compressed := strings.HasSuffix(n, ".gz")
		if compressed {
			format = "routing_gzip"
		}
		before := s.counts[format]
		e = lines(data, compressed, func(row obj) error {
			k, e := rowKey(row, "conv")
			if e != nil {
				return e
			}
			if s.unbound[k] {
				return fail("gateway_identity_unmapped")
			}
			_, hit := s.keys[k]
			if hit || s.routes[asString(row["id"])] {
				if truth(row["conv"]) && !hit {
					return fail("route_identity_conflict")
				}
				s.counts[format]++
			}
			return nil
		})
		if e != nil {
			return e
		}
		if s.changes != nil && s.counts[format] > before {
			if e = s.filterHistory(filepath.Join(root, n), data, compressed, "conv"); e != nil {
				return e
			}
		}
	}
	return nil
}

func (s *selection) hidden() error {
	data, ok, e := s.fs.file(filepath.Join(s.config, "gateway-sessions-hidden.json"), true)
	if e != nil || !ok {
		return e
	}
	v, e := decode(data)
	if e != nil {
		return e
	}
	list, ok := v.([]any)
	if !ok {
		return fail("hidden_schema_unqualified")
	}
	for _, item := range list {
		r := asMap(item)
		if len(r) != 3 || !hasOnly(r, "agent", "id", "last") {
			return fail("hidden_schema_unqualified")
		}
	}
	kept := list[:0]
	for _, item := range list {
		r := asMap(item)
		k := Key{asString(r["agent"]), asString(r["id"])}
		if s.unbound[k] {
			return fail("gateway_identity_unmapped")
		}
		if _, hit := s.keys[k]; hit {
			s.counts["hidden"]++
		} else {
			kept = append(kept, item)
		}
	}
	if s.changes != nil && s.counts["hidden"] > 0 {
		s.changes[filepath.Join(s.config, "gateway-sessions-hidden.json")], e = json.Marshal(kept)
		return e
	}
	return nil
}
