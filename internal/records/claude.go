package records

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var uuidPattern = regexp.MustCompile("(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var todoToken = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$")
var auxDomains = []string{"file-history", "tasks", "debug", "session-env", "todos"}

type transcript struct {
	path, project, id string
	manifest          doc
	lines             int
	bytes             int64
}

func discoverClaude(root string) ([]string, error) {
	dir := filepath.Join(root, "projects")
	if _, present, e := observe(dir, "dir"); e != nil || !present {
		return nil, e
	}
	projects, e := children(dir)
	if e != nil {
		return nil, e
	}
	var paths []string
	for _, p := range projects {
		if _, ok, e := observe(p, "dir"); e != nil || !ok {
			return nil, errors.New("Claude project entry is not an ordinary directory")
		}
		entries, e := children(p)
		if e != nil {
			return nil, e
		}
		for _, n := range entries {
			v, ok, e := observe(n, "")
			if e != nil || !ok {
				return nil, errors.New("Claude project contains a symlink or reparse point")
			}
			if v.IsDir() {
				continue
			}
			if !v.Mode().IsRegular() {
				return nil, errors.New("Claude project contains an unknown node type")
			}
			ext := filepath.Ext(n)
			if !strings.EqualFold(ext, ".jsonl") {
				continue
			}
			if !uuidPattern.MatchString(strings.TrimSuffix(filepath.Base(n), ext)) {
				return nil, errors.New("Claude session filename is not a UUID")
			}
			paths = append(paths, n)
		}
	}
	return paths, nil
}

func manifestEntry(root, path string, info os.FileInfo, id hostfs.IdentityInfo, digest string) (doc, error) {
	rel, e := filepath.Rel(root, path)
	if e != nil || !filepath.IsLocal(rel) || rel == "." {
		return nil, errors.New("Claude session path is outside its config directory")
	}
	mode, ctime, attrs := unixMeta(info)
	kind := "file"
	if info.IsDir() {
		kind = "directory"
	}
	m := doc{"path": norm(path), "relative_path": filepath.ToSlash(rel), "node_type": kind, "stat": doc{
		"dev": id.Device, "ino": json.Number(id.File), "mode": mode, "size": info.Size(), "mtime_ns": info.ModTime().UnixNano(), "ctime_ns": ctime, "file_attributes": attrs}}
	if digest != "" {
		m["sha256"] = digest
	}
	return m, nil
}
func readClaude(root, path string) (transcript, error) {
	t := transcript{path: path, project: filepath.Dir(path), id: strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))}
	info, id, digest, e := stream(path, func(r io.Reader) error {
		return jsonLines(r, func(row doc, n int) error {
			t.lines++
			embedded, ok := row["sessionId"]
			if !ok {
				embedded = row["session_id"]
			}
			if embedded != nil && embedded != t.id {
				return errors.New("Claude transcript session ID does not match its filename")
			}
			return nil
		})
	})
	if e != nil {
		if strings.HasPrefix(e.Error(), "invalid JSON at line ") {
			return t, fmt.Errorf("Claude transcript has %s", e.Error())
		}
		return t, e
	}
	if t.lines == 0 {
		return t, errors.New("Claude transcript is empty")
	}
	t.bytes = info.Size()
	t.manifest, e = manifestEntry(root, path, info, id, digest)
	return t, e
}

func auxName(domain, name, id string) (match, onlyFile bool) {
	if name == id {
		return true, false
	}
	if domain == "debug" && name == id+".txt" {
		return true, true
	}
	if domain == "todos" && strings.HasPrefix(name, id+"-agent-") && strings.HasSuffix(name, ".json") {
		token := strings.TrimSuffix(strings.TrimPrefix(name, id+"-agent-"), ".json")
		return todoToken.MatchString(token), true
	}
	return false, false
}
func claudeManifest(root, id string, parts []transcript) ([]doc, []string, error) {
	entries := []doc{}
	files := []string{}
	seen := map[string]bool{}
	add := func(path string, m doc) error {
		key := norm(path)
		if seen[key] {
			return errors.New("Claude session manifest contains a duplicate path")
		}
		seen[key] = true
		entries = append(entries, m)
		if m["node_type"] == "file" {
			files = append(files, path)
		}
		return nil
	}
	var walk func(string, bool) error
	walk = func(p string, onlyFile bool) error {
		info, exists, e := observe(p, "")
		if e != nil || !exists {
			return errors.New("Claude session manifest contains an unavailable or redirected node")
		}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return errors.New("Claude session manifest contains an unknown node type")
			}
			v, id, digest, e := stream(p, nil)
			if e != nil {
				return e
			}
			m, e := manifestEntry(root, p, v, id, digest)
			if e != nil {
				return e
			}
			return add(p, m)
		}
		if onlyFile {
			return errors.New("Claude session auxiliary file has an unknown node type")
		}
		stable, ok := hostfs.Identity(p, info)
		if !ok {
			return errors.New("Claude session directory identity unavailable")
		}
		m, e := manifestEntry(root, p, info, stable, "")
		if e != nil {
			return e
		}
		if e = add(p, m); e != nil {
			return e
		}
		names, e := children(p)
		if e != nil {
			return e
		}
		for _, name := range names {
			if e = walk(name, false); e != nil {
				return e
			}
		}
		after, ok, e := observe(p, "dir")
		if e != nil || !ok || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
			return errors.New("Claude session directory changed while it was inventoried")
		}
		return nil
	}
	for _, t := range parts {
		if e := add(t.path, t.manifest); e != nil {
			return nil, nil, e
		}
		side := filepath.Join(t.project, id)
		if _, ok, e := observe(side, ""); e != nil {
			return nil, nil, e
		} else if ok {
			if e := walk(side, false); e != nil {
				return nil, nil, e
			}
		}
	}
	for _, domain := range auxDomains {
		dir := filepath.Join(root, domain)
		before, ok, e := observe(dir, "dir")
		if e != nil {
			return nil, nil, e
		}
		if !ok {
			continue
		}
		names, e := children(dir)
		if e != nil {
			return nil, nil, e
		}
		for _, p := range names {
			if yes, onlyFile := auxName(domain, filepath.Base(p), id); yes {
				if e := walk(p, onlyFile); e != nil {
					return nil, nil, e
				}
			}
		}
		after, ok, e := observe(dir, "dir")
		if e != nil || !ok || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			return nil, nil, errors.New("Claude auxiliary root changed while it was inventoried")
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return stringAt(entries[i], "relative_path") < stringAt(entries[j], "relative_path")
	})
	sort.Slice(files, func(i, j int) bool { return norm(files[i]) < norm(files[j]) })
	return entries, files, nil
}

func claudeCatalog(o options, home string) ([]doc, []doc) {
	return claudeInventory(o, home, false)
}

// Only the joint coordinator has already qualified the participating Cindy profile.
func claudeInventory(o options, home string, joint bool) ([]doc, []doc) {
	rows, fail := []doc{}, []doc{}
	configured := first(arg(o, "claude_config_dir"), os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude"))
	root, e := pathFor(configured, home)
	add := func(source, msg, path string) {
		f := doc{"config_dir": root, "source": source, "error_type": "ClaudeInventoryError", "message": msg, "blocks_delete": true,
			"details": doc{"error_type": "ClaudeInventoryError", "reason": msg}}
		if path != "" {
			f["path"] = path
		}
		fail = append(fail, f)
	}
	if e != nil || !filepath.IsAbs(configured) && configured != "~" && !strings.HasPrefix(configured, "~/") && !strings.HasPrefix(configured, "~\\") {
		add("claude-paths", "Unable to resolve Claude config directory", "")
		return rows, fail
	}
	if _, _, e := observe(root, "dir"); e != nil {
		add("claude-paths", "Unable to resolve Claude config directory", "")
		return rows, fail
	}
	if !joint {
		if p, e := cindyEvidence(o, home); e != nil {
			add("claude-references", e.Error(), p)
		}
	}
	paths, e := discoverClaude(root)
	if e != nil {
		add("claude-projects", e.Error(), filepath.Join(root, "projects"))
	}
	parts := map[string][]transcript{}
	for _, p := range paths {
		t, e := readClaude(root, p)
		if e != nil {
			add("claude-transcript", e.Error(), p)
			continue
		}
		parts[t.id] = append(parts[t.id], t)
	}
	ids := []string{}
	for k := range parts {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, id := range ids {
		copies := parts[id]
		m, files, e := claudeManifest(root, id, copies)
		if e != nil {
			add("claude-manifest", e.Error(), "")
			continue
		}
		tpaths, projs := []string{}, []string{}
		var lines int
		var size int64
		for _, t := range copies {
			tpaths = append(tpaths, norm(t.path))
			projs = append(projs, t.project)
			lines += t.lines
			size += t.bytes
		}
		sort.Slice(projs, func(i, j int) bool { return norm(projs[i]) < norm(projs[j]) })
		rows = append(rows, doc{"kind": "claude_session", "schema_version": 1,
			"action_id": "claude-session:v1:" + hashJSON(doc{"config_dir": norm(root), "session_id": id}), "config_dir": norm(root), "session_id": id,
			"transcript_paths": tpaths, "manifest": m, "frontend_reference_snapshot": []any{}, "classification": "unreferenced", "deletable": true, "blockers": []string{},
			"config_dir_source": "argument", "project_paths": uniqueSorted(projs), "transcript_line_count": lines, "transcript_size": size,
			"_file": copies[0].path, "_files": orderedAliasFiles(copies, files, root, m), "_root": root})
	}
	sort.SliceStable(fail, func(i, j int) bool {
		return stringAt(fail[i], "source")+"|"+norm(stringAt(fail[i], "path")) < stringAt(fail[j], "source")+"|"+norm(stringAt(fail[j], "path"))
	})
	if len(fail) > 0 {
		blocks := []string{}
		for _, f := range fail {
			blocks = append(blocks, stringAt(f, "source")+": "+stringAt(f, "message"))
		}
		sort.Strings(blocks)
		for _, r := range rows {
			r["blockers"] = uniqueSorted(blocks)
			r["deletable"] = false
			r["classification"] = "inventory_incomplete"
		}
	}
	return rows, fail
}

// ClaudeBindingRows inventories a root for the Cindy reference adapter.
func ClaudeBindingRows(root string) ([]doc, error) {
	if hostfs.Local(root) == "" {
		return nil, errors.New("unqualified Claude root")
	}
	rows, fail := claudeInventory(options{"claude_config_dir": {root}}, "", true)
	if len(fail) > 0 {
		return nil, errors.New(stringAt(fail[0], "message"))
	}
	out := []doc{}
	for _, row := range rows {
		out = append(out, doc{"session_id": row["session_id"], "classification": "healthy", "transcript_paths": row["transcript_paths"], "manifest_sha256": hashJSON(row["manifest"])})
	}
	return out, nil
}
