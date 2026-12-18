package orcarecords

import (
	"errors"
	"path/filepath"
	"regexp"
	"sort"
)

var controllerProfileID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// Each registered profile has an independent generation of its current JSON
// and retained exports. Refuse layouts with other authorities or unregistered
// physical directories. A profile selection never grants access to a peer.
func controllerRegisteredProfiles(root string, files doc) ([]string, doc, error) {
	const indexName = "orca-profile-index.json"
	w, index, e := controllerFile(root, indexName, 1<<20, true)
	if e != nil {
		return nil, nil, e
	}
	files[indexName] = w
	ids, e := registeredLocalProfiles(index)
	if e != nil {
		return nil, nil, e
	}
	active := text(index["activeProfileId"])
	return controllerProfileFiles(root, active, ids)
}

func registeredLocalProfiles(index doc) (map[string]bool, error) {
	entries, ok := index["profiles"].([]any)
	if !ok || !controllerFields(index, "schemaVersion", "activeProfileId", "profiles") || textOfNum(index["schemaVersion"]) != "1" || len(entries) == 0 || len(entries) > 24 {
		return nil, errors.New("orca_controller_profile_index_unverified")
	}
	active := text(index["activeProfileId"])
	ids := map[string]bool{}
	for _, item := range entries {
		row, _ := item.(doc)
		id := text(row["id"])
		if !controllerProfileID.MatchString(id) || ids[id] || present(row, "kind") && row["kind"] != "local" {
			return nil, errors.New("orca_controller_profile_index_unverified")
		}
		ids[id] = true
	}
	if !ids[active] {
		return nil, errors.New("orca_controller_profile_index_unverified")
	}
	return ids, nil
}

func controllerProfileFiles(root, active string, ids map[string]bool) ([]string, doc, error) {
	parent := filepath.Join(root, "profiles")
	owner, e := controllerRootID(parent)
	if e != nil {
		return nil, nil, e
	}
	dirs, code := listDir(parent)
	if code != "present" || len(dirs) != len(ids) {
		return nil, nil, errors.New("orca_controller_profile_set_unverified")
	}
	directoryIDs := doc{}
	var names []string
	for _, dir := range dirs {
		id := filepath.Base(dir)
		if !ids[id] {
			return nil, nil, errors.New("orca_controller_profile_set_unverified")
		}
		idHash, e := controllerRootID(dir)
		if e != nil {
			return nil, nil, e
		}
		directoryIDs[id] = idHash
		contents, code := listDir(dir)
		if code != "present" || len(contents) == 0 {
			return nil, nil, errors.New("orca_controller_profile_sources_unverified")
		}
		found := false
		for _, path := range contents {
			name := filepath.Base(path)
			if name == "profile-state.db" || name == "profile-state.db.authority" {
				return nil, nil, errors.New("orca_controller_profile_sqlite_authority_unverified")
			}
			if !controllerProfileJSON.MatchString(name) {
				return nil, nil, errors.New("orca_controller_additional_profile_or_recovery_source_unverified")
			}
			found = found || name == "orca-data.json"
			names = append(names, filepath.ToSlash(filepath.Join("profiles", id, name)))
		}
		if !found {
			return nil, nil, errors.New("orca_controller_profile_sources_unverified")
		}
	}
	sort.Strings(names)
	return names, doc{"active_profile_id": active, "profiles_directory_id": owner, "profile_directory_ids": directoryIDs}, nil
}
