package native

import (
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/herdr"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var sessionName = regexp.MustCompile("^[A-Za-z0-9._-]{1,64}$")
var recoveryName = regexp.MustCompile("^session-([0-9]{39})-[0-9]+-[0-9]+[.](json|pending)$")

func validSession(s string) bool {
	return s != "." && s != ".." && s != "default" && sessionName.MatchString(s)
}

type herdrFile struct{ path, session, role string }

func herdrFiles(root string) ([]herdrFile, error) {
	_, e := localDir(root)
	if e != nil {
		return nil, e
	}
	sessions := map[string]string{"default": root}
	sdir := filepath.Join(root, "sessions")
	if _, e := observed(sdir, "dir"); e == nil {
		n, e := names(sdir, 4096)
		if e != nil {
			return nil, e
		}
		for _, path := range n {
			name := filepath.Base(path)
			if !validSession(name) {
				return nil, errors.New("herdr_session_directory_unverified")
			}
			if _, e = localDir(path); e != nil {
				return nil, e
			}
			sessions[name] = path
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	sources := []herdrFile{}
	for _, s := range keys(sessions) {
		for _, n := range []string{"session.json", "session.json.tmp", "session-history.json", "session-history.json.tmp"} {
			path := filepath.Join(sessions[s], n)
			_, _, e := identity(path)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return nil, e
			}
			role := "snapshot"
			if strings.HasPrefix(n, "session-history") {
				role = "history"
			}
			sources = append(sources, herdrFile{path, s, role})
		}
		for _, folder := range []string{"session-snapshots", "session-backups"} {
			path := filepath.Join(sessions[s], folder)
			if _, e := observed(path, "dir"); errors.Is(e, os.ErrNotExist) {
				continue
			} else if e != nil {
				return nil, e
			}
			n, e := names(path, 4096)
			if e != nil {
				return nil, e
			}
			for _, p := range n {
				m := recoveryName.FindStringSubmatch(filepath.Base(p))
				if len(m) != 3 {
					return nil, errors.New("herdr_recovery_name_unverified")
				}
				v, ok := new(big.Int).SetString(m[1], 10)
				if !ok || v.BitLen() > 128 {
					return nil, errors.New("herdr_recovery_name_unverified")
				}
				if _, _, e = identity(p); e != nil {
					return nil, e
				}
				sources = append(sources, herdrFile{p, s, "snapshot"})
			}
		}
		if len(sources) > 4096 {
			return nil, errors.New("herdr_source_budget_exceeded")
		}
	}
	return sources, nil
}

type herdrShape [][]map[uint64]bool

func paneID(s string) (uint64, bool) {
	v, e := strconv.ParseUint(s, 10, 32)
	return v, e == nil && s != "" && !strings.ContainsAny(s, "+-")
}
func shape(docmap doc) (herdrShape, error) {
	ws, ok := docmap["workspaces"].([]any)
	if !ok {
		return nil, unproven
	}
	result := herdrShape{}
	for _, w := range ws {
		m, _ := w.(doc)
		tabs, ok := m["tabs"].([]any)
		if !ok {
			return nil, unproven
		}
		r := []map[uint64]bool{}
		for _, tab := range tabs {
			v, _ := tab.(doc)
			panes, ok := v["panes"].(doc)
			if !ok {
				return nil, unproven
			}
			allowed := map[uint64]bool{}
			for k := range panes {
				n, ok := paneID(k)
				if !ok || allowed[n] {
					return nil, unproven
				}
				allowed[n] = true
			}
			r = append(r, allowed)
		}
		result = append(result, r)
	}
	return result, nil
}
func historyMatches(history doc, layout herdrShape) bool {
	if history["version"] != json.Number("3") {
		return false
	}
	ws, ok := history["workspaces"].([]any)
	if !ok || len(ws) != len(layout) {
		return false
	}
	for i, w := range ws {
		m, _ := w.(doc)
		tabs, ok := m["tabs"].([]any)
		if !ok || len(tabs) != len(layout[i]) {
			return false
		}
		for j, tab := range tabs {
			m, _ := tab.(doc)
			panes, ok := m["panes"].(doc)
			if !ok {
				return false
			}
			seen := map[uint64]bool{}
			for key, value := range panes {
				n, valid := paneID(key)
				if !valid || !layout[i][j][n] || seen[n] {
					return false
				}
				seen[n] = true
				fields, ok := value.(doc)
				_, ansi := fields["ansi"].(string)
				ln, number := fields["lines"].(json.Number)
				if !ok || !ansi || !number {
					return false
				}
				if _, e := strconv.ParseUint(string(ln), 10, 64); e != nil {
					return false
				}
			}
		}
	}
	return true
}

// AuditHerdrHistory checks file membership, Rust layout hashes and all history
// slots, including terminal history retained by same-session recovery files.
// Its result exposes counts only.
func AuditHerdrHistory(root string) (int, int, error) {
	files, e := herdrFiles(root)
	if e != nil {
		return 0, 0, e
	}
	byVersion := map[[2]string]herdrShape{}
	digests := map[string]string{}
	type historyItem struct {
		session string
		doc     doc
	}
	var histories []historyItem
	var bytes int64
	layouts := 0
	for _, f := range files {
		raw, e := body(f.path, min(16<<20, 128<<20-bytes))
		if e != nil {
			return 0, 0, e
		}
		bytes += int64(len(raw))
		digests[f.path] = sha(raw)
		value, e := hostfs.DecodeJSON(raw)
		if e != nil {
			return 0, 0, errors.New("herdr_json_invalid")
		}
		v, ok := value.(doc)
		if !ok {
			return 0, 0, unproven
		}
		if f.role == "history" {
			histories = append(histories, historyItem{f.session, v})
			continue
		}
		fp, e := herdr.Fingerprint(raw)
		if e != nil {
			return 0, 0, e
		}
		layout, e := shape(v)
		if e != nil {
			return 0, 0, e
		}
		key := [2]string{f.session, fp}
		if prev, ok := byVersion[key]; ok && !same(prev, layout) {
			return 0, 0, errors.New("herdr_history_provenance_ambiguous")
		}
		byVersion[key] = layout
		layouts++
	}
	for _, h := range histories {
		expected, ok := byVersion[[2]string{h.session, str(h.doc["layout_fingerprint"])}]
		if !ok || !historyMatches(h.doc, expected) {
			return 0, 0, errors.New("herdr_history_provenance_unverified")
		}
	}
	again, e := herdrFiles(root)
	if e != nil || !same(files, again) {
		return 0, 0, changed
	}
	for _, f := range files {
		raw, e := body(f.path, 16<<20)
		if e != nil || sha(raw) != digests[f.path] {
			return 0, 0, changed
		}
	}
	return layouts, len(histories), nil
}
func parseHerdrManifest(raw []byte) (doc, error) {
	obj, e := hostfs.DecodeJSON(raw)
	m, ok := obj.(doc)
	if e != nil || !ok || len(m) != 4 || m["schema_version"] != "larj.herdr-bindings.v1" {
		return nil, errors.New("herdr_binding_manifest_invalid")
	}
	runtimes, r := m["runtime_binaries"].([]any)
	stores, s := m["native_stores"].([]any)
	if !r || !s || len(runtimes) == 0 || len(stores) == 0 {
		return nil, errors.New("herdr_binding_manifest_invalid")
	}
	seen := map[string]bool{}
	for _, v := range runtimes {
		k := hostfs.Local(str(v))
		if k == "" || seen[k] {
			return nil, errors.New("herdr_binding_runtime_duplicate_or_unverified")
		}
		seen[k] = true
	}
	seen = map[string]bool{}
	for _, v := range stores {
		i, ok := v.(doc)
		engine, session := str(i["engine"]), str(i["session"])
		if !ok || (engine != "codex" && engine != "claude" && engine != "pi") || (session != "default" && !validSession(session)) || hostfs.Local(str(i["root"])) == "" {
			return nil, errors.New("herdr_binding_store_invalid")
		}
		for k, v := range i {
			switch k {
			case "agent_dir", "codex_binary":
				if hostfs.Local(str(v)) == "" {
					return nil, errors.New("herdr_binding_store_invalid")
				}
			case "session", "engine", "root":
			default:
				return nil, errors.New("herdr_binding_store_invalid")
			}
		}
		key := session + "\x00" + engine
		if seen[key] || (engine == "pi" && str(i["agent_dir"]) == "") {
			return nil, errors.New("herdr_binding_store_invalid")
		}
		seen[key] = true
	}
	return m, nil
}

func herdrAdmission(path string) (any, int) {
	denied := func(msg string) (any, int) {
		return doc{"command": "delete", "verb": "plan", "client": "herdr", "goal_status": "blocked", "goal_satisfied": false, "mutation_started": false, "error": msg}, 1
	}
	raw, e := body(path, 1<<20)
	if e != nil {
		return denied("herdr_binding_manifest_unverified")
	}
	m, e := parseHerdrManifest(raw)
	if e != nil {
		return denied(e.Error())
	}
	_, _, e = AuditHerdrHistory(str(m["profile_root"]))
	if e != nil {
		return denied(e.Error())
	}
	return denied("herdr_native_writer_unavailable")
}
