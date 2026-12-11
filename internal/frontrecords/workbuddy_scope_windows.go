package frontrecords

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type buddyScope struct {
	roots  []string
	ids    map[string][]string
	owners map[string]string
	family string
	// Planning-only projection. Recheck the chosen row before accepting a
	// project selection in which only soft-deleted records are eligible.
	selectedRows map[string]string
}

// Preserve the public records selector and exact storage-qualified identity.
// A raw UUID is only unambiguous when one selected store contains it.
func buddySelection(o options, roots []string) (*buddyScope, error) {
	view := o
	if last(o, "all_projects") == "true" {
		if len(o["project"])+len(o["record_id"])+len(o["thread_id"]) != 0 {
			return nil, errors.New("workbuddy_conflicting_selectors")
		}
		// The public all-projects view omits records without a mapped cwd.
		// A deletion plan must account for that gap.
		view = maps.Clone(o)
		delete(view, "all_projects")
	}
	result, code := Run([]string{"records"}, view)
	report, _ := result.(doc)
	if code != 0 || len(rowsOfBuddy(report["errors"])) != 0 {
		return nil, errors.New("workbuddy_inventory_or_selection_unverified")
	}
	if len(o["record_id"])+len(o["thread_id"])+len(o["project"])+len(o["all_projects"]) == 0 {
		return nil, errors.New("workbuddy_selection_required")
	}
	selectors := o["record_id"]
	if len(selectors) == 0 {
		selectors = o["thread_id"]
	}
	s := &buddyScope{roots: roots, ids: map[string][]string{}, owners: map[string]string{}, selectedRows: map[string]string{}}
	exact := map[string]bool{}
	for _, t := range rowsOfBuddy(report["targets"]) {
		key := obj(t["record_key"])
		root, id := text(obj(key["store"])["path"]), text(t["record_id"])
		if !slices.Contains(roots, root) || !buddyUUID.MatchString(id) {
			return nil, errors.New("workbuddy_record_key_unverified")
		}
		m := obj(t["record_metadata"])
		row := obj(m["session"])
		if len(selectors) == 0 {
			deleted, _ := row["deleted_at"].(int64)
			if row == nil || text(row["cwd"]) == "" {
				return nil, errors.New("workbuddy_project_scope_incomplete")
			}
			if deleted <= 0 {
				continue
			}
			s.selectedRows[text(key["value"])] = buddyHash(row)
		}
		exact[id], exact[text(key["value"])] = true, true
		kind := buddySession
		owner := text(row["user_id"])
		if row == nil {
			kind = buddyPin
			owner = buddyPinAccount(rowsOfBuddy(t["references"]))
		}
		if !buddyUUID.MatchString(owner) || s.owners[id] != "" && s.owners[id] != owner {
			return nil, errors.New("workbuddy_cross_account_session")
		}
		if s.family != "" && kind != s.family {
			return nil, errors.New("workbuddy_mixed_mutation_families")
		}
		s.family = kind
		s.owners[id] = owner
		s.ids[root] = append(s.ids[root], id)
	}
	for _, id := range selectors {
		if !exact[id] {
			return nil, errors.New("workbuddy_exact_id_required")
		}
	}
	if len(s.owners) == 0 || len(s.owners) > 256 || len(s.ids[roots[0]]) != len(s.owners) {
		return nil, errors.New("workbuddy_explicit_primary_selection_required")
	}
	for _, ids := range s.ids {
		slices.Sort(ids)
	}
	return s, nil
}

// The current layout can name a conversation in both arrays. A layout entry
// alone or an old per-user source cannot establish the active pin owner.
func buddyPinAccount(refs []doc) string {
	var owner, environment string
	current := false
	for _, ref := range refs {
		dir := filepath.Dir(text(ref["source"]))
		active := filepath.Base(dir) == "global"
		if active {
			dir = filepath.Dir(dir)
		}
		scope := buddyUserScope.FindStringSubmatch(filepath.Base(dir))
		if scope == nil || active && scope[2] == "" || owner != "" && scope[1] != owner || scope[2] != "" && environment != "" && environment != scope[2] {
			return ""
		}
		owner = scope[1]
		if scope[2] != "" {
			environment = scope[2]
		}
		if active && scope[2] != "" && strings.HasPrefix(text(ref["source_locator"]), "pinned/") {
			current = true
		}
	}
	if !current {
		return ""
	}
	return owner
}

func rowsOfBuddy(raw any) []doc {
	if rows, ok := raw.([]doc); ok {
		return rows
	}
	var rows []doc
	for _, v := range array(raw) {
		rows = append(rows, obj(v))
	}
	return rows
}

func (s *buddyScope) describe() doc {
	return doc{"client": "workbuddy", "profile_roots": s.roots, "record_ids": sorted(s.owners), "selected_by_profile": s.ids, "owners": s.owners, "mutation_family": s.family, "remote_delete": false}
}

func (s *buddyScope) qualify(data *buddyData) error {
	selected := s.ids[data.root]
	for id, owner := range s.owners {
		r := data.sessions[id]
		if data.synced[id] || data.deps[id] {
			return errors.New("workbuddy_remote_or_automation_dependency")
		}
		if !slices.Contains(selected, id) {
			if r != nil {
				return errors.New("workbuddy_unapproved_restore_reference")
			}
			continue
		}
		if r == nil {
			return errors.New("workbuddy_selected_record_missing")
		}
		t := data.render(id)
		if len(s.selectedRows) > 0 && s.selectedRows[t.key("workbuddy")] != buddyHash(r.row) {
			return errors.New("workbuddy_project_selection_changed")
		}
		for _, code := range t.blockers {
			switch code {
			case "workbuddy_fallback_merge_source_unverified", "workbuddy_current_cleanup_scope_unverified":
				// Qualified independently by the launcher and the full schema.
			case "workbuddy_record_identity_unproven":
				if s.family != buddyPin {
					return errors.New(code)
				}
			default:
				return errors.New(code)
			}
		}
		if s.family == buddyPin {
			if r.row != nil || r.usage != nil || r.interruptions+r.modelSwitches != 0 || r.spaceHistory != nil || len(r.files)+len(r.dirs) != 0 ||
				buddyPinAccount(t.refs) != owner {
				return errors.New("workbuddy_pin_not_exclusive")
			}
		} else if r.row["user_id"] != owner || r.row["is_background_automation"] == int64(1) {
			return errors.New("workbuddy_session_owner_or_automation_changed")
		}
		for _, ref := range r.refSources {
			user := ref.user
			if ref.role == "sidebar" {
				user = filepath.Base(filepath.Dir(ref.source))
			}
			if user != owner {
				return errors.New("workbuddy_ui_reference_owner_unverified")
			}
		}
	}
	return nil
}

type buddyDraft struct {
	objects     doc
	images      doc
	membership  doc
	directories map[string]bool
	parents     map[string]bool
	changes     doc
	writes      map[string][]byte
	launcher    doc
}

func (d *buddyDraft) replace(path string, raw []byte) {
	d.changes[path] = doc{"sha256": sha(raw), "bytes": strconv.Itoa(len(raw))}
	d.writes[path] = raw
}

func (d *buddyDraft) filterUI(path string, refs map[string]string) error {
	raw, err := ordinaryBytes(path, 16<<20)
	if err != nil || sha(raw) != obj(d.objects[path])["sha256"] {
		return errors.New("workbuddy_ui_bytes_changed")
	}
	v, err := hostfs.DecodeJSON(raw)
	if err != nil {
		return err
	}
	ui := obj(v)
	removed := 0
	for _, key := range []string{"items", "pinned", "pinnedLayout"} {
		entries, ok := ui[key].([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(entries))
		for i, entry := range entries {
			id, found := refs[fmt.Sprintf("%s/%d", key, i)]
			if !found {
				kept = append(kept, entry)
				continue
			}
			if obj(entry)["id"] != id || key == "pinnedLayout" && obj(entry)["kind"] != "conversation" {
				return errors.New("workbuddy_ui_locator_changed")
			}
			removed++
		}
		ui[key] = kept
	}
	if removed != len(refs) || removed == 0 {
		return errors.New("workbuddy_ui_reference_count_changed")
	}
	d.replace(path, python(ui, false))
	return nil
}

func (d *buddyDraft) stageProfile(s *buddyScope, data *buddyData, im buddyImage) error {
	root := data.root
	d.images[root] = im.proof
	if im.data != nil {
		path := filepath.Join(root, "workbuddy.db")
		d.replace(path, im.data)
		for _, suffix := range []string{"-wal", "-shm"} {
			if d.objects[path+suffix] != nil {
				d.replace(path+suffix, nil)
			}
		}
	}
	refs := map[string]map[string]string{}
	for _, id := range s.ids[root] {
		r := data.sessions[id]
		for _, entry := range r.files {
			d.changes[text(entry["path"])] = doc{"remove": true}
		}
		if r.spaceHistory != nil {
			d.changes[text(r.spaceHistory["path"])] = doc{"remove": true}
		}
		for _, ref := range r.refSources {
			if refs[ref.source] == nil {
				refs[ref.source] = map[string]string{}
			}
			refs[ref.source][ref.locator] = id
		}
	}
	for path, items := range refs {
		if err := d.filterUI(path, items); err != nil {
			return err
		}
	}
	return nil
}

func (d *buddyDraft) observe(data *buddyData, roots []string) error {
	root := data.root
	d.parents[filepath.Dir(root)] = true
	registry, err := data.files.children(filepath.Join(root, "sessions"), true)
	if err != nil {
		return err
	}
	for _, path := range registry {
		if _, err = data.files.observe(path, "file", false); err != nil {
			return err
		}
	}
	entries, err := data.files.children(root, false)
	if err != nil {
		return err
	}
	for _, path := range entries {
		name := strings.ToLower(filepath.Base(path))
		switch {
		case strings.HasPrefix(name, ".fallback-merged-"):
			if err = buddyCheckMarker(path, root, roots); err != nil {
				return err
			}
		case strings.HasPrefix(name, "workbuddy.db") && !slices.Contains([]string{"workbuddy.db", "workbuddy.db-wal", "workbuddy.db-shm", "workbuddy.db-journal"}, name):
			return errors.New("workbuddy_unqualified_recovery_database")
		case name == "space-history" && data.layout.display == "":
			return errors.New("workbuddy_unqualified_space_history")
		}
	}
	if _, err = data.files.observe(filepath.Join(root, "space-history"), "dir", true); err != nil {
		return err
	}
	if len(data.files.observed) > 10000 {
		return errors.New("workbuddy_discovery_limit_exceeded")
	}
	for path, info := range data.files.observed {
		if info == nil {
			continue
		}
		if info.IsDir() {
			d.directories[path] = true
		}
		// Include every intermediate directory, even when its previously
		// absent leaf (e.g. space-history/conversations) is created later.
		for parent := filepath.Dir(path); path != root && !outsideRoot(parent, root); parent = filepath.Dir(parent) {
			d.directories[parent] = true
			if parent == root {
				break
			}
		}
	}
	// The inventory intentionally ignores changing SHM read marks. Offline
	// approval instead binds the exact physical sidecars, including SHM.
	for _, path := range entries {
		if strings.HasSuffix(strings.ToLower(path), "-shm") && (strings.HasPrefix(filepath.Base(path), "edge-sync-mapping") || strings.EqualFold(filepath.Base(path), "workbuddy.db-shm")) {
			if _, err = data.files.observe(path, "file", false); err != nil {
				return err
			}
		}
	}
	for path, info := range data.files.observed {
		if info == nil || info.IsDir() {
			continue
		}
		got, _, err := offlineStat(path, false, false, 512<<20)
		if err != nil {
			return err
		}
		d.objects[path] = got
	}
	return data.files.check()
}

func buddyDraftFor(s *buddyScope, after bool) (*buddyDraft, error) {
	launcher, err := buddyLauncher(s.roots)
	if err != nil {
		return nil, err
	}
	legacy, absent, err := buddyLegacyHistory()
	if err != nil {
		return nil, err
	}
	launcher["legacy_history_database"] = legacy
	missing := launcher["absent_paths"].([]string)
	if !slices.Contains(missing, absent) {
		missing = append(missing, absent)
		slices.Sort(missing)
		launcher["absent_paths"] = missing
	}
	d := &buddyDraft{objects: doc{}, images: doc{}, membership: doc{}, directories: map[string]bool{}, parents: map[string]bool{}, changes: doc{}, writes: map[string][]byte{}, launcher: launcher}
	for _, path := range launcher["absent_paths"].([]string) {
		d.parents[filepath.Dir(path)] = true
	}
	for _, root := range s.roots {
		var ids []string
		if !after && s.family == buddySession {
			ids = s.ids[root]
		}
		data, im, err := buddyReadStore(root, ids)
		if err != nil {
			return nil, err
		}
		if err = d.observe(data, s.roots); err != nil {
			return nil, err
		}
		if after {
			for id := range s.owners {
				if data.sessions[id] != nil || data.deps[id] || data.synced[id] {
					return nil, errors.New("workbuddy_selected_session_restored")
				}
			}
			d.images[root] = im.proof
			continue
		}
		if err = s.qualify(data); err != nil {
			return nil, err
		}
		if err = d.stageProfile(s, data, im); err != nil {
			return nil, err
		}
	}
	for _, path := range append(sorted(d.directories), sorted(d.parents)...) {
		state, _, err := offlineStat(path, true, true, 0)
		if err != nil {
			return nil, err
		}
		d.objects[path] = state
		if !after && d.directories[path] {
			d.membership[path], err = buddyNames(path, os.Open)
			if err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

func (d *buddyDraft) approvedDirectories() []any {
	var dirs []any
	for _, path := range sorted(d.objects) {
		item := obj(d.objects[path])
		if item["directory"] == true {
			dirs = append(dirs, doc{"path": path, "identity": offlineDirectoryID(item)})
		}
	}
	return dirs
}

func (d *buddyDraft) proof() doc {
	return doc{"launcher": d.launcher, "objects": d.objects, "images": d.images, "changes": d.changes, "directory_membership": d.membership, "parent_fences": sorted(d.parents)}
}

func buddyNames(path string, open func(string) (*os.File, error)) (string, error) {
	f, err := open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	names, err := f.Readdirnames(20001)
	if err != nil && err != io.EOF {
		return "", err
	}
	if len(names) > 20000 {
		return "", errors.New("workbuddy_directory_over_budget")
	}
	slices.Sort(names)
	return buddyHash(stringList(names)), nil
}
