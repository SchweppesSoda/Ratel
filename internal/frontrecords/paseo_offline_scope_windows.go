package frontrecords

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

var offlineUUID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)
var offlineMissing = []string{"agent-timelines", "schedules", "creations", "agent-requests", "desktop-attachments", "paseo.db", "paseo.db-wal", "paseo.db-shm", "paseo.db-journal", "finish-subscriptions.json"}

func outsideRoot(path, root string) bool {
	rel, e := filepath.Rel(root, path)
	return e != nil || rel != "." && !filepath.IsLocal(rel)
}

// The standalone writer qualifies only detached registrations.
func offlineWitness(o options, selected string, after bool) (doc, error) {
	return paseoWitness(o, selected, after, nil)
}

func paseoWitness(o options, selected string, after bool, joint *paseoJointScope) (doc, error) {
	m, e := loadExplicit("paseo", o)
	if e != nil {
		return nil, e
	}
	if joint != nil {
		if e = joint.bind(m, selected); e != nil {
			return nil, e
		}
	}
	if !offlineUUID.MatchString(selected) || len(m.desktops) != 0 || len(m.runtimes) == 0 || len(m.runtimes) > 16 {
		return nil, errors.New("paseo_offline_single_registry_required")
	}
	s, ok := m.stores[selected]
	if !ok || joint == nil && s.engine != "codex" || !outsideRoot(m.root, s.root) || !outsideRoot(s.root, m.root) {
		return nil, errors.New("paseo_offline_independent_native_store_required")
	}
	for _, p := range append(slices.Clone(m.runtimes), m.path) {
		if !outsideRoot(p, s.root) || !outsideRoot(p, m.root) {
			return nil, errors.New("paseo_offline_runtime_or_manifest_overlaps_store")
		}
	}
	for _, store := range m.stores {
		if store != s {
			return nil, errors.New("paseo_offline_multiple_native_stores_unqualified")
		}
	}
	for _, name := range offlineMissing {
		if hostfs.NewProbe().Entry(filepath.Join(m.root, name)).Status != "missing" {
			return nil, fmt.Errorf("paseo_offline_restoration_source_present: %s", name)
		}
	}
	if value, exists := os.LookupEnv("PASEO_SERVER_ID"); exists && strings.TrimSpace(value) != m.owner {
		return nil, errors.New("paseo_offline_server_id_override_conflict")
	}
	rows, e := paseo.BoundRegistry(m.root)
	if e != nil {
		return nil, e
	}
	refs, e := joint.references(m, rows, selected, after)
	if e != nil {
		return nil, e
	}
	dir := filepath.Join(m.root, "agents")
	files := map[string]bool{m.path: true, m.ownerPath: true}
	if joint != nil {
		if e = joint.qualify(m, rows, refs, selected, after); e != nil {
			return nil, e
		}
		if joint.configHash != "" {
			files[filepath.Join(m.root, "config.json")] = true
		}
		if joint.binary != "" && joint.engine != "codex" {
			files[joint.binary] = true
		}
	}
	for _, bin := range m.runtimes {
		files[bin] = true
	}
	found := false
	names := map[string]bool{}
	for _, row := range rows {
		if filepath.Dir(row.SourcePath) != dir || !offlineUUID.MatchString(row.ID) || row.Owner != nil || row.Parent != "" || row.Server != "" || !slices.Contains([]string{"closed", "idle", "error"}, row.Status) {
			return nil, errors.New("paseo_offline_registry_ownership_or_state_unqualified")
		}
		files[row.SourcePath] = true
		names[filepath.Base(row.SourcePath)] = true
		if joint == nil && row.ID == selected && len(row.References) != 0 {
			return nil, errors.New("paseo_offline_native_membership_lease_would_modify_unapproved_parent_metadata")
		}
		if row.ID == selected {
			found = true
			data, err := ordinaryBytes(row.SourcePath, 4<<20)
			if err != nil {
				return nil, err
			}
			if sha(data) != row.Snapshot["fingerprint"] {
				return nil, errors.New("paseo_offline_selected_file_changed")
			}
			decoded, err := hostfs.DecodeJSON(data)
			if err != nil {
				return nil, err
			}
			value := obj(decoded)
			fields := []string{"id", "provider", "cwd", "createdAt", "updatedAt", "labels", "lastStatus", "config", "title", "persistence", "runtimeInfo"}
			if joint != nil {
				fields = append(fields, "launchEnv")
			}
			if !allowedFields(value, fields...) || joint == nil && (value["persistence"] != nil || value["runtimeInfo"] != nil) ||
				len(obj(value["labels"])) != 0 || row.Status != "closed" ||
				value["title"] != nil && text(value["title"]) == "" {
				return nil, errors.New("paseo_offline_unqualified_agent_metadata")
			}
		}
		for _, h := range row.References {
			if h.Provider == "pi" && h.Kind == "path" && hostfs.Local(h.Value) != "" {
				continue
			}
			if h.Kind != "id" || h.Provider != s.engine || !offlineUUID.MatchString(h.Value) {
				return nil, errors.New("paseo_offline_native_handle_unqualified")
			}
		}
	}
	expected := len(m.stores)
	if after {
		expected--
	}
	if found == after || joint == nil && len(m.stores) < 2 || len(rows) != expected {
		return nil, errors.New("paseo_offline_registry_members_changed")
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != len(names) {
		return nil, errors.New("paseo_offline_registry_layout_unqualified")
	}
	for _, entry := range entries {
		if entry.IsDir() || !names[entry.Name()] {
			return nil, errors.New("paseo_offline_registry_layout_unqualified")
		}
	}
	// Bind each qualified registry projection to the exact bytes subsequently
	// leased by the transaction, including unselected rows with native handles.
	objects := doc{}
	remaining := int64(768 << 20)
	count := 0
	add := func(path string, dir, mutableParent bool) error {
		count++
		if count > 4096 {
			return errors.New("paseo_offline_inventory_limit")
		}
		w, n, e := offlineStat(path, dir, mutableParent, remaining)
		if e != nil {
			return e
		}
		remaining -= n
		objects[path] = w
		return nil
	}
	for _, path := range sorted(files) {
		if e := add(path, false, false); e != nil {
			return nil, e
		}
	}
	if obj(objects[m.path])["sha256"] != m.digest {
		return nil, errors.New("binding_manifest_changed")
	}
	for _, row := range rows {
		if obj(objects[row.SourcePath])["sha256"] != row.Snapshot["fingerprint"] {
			return nil, errors.New("paseo_offline_registry_projection_changed")
		}
	}
	if e := m.check(); e != nil {
		return nil, e
	}
	for _, p := range []string{m.root, dir} {
		if e := add(p, true, true); e != nil {
			return nil, e
		}
	}
	if e := add(s.root, true, joint != nil); e != nil {
		return nil, e
	}
	w := doc{"profile": m.root, "registry": dir, "manifest": m.path, "native": s.root, "owner": m.owner, "runtimes": m.runtimes, "selected": selected, "objects": objects}
	if joint != nil {
		// The coordinator owns the native file set. Freeze only the physical
		// root here so the completed native child can change its contents.
		if joint.configHash != "" && obj(objects[filepath.Join(m.root, "config.json")])["sha256"] != joint.configHash {
			return nil, errors.New("paseo_joint_config_changed")
		}
		if joint.agentHome != "" && joint.agentHome != s.root {
			if e := add(joint.agentHome, true, true); e != nil {
				return nil, e
			}
		}
		joint.describe(w)
		return w, nil
	}
	if e := filepath.WalkDir(s.root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == s.root {
			return nil
		}
		rel, e := filepath.Rel(s.root, p)
		if e != nil {
			return e
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		kind := parts[0]
		if len(parts) == 1 && slices.Contains([]string{"state_5.sqlite", "goals_1.sqlite", "logs_2.sqlite", "queue_1.sqlite", "memories_1.sqlite", "session_index.jsonl"}, kind) && !d.IsDir() {
			return add(p, false, false)
		}
		if kind != "sessions" && kind != "archived_sessions" || len(parts) > 5 || !d.IsDir() && !strings.HasSuffix(d.Name(), ".jsonl") {
			return errors.New("paseo_offline_native_layout_unqualified")
		}
		return add(p, d.IsDir(), false)
	}); e != nil {
		return nil, e
	}
	return w, nil
}

func offlineAfter(w doc) doc {
	out := doc{}
	for k, v := range w {
		out[k] = v
	}
	obs := doc{}
	target := filepath.Join(text(w["registry"]), text(w["selected"])+".json")
	for k, v := range obj(w["objects"]) {
		if !strings.EqualFold(k, target) {
			obs[k] = v
		}
	}
	out["objects"] = obs
	return out
}
