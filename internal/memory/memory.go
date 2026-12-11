// Package memory inspects and exports explicitly selected Cindy project shards.
package memory

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/pytext"
)

type issue string

func (e issue) Error() string { return string(e) }

var filenamePattern = regexp.MustCompile(`^(user|feedback|project|reference)_[a-z0-9_-]+\.md$`)
var ticks = regexp.MustCompile("`+")

type revision struct {
	device      uint64
	file        string
	size, mtime int64
}

func inspect(path, kind, missing, unsafe string) (os.FileInfo, revision, error) {
	v := hostfs.NewProbe().Inspect(path, kind, kind)
	if v.Status == "missing" {
		return nil, revision{}, issue(missing)
	}
	if v.Info == nil {
		return nil, revision{}, issue(unsafe)
	}
	id, ok := hostfs.Identity(path, v.Info)
	if !ok || kind == "file" && id.Links != 1 {
		return nil, revision{}, issue(unsafe)
	}
	return v.Info, revision{id.Device, id.File, v.Info.Size(), v.Info.ModTime().UnixNano()}, nil
}
func directory(path string) (revision, error) {
	_, r, e := inspect(path, "dir", "directory_missing", "unsafe_directory")
	return r, e
}
func source(path string, limit int64) ([]byte, revision, error) {
	info, r, e := inspect(path, "file", "source_missing", "unsafe_source")
	if e != nil {
		return nil, r, e
	}
	if info.Size() > limit {
		return nil, r, issue("budget_exceeded")
	}
	raw, e := hostfs.ReadMetadata(path, info, limit)
	if e != nil {
		return nil, r, issue("source_drift")
	}
	return raw, r, nil
}

type binding struct {
	root, project, store                   string
	rootID, projectID, storeID, metadataID revision
	metadata                               string
}

func folderName(path string) string {
	return strings.TrimLeft(strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(path), "-")
}
func bind(root, project string) (binding, error) {
	b := binding{root: hostfs.Local(root), project: hostfs.Local(project)}
	if b.root == "" || b.project == "" {
		return b, issue("invalid_path")
	}
	if filepath.Base(b.root) != "maker-memory" {
		return b, issue("invalid_root")
	}
	folder := folderName(b.project)
	if n := utf8.RuneCountInString(folder); n == 0 || n > 255 {
		return b, issue("invalid_path")
	}
	b.store = filepath.Join(b.root, folder)
	var e error
	if b.rootID, e = directory(b.root); e != nil {
		return b, e
	}
	if b.projectID, e = directory(b.project); e != nil {
		return b, e
	}
	// Entries outside the store may be created while the export runs.
	b.rootID.size, b.rootID.mtime, b.projectID.size, b.projectID.mtime = 0, 0, 0, 0
	if b.storeID, e = directory(b.store); e != nil {
		return b, e
	}
	raw, stamp, e := source(filepath.Join(b.store, "meta.json"), 16<<10)
	if e != nil {
		return b, e
	}
	b.metadataID, b.metadata = stamp, string(raw)
	doc, e := hostfs.DecodeJSON(raw)
	fields, _ := doc.(map[string]any)
	scope, ok := fields["absPath"].(string)
	if e != nil || !ok || bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		return b, issue("invalid_metadata")
	}
	if hostfs.Local(scope) != b.project || folderName(scope) != folder {
		return b, issue("project_mismatch")
	}
	return b, nil
}

type shard struct {
	Filename string `json:"filename"`
	Type     string `json:"type"`
	Size     int64  `json:"size_bytes"`
	Mtime    int64  `json:"mtime_ns"`
	rev      revision
}

func shardType(name string) string {
	if len(name) > 255 {
		return ""
	}
	match := filenamePattern.FindStringSubmatch(name)
	if match == nil {
		return ""
	}
	return match[1]
}
func selectShard(store, name string) (shard, error) {
	_, r, e := inspect(filepath.Join(store, name), "file", "shard_missing", "unsafe_shard")
	return shard{name, shardType(name), r.size, r.mtime, r}, e
}
func destination(root, path string) (hostfs.IdentityInfo, error) {
	id := hostfs.IdentityInfo{}
	if hostfs.Local(path) == "" {
		return id, issue("invalid_path")
	}
	dir := filepath.Dir(path)
	rev, e := directory(dir)
	if e != nil {
		return id, e
	}
	id.Device, id.File = rev.device, rev.file
	rel, e := filepath.Rel(root, dir)
	if e == nil && (rel == "." || filepath.IsLocal(rel)) {
		return id, issue("invalid_output")
	}
	parts := "/" + pytext.Casefold(filepath.ToSlash(dir)) + "/"
	name := pytext.Casefold(filepath.Base(path))
	switch name {
	case "claude.md", "claude.local.md", "agents.md", "agents.local.md", "agents.override.md", "memory.md", "skill.md":
		return id, issue("invalid_output")
	}
	if filepath.Ext(name) != ".md" || strings.Contains(parts, "/.git/") || strings.Contains(parts, "/.claude/rules/") {
		return id, issue("invalid_output")
	}
	if v := hostfs.NewProbe().Inspect(path, "output", ""); v.Status != "missing" {
		return id, issue("output_exists")
	}
	return id, nil
}
func execute(action, root, project, path string, names []string) (map[string]any, error) {
	if action == "export" {
		if len(names) == 0 || len(names) > 32 {
			return nil, issue("invalid_selection")
		}
		seen := map[string]bool{}
		for _, name := range names {
			if seen[name] || shardType(name) == "" {
				return nil, issue("invalid_selection")
			}
			seen[name] = true
		}
	}
	b, e := bind(root, project)
	if e != nil {
		return nil, e
	}
	var parent hostfs.IdentityInfo
	if action == "inspect" {
		p := hostfs.NewProbe()
		entries := p.Children(b.store, "project memory", 512)
		if len(p.Issues) > 0 {
			if p.Issues[0].Code == "directory_budget_exceeded" {
				return nil, issue("budget_exceeded")
			}
			return nil, issue("store_unreadable")
		}
		for _, entry := range entries {
			name := filepath.Base(entry)
			if shardType(name) != "" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
	} else {
		if parent, e = destination(b.root, path); e != nil {
			return nil, e
		}
	}
	rows := []shard{}
	for _, name := range names {
		row, e := selectShard(b.store, name)
		if e != nil {
			return nil, e
		}
		rows = append(rows, row)
	}
	report := map[string]any{"schema_version": "larj.cindy-memory.v1", "status": "ok", "project": b.project, "store": b.store, "shards": rows}
	var payload bytes.Buffer
	if action == "export" {
		payload.WriteString("# Cindy project memory snapshot\n\nSelected source shards for local review.\n")
		for _, row := range rows {
			raw, rev, e := source(filepath.Join(b.store, row.Filename), 64<<10)
			if e != nil {
				return nil, e
			}
			if rev != row.rev {
				return nil, issue("source_drift")
			}
			if !utf8.Valid(raw) {
				return nil, issue("invalid_utf8")
			}
			n := 3
			for _, run := range ticks.FindAll(raw, -1) {
				n = max(n, len(run)+1)
			}
			fence := strings.Repeat("`", n)
			payload.WriteString("\n## " + row.Filename + "\n\n" + fence + "text\n")
			payload.Write(raw)
			if !bytes.HasSuffix(raw, []byte("\n")) {
				payload.WriteByte('\n')
			}
			payload.WriteString(fence + "\n")
			if payload.Len() > 256<<10 {
				return nil, issue("budget_exceeded")
			}
		}
		for _, row := range rows {
			current, e := selectShard(b.store, row.Filename)
			if e != nil || current != row {
				return nil, issue("source_drift")
			}
		}
	}
	if current, e := bind(root, project); e != nil || current != b {
		return nil, issue("source_drift")
	}
	if action == "export" {
		published, e := hostfs.PublishNew(path, parent, payload.Bytes())
		switch {
		case published && e != nil:
			return nil, issue("output_unverified")
		case errors.Is(e, os.ErrExist):
			return nil, issue("output_exists")
		case e != nil:
			return nil, issue("output_unwritable")
		}
		report["status"], report["out"], report["size_bytes"] = "exported", path, payload.Len()
	}
	return report, nil
}
func Run(action, root, project, out string, names []string) (map[string]any, int) {
	report, e := execute(action, root, project, out, names)
	if e == nil {
		return report, 0
	}
	status := "blocked"
	if e == issue("output_unverified") {
		status = "unknown"
	}
	return map[string]any{"schema_version": "larj.connection-error.v1", "status": status, "code": e.Error()}, 1
}
