package records

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
func piRoots(o options, home string) (string, string, error) {
	agent, e := pathFor(first(arg(o, "pi_agent_dir"), os.Getenv("PI_CODING_AGENT_DIR"), filepath.Join(home, ".pi", "agent")), home)
	if e != nil {
		return agent, "", e
	}
	if _, _, e = observe(agent, "dir"); e != nil {
		return agent, "", e
	}
	selected := first(arg(o, "pi_session_dir"), os.Getenv("PI_CODING_AGENT_SESSION_DIR"))
	if selected == "" {
		cwd, e := os.Getwd()
		if e != nil {
			return agent, "", e
		}
		for _, p := range []string{filepath.Join(cwd, ".pi", "settings.json"), filepath.Join(agent, "settings.json")} {
			info, exists, e := observe(p, "file")
			if e != nil {
				return agent, "", e
			}
			if !exists {
				continue
			}
			raw, e := hostfs.ReadMetadata(p, info, 4<<20)
			if e != nil {
				return agent, "", e
			}
			value, e := hostfs.DecodeJSON(raw)
			m, ok := value.(map[string]any)
			if e != nil || !ok {
				return agent, "", errors.New("Pi settings.json cannot be parsed")
			}
			if v := m["sessionDir"]; v != nil {
				txt, ok := v.(string)
				if !ok || strings.TrimSpace(txt) == "" {
					return agent, "", errors.New("Pi settings.json sessionDir is invalid")
				}
				selected = txt
				break
			}
		}
	}
	root, e := pathFor(first(selected, filepath.Join(agent, "sessions")), home)
	return agent, root, e
}
func piFiles(root string) ([]string, error) {
	seen := []string{}
	_, ok, e := observe(root, "dir")
	if e != nil || !ok {
		return seen, e
	}
	dirs, e := children(root)
	if e != nil {
		return nil, e
	}
	inspect := func(path string, deep bool) (bool, error) {
		info, ok, e := observe(path, "")
		if e != nil || !ok {
			return false, errors.New("Pi session layout contains a symlink or reparse point")
		}
		if info.IsDir() {
			if deep {
				return false, errors.New("Pi session layout is deeper than one project directory")
			}
			return true, nil
		}
		if strings.EqualFold(filepath.Ext(path), ".jsonl") {
			if !info.Mode().IsRegular() {
				return false, errors.New("Pi JSONL path is not a regular file")
			}
			seen = append(seen, path)
		}
		return false, nil
	}
	for _, p := range dirs {
		isDir, e := inspect(p, false)
		if e != nil {
			return nil, e
		}
		if isDir {
			names, e := children(p)
			if e != nil {
				return nil, e
			}
			for _, child := range names {
				if _, e = inspect(child, true); e != nil {
					return nil, e
				}
			}
		}
	}
	sort.Slice(seen, func(i, j int) bool { return norm(seen[i]) < norm(seen[j]) })
	return seen, nil
}
func readPi(path, agent, root, active string) (doc, error) {
	r := doc{"kind": "pi_session", "schema_version": 1, "agent_dir": norm(agent), "session_root": norm(root), "storage_kind": "standalone",
		"used_openai_codex": false, "active": active != "" && norm(active) == norm(path), "child_paths": []string{}, "cindy_references": []any{},
		"classification": "healthy", "reference_classification": "unreferenced", "blockers": []string{}, "deletable": true}
	info, id, h, e := stream(path, func(rd io.Reader) error {
		return jsonLines(rd, func(row doc, line int) error {
			if _, started := r["session_id"]; !started {
				if row["type"] != "session" {
					return errors.New("Pi JSONL first entry is not a session header")
				}
				sid := stringAt(row, "id")
				if strings.TrimSpace(sid) == "" {
					return errors.New("Pi session header has no valid id")
				}
				r["session_id"] = sid
				if v := row["version"]; v != nil {
					n, ok := v.(json.Number)
					if !ok || (n != "1" && n != "2" && n != "3") {
						return errors.New("Pi session header has an unsupported version")
					}
					r["version"] = v
				}
				for _, pair := range [][2]string{{"timestamp", "timestamp"}, {"cwd", "cwd"}, {"parentSession", "parent_session"}} {
					if v := row[pair[0]]; v != nil {
						txt, ok := v.(string)
						if !ok {
							return fmt.Errorf("Pi session header %s is invalid", pair[0])
						}
						r[pair[1]] = txt
					}
				}
				return nil
			}
			typ := stringAt(row, "type")
			if typ == "session_info" {
				if s, ok := row["name"].(string); ok {
					r["session_name"] = s
				}
			}
			var model doc
			key := "model"
			if typ == "model_change" {
				model = row
				key = "modelId"
			} else if typ == "message" {
				m, _ := row["message"].(doc)
				if m["role"] == "assistant" {
					model = m
				}
			}
			if s, ok := model["provider"].(string); ok {
				r["provider"] = s
				if strings.EqualFold(s, "openai-codex") {
					r["used_openai_codex"] = true
				}
			}
			if s, ok := model[key].(string); ok {
				r["model"] = s
			}
			return nil
		})
	})
	if e != nil {
		if strings.HasPrefix(e.Error(), "invalid JSON at line ") {
			return nil, errors.New("Pi JSONL has " + e.Error())
		}
		return nil, e
	}
	if _, ok := r["session_id"]; !ok {
		return nil, errors.New("Pi JSONL file is empty")
	}
	r["action_id"] = "pi-session:v1:" + hashJSON(doc{"agent_dir": norm(agent), "session_root": norm(root), "path": norm(path), "session_id": r["session_id"], "storage_kind": "standalone", "cindy_profile_root": nil})
	mode, ctime, attrs := unixMeta(info)
	r["file"] = doc{"path": norm(path), "st_dev": id.Device, "st_ino": json.Number(id.File), "st_size": info.Size(), "st_mode": mode, "st_mtime_ns": info.ModTime().UnixNano(), "st_ctime_ns": ctime, "st_file_attributes": attrs, "sha256": h}
	// The public client projection retains lexical spelling. The legacy
	// approval payload uses normcase on Windows.
	return r, nil
}

func piCatalog(o options, home string) ([]doc, []doc) {
	return piProfileCatalog(o, home, "")
}

func piProfileCatalog(o options, home, profile string) ([]doc, []doc) {
	rows, fail := []doc{}, []doc{}
	agent, root, e := piRoots(o, home)
	add := func(source, msg, path string) {
		var pathValue, rootValue any
		if path != "" {
			pathValue = path
		}
		if root != "" {
			rootValue = root
		}
		fail = append(fail, doc{"agent_dir": agent, "session_root": rootValue, "source": source, "error_type": "PiInventoryError", "message": msg, "path": pathValue, "blocks_delete": true})
	}
	if e != nil {
		add("pi-paths", "Unable to resolve Pi session storage paths", "")
		return rows, fail
	}
	conflict, pe := cindyEvidenceExcept(o, home, profile)
	if pe != nil {
		add("cindy-reference", pe.Error(), conflict)
	}
	active := os.Getenv("PI_SESSION_FILE")
	if active != "" {
		if !filepath.IsAbs(active) {
			add("pi-active-session", "PI_SESSION_FILE is not an absolute path", "")
		} else if _, _, e := observe(active, "file"); e != nil {
			add("pi-active-session", "PI_SESSION_FILE is not a regular non-link file", "")
		}
	}
	paths, e := piFiles(root)
	if e != nil {
		add("pi-sessions", e.Error(), root)
	}
	goodPaths := []string{}
	childrenByParent := map[string][]string{}
	for _, p := range paths {
		r, e := readPi(p, agent, root, active)
		if e != nil {
			add("pi-session-jsonl", e.Error(), p)
			continue
		}
		rows = append(rows, r)
		goodPaths = append(goodPaths, p)
		if parent := stringAt(r, "parent_session"); parent != "" {
			if !filepath.IsAbs(parent) {
				parent = filepath.Join(filepath.Dir(p), parent)
			}
			key := norm(parent)
			childrenByParent[key] = append(childrenByParent[key], p)
		}
	}
	for i, r := range rows {
		blockers := []string{}
		for _, f := range fail {
			blockers = append(blockers, stringAt(f, "source")+": "+stringAt(f, "message"))
		}
		if r["active"] == true {
			blockers = append(blockers, "PI_SESSION_FILE identifies this as the current active session")
		}
		sort.Strings(blockers)
		r["blockers"] = uniqueSorted(blockers)
		r["deletable"] = len(blockers) == 0
		if pe != nil {
			r["reference_classification"] = "inventory_incomplete"
		}
		if v := childrenByParent[norm(goodPaths[i])]; v != nil {
			r["child_paths"] = v
		}
		// Internal lexical values are removed before the legacy JSON facade.
		r["_file"] = goodPaths[i]
		r["_files"] = []string{goodPaths[i]}
		r["_root"] = root
	}
	sort.SliceStable(fail, func(i, j int) bool {
		return stringAt(fail[i], "source")+"|"+norm(stringAt(fail[i], "path")) < stringAt(fail[j], "source")+"|"+norm(stringAt(fail[j], "path"))
	})
	return rows, fail
}
func uniqueSorted(values []string) []string {
	out := []string{}
	for _, v := range values {
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}

// CindyPiHandles is restricted to Cindy's embedded provider layout. Other
// independently discovered profiles still require their own reference scan.
func CindyPiHandles(profile string) ([]doc, error) {
	home, err := os.UserHomeDir()
	if err != nil || hostfs.Local(profile) == "" {
		return nil, errors.New("unqualified Cindy Pi profile")
	}
	agent := filepath.Join(profile, "pi-agent-home")
	root := filepath.Join(agent, "sessions")
	rows, fail := piProfileCatalog(options{"pi_agent_dir": {agent}, "pi_session_dir": {root}}, home, profile)
	if len(fail) != 0 {
		return nil, errors.New("incomplete Cindy Pi inventory")
	}
	seen := map[string]bool{}
	out := []doc{}
	for _, r := range rows {
		id := stringAt(r, "session_id")
		if !uuidPattern.MatchString(id) || seen[strings.ToLower(id)] || r["_root"] != root {
			return nil, errors.New("ambiguous Cindy Pi header")
		}
		seen[strings.ToLower(id)] = true
		out = append(out, doc{"record_id": id, "path": r["_file"], "cwd": r["cwd"], "active": r["active"]})
	}
	return out, nil
}
