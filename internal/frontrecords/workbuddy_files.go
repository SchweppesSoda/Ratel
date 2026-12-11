package frontrecords

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type buddyFiles struct {
	observed map[string]os.FileInfo
	entries  int
	bytes    int64
}

func newBuddyFiles() buddyFiles { return buddyFiles{observed: map[string]os.FileInfo{}} }
func (f *buddyFiles) observe(p, kind string, optional bool) (os.FileInfo, error) {
	v := hostfs.NewProbe().Inspect(p, "WorkBuddy metadata", kind)
	if v.Status == "missing" {
		if !optional {
			return nil, errors.New("workbuddy_inventory_unreadable")
		}
		if before, ok := f.observed[p]; ok && before != nil {
			return nil, errors.New("workbuddy_file_changed_during_read")
		}
		f.observed[p] = nil
		return nil, nil
	}
	if v.Info == nil {
		return nil, errors.New("workbuddy_link_or_nonordinary_path")
	}
	if before, ok := f.observed[p]; ok && (before == nil || !os.SameFile(v.Info, before) || v.Info.Size() != before.Size() || !v.Info.ModTime().Equal(before.ModTime())) {
		return nil, errors.New("workbuddy_file_changed_during_read")
	}
	if v.Info.Mode().IsRegular() {
		id, ok := hostfs.Identity(p, v.Info)
		if !ok || id.Links != 1 {
			return nil, errors.New("workbuddy_link_or_nonordinary_file")
		}
	}
	f.observed[p] = v.Info
	return v.Info, nil
}
func (f *buddyFiles) checkDB(src string) error {
	// The SQLite reader separately stabilizes content, WAL and SHM identity;
	// SHM read-marks can change independently of committed data.
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		p := src + suffix
		info, e := f.observe(p, "file", suffix != "")
		if e != nil {
			return e
		}
		if info != nil && suffix == "-shm" {
			delete(f.observed, p)
		}
	}
	return nil
}
func (f *buddyFiles) check() error {
	for _, path := range sorted(f.observed) {
		if _, e := f.observe(path, "", true); e != nil {
			return e
		}
	}
	return nil
}
func (f *buddyFiles) children(dir string, optional bool) ([]string, error) {
	info, e := f.observe(dir, "dir", optional)
	if e != nil || info == nil {
		return nil, e
	}
	probe := hostfs.NewProbe()
	list := probe.Children(dir, "WorkBuddy resources", 20000-f.entries)
	if len(probe.Issues) != 0 {
		return nil, errors.New("workbuddy_discovery_limit_exceeded")
	}
	f.entries += len(list)
	sort.Strings(list)
	return list, nil
}
func (f *buddyFiles) fingerprint(path string) (doc, error) {
	info, e := f.observe(path, "file", false)
	if e != nil {
		return nil, e
	}
	if info.Size() > 512<<20 || f.bytes+info.Size() > 1<<30 {
		return nil, errors.New("workbuddy_discovery_limit_exceeded")
	}
	hash := sha256.New()
	if e := hostfs.CopyVerified(path, info, info.Size(), hash); e != nil {
		return nil, errors.New("workbuddy_file_changed_during_read")
	}
	f.bytes += info.Size()
	id, ok := hostfs.Identity(path, info)
	if !ok || id.Links != 1 {
		return nil, errors.New("workbuddy_link_or_nonordinary_file")
	}
	return doc{"path": path, "sha256": hex.EncodeToString(hash.Sum(nil)), "size": info.Size(), "identity": []any{id.Device, json.Number(id.File)}, "mtime_ns": info.ModTime().UnixNano(), "nlink": id.Links}, nil
}
func (f *buddyFiles) raw(path string) ([]byte, error) {
	info, e := f.observe(path, "file", true)
	if e != nil || info == nil {
		return nil, e
	}
	if info.Size() > 16<<20 || f.bytes+info.Size() > 1<<30 {
		return nil, errors.New("workbuddy_discovery_limit_exceeded")
	}
	raw, e := hostfs.ReadMetadata(path, info, info.Size())
	if e != nil {
		return nil, errors.New("workbuddy_file_changed_during_read")
	}
	f.bytes += int64(len(raw))
	return raw, nil
}
func (f *buddyFiles) rollback(path string) (doc, error) {
	raw, e := f.raw(path)
	if e != nil {
		return nil, e
	}
	count := 0
	for _, line := range bytes.Split(raw, []byte{10}) {
		if len(line) > 8192 {
			return nil, errors.New("workbuddy_rollback_metadata_unknown")
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		v, e := hostfs.DecodeJSON(line)
		d, ok := v.(doc)
		if e != nil || !ok || len(d) != 3 || d["v"] != json.Number("1") {
			return nil, errors.New("workbuddy_rollback_metadata_unknown")
		}
		req, ok := d["requestId"].(string)
		n, num := d["commitSeq"].(json.Number)
		seq, err := n.Int64()
		if !ok || req == "" || utf8.RuneCountInString(req) > 4096 || strings.ContainsAny(req, "\x00\r\n") || !num || err != nil || seq < 0 || seq > 1<<53-1 {
			return nil, errors.New("workbuddy_rollback_metadata_unknown")
		}
		count++
		if count > 20000 {
			return nil, errors.New("workbuddy_rollback_metadata_unknown")
		}
	}
	return doc{"format": "workbuddy.file-rollback.v1", "record_count": count}, nil
}
func (s *buddyData) artifacts() error {
	projects, e := s.files.children(filepath.Join(s.root, "projects"), true)
	if e != nil {
		return e
	}
	for _, dir := range projects {
		paths, e := s.files.children(dir, false)
		if e != nil {
			return e
		}
		for _, path := range paths {
			name := filepath.Base(path)
			if len(name) < 36 || !buddyUUID.MatchString(name[:36]) {
				return errors.New("workbuddy_unidentified_project_artifact")
			}
			id := name[:36]
			r := s.record(id)
			if name == id {
				children, e := s.files.children(path, false)
				if e != nil {
					return e
				}
				r.dirs = append(r.dirs, doc{"path": path, "entry_count": len(children)})
				r.codes["workbuddy_subagent_closure_unproven"] = true
				continue
			}
			f, e := s.files.fingerprint(path)
			if e != nil {
				return e
			}
			r.files = append(r.files, f)
			switch name[36:] {
			case ".jsonl", ".meta.json":
			case ".quickask":
				if f["size"] != int64(0) {
					r.codes["workbuddy_quickask_contents_unproven"] = true
				}
			case ".file-rollback.ndjson":
				tr, e := s.files.observe(filepath.Join(dir, id+".jsonl"), "file", true)
				if e != nil {
					return e
				}
				if tr == nil {
					r.codes["workbuddy_rollback_transcript_identity_unproven"] = true
					continue
				}
				v, e := s.files.rollback(path)
				if e != nil {
					r.codes["workbuddy_rollback_metadata_unknown"] = true
				} else {
					r.rollbacks[path] = v
				}
			default:
				r.codes["workbuddy_artifact_kind_unproven"] = true
			}
		}
	}
	for _, family := range []string{"artifact-index", "file-tree-manifests", "media-index"} {
		paths, e := s.files.children(filepath.Join(s.root, family), true)
		if e != nil {
			return e
		}
		for _, path := range paths {
			name := filepath.Base(path)
			id := strings.TrimSuffix(name, ".json")
			if name == id || !buddyUUID.MatchString(id) {
				return errors.New("workbuddy_unidentified_session_artifact")
			}
			f, e := s.files.fingerprint(path)
			if e != nil {
				return e
			}
			r := s.record(id)
			r.files = append(r.files, f)
		}
	}
	multi, e := s.files.children(filepath.Join(s.root, "media-index-workspace"), true)
	if e != nil {
		return e
	}
	if len(multi) > 0 {
		return errors.New("workbuddy_shared_media_index_unproven")
	}
	v, e := s.files.observe(filepath.Join(s.root, "session-artifacts.json"), "file", true)
	if e != nil {
		return e
	}
	if v != nil {
		return errors.New("workbuddy_session_artifacts_source_unproven")
	}
	return nil
}

// The Windows launcher may import a newly changed fallback profile even
// after a previous merge. Markers are local evidence only. Never follow
// source paths supplied by a marker or infer that an absent marker is safe.
func (f *buddyFiles) startupMarkers(entries []string) (doc, error) {
	var proofs []doc
	for _, path := range entries {
		name, ok := strings.CutPrefix(strings.ToLower(filepath.Base(path)), ".fallback-merged-")
		if !ok {
			continue
		}
		hash, err := strconv.ParseUint(name, 16, 31)
		if err != nil || strconv.FormatUint(hash, 16) != name {
			continue
		}
		proof, err := f.fingerprint(path)
		if err != nil {
			return nil, err
		}
		proofs = append(proofs, proof)
	}
	if len(proofs) == 0 {
		return nil, nil
	}
	return doc{"marker_count": len(proofs), "markers_sha256": buddyHash(proofs), "coverage": "local_markers_only"}, nil
}

func observeBuddyStartup(root string) doc {
	files := newBuddyFiles()
	entries, err := files.children(root, false)
	if err == nil {
		markers, err := files.startupMarkers(entries)
		if err == nil && files.check() == nil {
			if markers != nil {
				return markers
			}
			return doc{"marker_count": 0, "coverage": "local_markers_only"}
		}
	}
	return doc{"coverage": "unverified"}
}

func (s *buddyData) readFiles() error {
	roots, e := s.files.children(s.root, false)
	if e != nil {
		return e
	}
	if s.startupMerge, e = s.files.startupMarkers(roots); e != nil {
		return e
	}
	if e = s.readUI(roots); e != nil {
		return e
	}
	if e = s.spaceHistories(); e != nil {
		return e
	}
	if e = s.artifacts(); e != nil {
		return e
	}
	for _, p := range roots {
		name := filepath.Base(p)
		if !strings.HasPrefix(name, "edge-sync-mapping") || strings.HasSuffix(name, "-shm") || strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-journal") {
			continue
		}
		if !slices.Contains([]string{"edge-sync-mapping.db", "edge-sync-mapping-v2.db", "edge-sync-mapping-v3.db", "edge-sync-mapping-v4.db"}, name) {
			return errors.New("workbuddy_sync_schema_unknown")
		}
		if e = s.files.checkDB(p); e != nil {
			return e
		}
		if e = s.sync(p); e != nil {
			return e
		}
	}
	return nil
}

type buddyRef struct {
	source, role, locator, transport, origin, user, env string
	current                                             bool
}

func (s *buddyData) render(id string) target {
	r := s.sessions[id]
	if s.startupMerge != nil {
		r.codes["workbuddy_fallback_merge_source_unverified"] = true
	}
	if s.layout.display != "" {
		r.codes["workbuddy_current_cleanup_scope_unverified"] = true
	}
	row := r.row
	t := target{id: id, engine: "workbuddy", root: s.root, kind: "workbuddy_session", class: "unverified"}
	definition, mutation := "database", "delete_workbuddy_session"
	if row != nil {
		value := text(row["cwd"])
		t.cwd = hostfs.Local(value)
		if value != "" && t.cwd == "" {
			r.codes["workbuddy_project_path_unverified"] = true
		}
		t.class = "healthy"
		if text(row["transport"]) != "local" || row["conversation_origin"] != nil && text(row["conversation_origin"]) != "local" {
			r.codes["workbuddy_remote_or_unknown_transport"] = true
			t.class = "partial_remote"
		}
		if !slices.Contains([]string{"completed", "deleted", "failed", "cancelled", "canceled", "error"}, strings.ToLower(text(row["status"]))) {
			r.codes["workbuddy_session_not_terminal"] = true
		}
	}
	if s.synced[id] {
		r.codes["workbuddy_remote_sync_reference_unproven"] = true
	}
	if s.deps[id] {
		r.codes["workbuddy_session_dependency_unproven"] = true
	}
	allPinned := len(r.refSources) > 0
	users, envs, current := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, ref := range r.refSources {
		if row != nil && (ref.transport != "" && ref.transport != "local" || ref.origin != "" && ref.origin != "local") {
			r.codes["workbuddy_remote_or_unknown_ui_reference"] = true
		}
		if ref.role != "pinned" {
			allPinned = false
		} else {
			users[ref.user] = true
			if ref.env != "" {
				envs[ref.env] = true
			}
			if ref.current {
				if ref.env == "" {
					allPinned = false
				}
				current[ref.user+":"+ref.env] = true
			}
		}
		life := "unknown"
		if n, ok := row["deleted_at"].(int64); ok && n > 0 {
			life = "deleted"
		}
		key := buddyHash([]string{"workbuddy", s.root, ref.source, ref.locator, id})
		h := doc{"client": "workbuddy", "source": ref.source, "frontend_id": id, "native_id": id, "raw_backend": "workbuddy", "engine": "workbuddy", "binding_key": key,
			"kind": "desktop_host_catalog", "lifecycle": life, "source_locator": ref.locator, "evidence_complete": row != nil, "host": "local", "path_namespace": "local"}
		if row != nil {
			h["native_record"] = doc{"store": t.store("workbuddy"), "record_id": id, "kind": t.kind, "value": t.key("workbuddy")}
		}
		r.refs = append(r.refs, h)
	}
	var scope doc
	if row == nil {
		definition = "orphan_artifact_or_ui_reference"
		if allPinned && len(users) == 1 && len(envs) == 1 && len(current) == 1 {
			scope = doc{"user_id": sorted(users)[0], "environment_id": sorted(envs)[0]}
		}
		if allPinned && scope == nil {
			r.codes["workbuddy_ui_reference_scope_unproven"] = true
		}
		if scope != nil && r.usage == nil && len(r.files)+len(r.dirs)+len(r.codes) == 0 {
			definition = "local_pinned_reference_only"
			mutation = "remove_workbuddy_ui_reference"
			t.class = "orphan_frontend"
		} else {
			r.codes["workbuddy_record_identity_unproven"] = true
		}
	}
	sort.Slice(r.files, func(i, j int) bool { return text(r.files[i]["path"]) < text(r.files[j]["path"]) })
	t.refs = r.refs
	t.blockers = sorted(r.codes)
	t.metadata = doc{"source_kind": definition, "artifact_count": len(r.files), "artifacts": r.files, "artifact_directory_count": len(r.dirs), "artifact_directories": r.dirs,
		"ui_reference_count": len(r.refs), "rollback_sidecars": r.rollbacks, "mutation_kind": mutation, "coverage": doc{"supported_schema": "WorkBuddy 5.6.2", "remote_delete": false, "content_addressed_attachment_blobs": "not_probed", "sandbox_work_products": "preserved", "logs_traces_audit": "not_conversation_stores", "unproven_artifacts": "inventory_only"}}
	if row != nil {
		t.metadata["session"] = row
	}
	if r.usage != nil {
		t.metadata["usage"] = r.usage
	}
	if scope != nil {
		t.metadata["ui_scope"] = scope
	}
	if s.startupMerge != nil {
		t.metadata["startup_merge"] = s.startupMerge
	}
	s.currentMetadata(r, &t)
	return t
}
func (s *buddyData) addRef(id, src, role string, index int, item doc, scope buddyRef) {
	scope.source, scope.role, scope.locator = src, role, fmt.Sprintf("%s/%d", map[string]string{"sidebar": "items", "pinned": "pinned", "pinned_layout": "pinnedLayout"}[role], index)
	scope.transport, scope.origin = text(item["transport"]), text(item["conversationOrigin"])
	r := s.record(id)
	r.refSources = append(r.refSources, scope)
}
