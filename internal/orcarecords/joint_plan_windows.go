package orcarecords

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

const profileIndex = "orca-profile-index.json"
const profileDB = "profile-state.db"

var profileBackup = regexp.MustCompile(`^profile-state\.db\.backup\.[1-9][0-9]*-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.db$`)

type jointFile struct {
	before doc
	after  []byte
}

type jointSnapshot struct {
	root, journal, home, sid, workspace, tab string
	ids, handles                             []string
	engine, bin, cwd                         string
	cursors                                  []string
	timestamp                                int64
	files                                    map[string]*jointFile
	dirs, profiles, rows                     doc
	total                                    int64
	restore                                  *restoreIndex
	readOnly                                 bool
	pairingFileID                            []any
}

func jointID(path string, dir bool) ([]any, os.FileInfo, error) {
	kind := "file"
	if dir {
		kind = "dir"
	}
	st := hostfs.NewProbe().Inspect(path, "orca", kind).Info
	if st != nil {
		id, ok := hostfs.Identity(path, st)
		if ok && (dir || id.Links == 1) {
			return []any{id.Device, json.Number(id.File)}, st, nil
		}
	}
	return nil, nil, errors.New("orca_joint_path_identity_unverified")
}

func jointObject(raw []byte) (doc, error) {
	v, e := hostfs.DecodeJSON(raw)
	m, ok := v.(doc)
	if e != nil || !ok {
		return nil, errors.New("orca_joint_invalid_json")
	}
	return m, nil
}

func (s *jointSnapshot) file(path string) ([]byte, error) {
	if len(s.files) >= 256 {
		return nil, errors.New("orca_joint_file_limit")
	}
	id, st, e := jointID(path, false)
	if e != nil {
		return nil, e
	}
	limit := int64(16 << 20)
	if filepath.Ext(path) == ".db" {
		limit = 256 << 20
	}
	s.total += st.Size()
	if st.Size() > limit || s.total > 512<<20 {
		return nil, errors.New("orca_joint_snapshot_limit")
	}
	raw, e := hostfs.ReadMetadata(path, st, limit)
	if e != nil {
		return nil, e
	}
	h := hashController(raw)
	s.files[path] = &jointFile{before: doc{"identity": id, "sha256": h, "expected_sha256": h, "mtime_ns": st.ModTime().UnixNano()}}
	return raw, nil
}

func (s *jointSnapshot) replace(path string, after []byte) {
	f := s.files[path]
	h := hashController(after)
	if h != f.before["sha256"] {
		f.after = after
		f.before["expected_sha256"] = h
	}
}

// These are the names the local runtime can acquire at userData level.
// Dynamic exports and SQLite backups live inside the leased profiles tree.
func jointLeaves() []string {
	names := []string{profileIndex, "profiles", "agent-sessions", "agent-hooks", "orcad.lock", "orca-runtime.json", "orca-data.json", "profile-state.db.authority", "profile-move-intents", "codex-runtime-home"}
	for _, db := range []string{journalV2, journalV4, profileDB} {
		for _, suffix := range suffixes {
			names = append(names, db+suffix)
		}
	}
	for _, n := range []string{"0", "1", "2", "3", "4", "5"} {
		names = append(names, "orca-data.json.bak."+n)
	}
	return names
}

func (s *jointSnapshot) directory(path string) error {
	id, _, e := jointID(path, true)
	if e == nil {
		s.dirs[path] = id
	}
	return e
}

func (s *jointSnapshot) sources() error {
	if e := s.directory(s.root); e != nil {
		return e
	}
	entries, code := listDir(s.root)
	if code != "present" {
		return errors.New("orca_joint_root_unavailable")
	}
	for _, path := range entries {
		name := filepath.Base(path)
		switch name {
		case "codex-accounts", "profiles":
			if e := s.directory(path); e != nil {
				return e
			}
		case "orca-e2ee-keypair.json":
			// Only the paired executor needs the key file's contents.
			if s.readOnly {
				id, _, err := jointID(path, false)
				if err != nil {
					return err
				}
				s.pairingFileID = id
				continue
			}
			if _, e := s.file(path); e != nil {
				return e
			}
		case journalV2, journalV4:
			if s.journal != "" {
				return errors.New("orca_joint_parallel_journals")
			}
			s.journal = path
		default:
			if name != profileIndex && !(controllerProfileJSON.MatchString(name) && !strings.Contains(name, ".sqlite-export.")) {
				return errors.New("orca_joint_unqualified_root_or_recovery_source")
			}
		}
	}
	if s.journal == "" {
		return errors.New("orca_joint_missing_journal")
	}
	parent := filepath.Join(s.root, "profiles")
	index := filepath.Join(s.root, profileIndex)
	if s.dirs[parent] == nil {
		if exists(index) {
			return errors.New("orca_joint_missing_profiles")
		}
		return s.directory(filepath.Dir(s.root))
	}
	raw, e := s.file(index)
	if e != nil {
		return e
	}
	m, e := jointObject(raw)
	if e != nil {
		return e
	}
	ids, e := registeredLocalProfiles(m)
	if e != nil {
		return e
	}
	paths, code := listDir(parent)
	if code != "present" || len(paths) != len(ids) {
		return errors.New("orca_joint_profile_set_unverified")
	}
	for _, path := range paths {
		id := filepath.Base(path)
		if !ids[id] {
			return errors.New("orca_joint_unregistered_profile")
		}
		if e = s.directory(path); e != nil {
			return e
		}
		entries, code := listDir(path)
		if code != "present" {
			return errors.New("orca_joint_profile_unavailable")
		}
		for _, entry := range entries {
			name := filepath.Base(entry)
			if name != profileDB && name != profileDB+".authority" && !controllerProfileJSON.MatchString(name) && !profileBackup.MatchString(name) {
				return errors.New("orca_joint_unqualified_profile_source")
			}
		}
		s.profiles[id] = doc{"active": m["activeProfileId"] == id}
	}
	return nil
}

func (s *jointSnapshot) proof(recordIDs []string) doc {
	files := doc{}
	changed := []string{}
	for path, file := range s.files {
		files[path] = file.before
		if file.after != nil {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	outer, inner := s.root, filepath.Join(s.root, "profiles")
	if s.dirs[inner] == nil {
		outer, inner = filepath.Dir(s.root), s.root
	}
	clocks := []doc{}
	for _, p := range []string{outer, inner} {
		clocks = append(clocks, doc{"path": p, "identity": s.dirs[p], "reason": "Orca offline name reservation"})
	}
	proof := doc{"profile": s.root, "native_root": s.home, "native_ids": s.ids, "record_ids": recordIDs,
		"session_id": s.sid, "workspace_id": s.workspace, "tab_id": s.tab, "handle_ids": s.handles,
		"journal": s.journal, "rows": s.rows, "profiles": s.profiles, "files": files, "directories": s.dirs,
		"updated_at": s.timestamp, "approved_directory_metadata": clocks,
		"actions": []doc{
			{"action_id": "orca-session:" + s.sid, "kind": "delete_orca_frontend", "session_id": s.sid, "journal": s.journal, "owned_rows": s.rows},
			{"action_id": "orca-reference:" + s.sid, "kind": "remove_frontend_reference", "session_id": s.sid, "native_ids": s.ids, "changed_files": changed},
		}}
	if s.engine == "claude" {
		proof["engine"], proof["claude_bin"], proof["cursors"], proof["launch_directory"] = "claude", s.bin, s.cursors, s.cwd
	}
	return proof
}

func newSnapshot(root string) *jointSnapshot {
	return &jointSnapshot{root: root, files: map[string]*jointFile{}, dirs: doc{}, profiles: doc{}, rows: doc{}}
}

func jointBefore(root string, ids []string, timestamp int64) (*jointSnapshot, error) {
	return jointBeforeEngine(root, ids, timestamp, "codex", "")
}

func jointBeforeEngine(root string, ids []string, timestamp int64, engine, bin string) (*jointSnapshot, error) {
	if root == "" || hostfs.Local(root) != root || filepath.Dir(root) == root || timestamp <= 0 {
		return nil, errors.New("orca_joint_one_absolute_root_required")
	}
	s := newSnapshot(root)
	s.timestamp, s.engine, s.bin = timestamp, engine, bin
	if e := s.sources(); e != nil {
		return nil, e
	}
	if _, e := s.file(s.journal); e != nil {
		return nil, e
	}
	if e := s.prepareJournal(&journal{}, ids); e != nil {
		return nil, e
	}
	if engine == "codex" {
		marker := filepath.Join(s.home, ".orca-managed-home")
		raw, e := s.file(marker)
		if e != nil || !bytes.Equal(bytes.TrimSpace(raw), []byte(filepath.Base(filepath.Dir(s.home)))) {
			return nil, errors.New("orca_joint_account_marker_changed")
		}
	}
	for _, d := range []string{filepath.Dir(s.home), s.home} {
		if e := s.directory(d); e != nil {
			return nil, e
		}
	}
	if e := s.prepareProfiles(); e != nil {
		return nil, e
	}
	return s, nil
}

func OrcaJointPlan(o map[string][]string) (map[string]any, error) {
	if len(o["orca_root"]) != 1 || len(o["record_id"]) == 0 {
		return nil, errors.New("orca_joint_exact_selection_required")
	}
	ids := o["record_id"]
	engine := last(o, "engine")
	if engine == "" {
		engine = "codex"
	}
	s, e := jointBeforeEngine(last(o, "orca_root"), ids, time.Now().UnixMilli(), engine, last(o, "claude_bin"))
	if e != nil {
		return nil, e
	}
	if engine == "claude" {
		return s.proof(ids), nil
	}
	// A supplied descendant can extend the selection only below a root
	// actually owned by this session. The coordinator also checks the tree.
	rows, e := native.NativeCatalogRows(s.home)
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		id := text(r["thread_id"])
		if r["lineage_status"] == "root" && slices.Contains(s.handles, id) {
			children, _ := r["descendant_thread_ids"].([]string)
			members := append([]string{id}, children...)
			slices.Sort(members)
			if slices.Equal(members, s.ids) {
				return s.proof(ids), nil
			}
		}
	}
	return nil, errors.New("orca_joint_select_one_complete_owned_native_tree")
}
