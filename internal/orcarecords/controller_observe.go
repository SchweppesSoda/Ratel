package orcarecords

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type controllerSelection struct{ root, sid, environment, workspace string }

var controllerProfileJSON = regexp.MustCompile(`^orca-data\.json(?:\.bak\.[0-4]|\.sqlite-export\.[1-9][0-9]*\.json)?$`)

func hashController(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func controllerRootID(root string) (string, error) {
	if hostfs.Local(root) != root {
		return "", errors.New("orca_controller_physical_root_unverified")
	}
	st := hostfs.NewProbe().Inspect(root, "orca", "dir")
	if st.Info == nil {
		return "", errors.New("orca_controller_physical_root_unverified")
	}
	id, ok := hostfs.Identity(root, st.Info)
	if !ok {
		return "", errors.New("orca_controller_physical_root_unverified")
	}
	raw, err := legacy.CanonicalJSON([]any{legacy.PathSpelling(root), id.Device, json.Number(id.File)})
	if err != nil {
		return "", err
	}
	return hashController(raw), nil
}

func controllerFile(root, name string, limit int64, jsonFile bool) (doc, doc, error) {
	path := filepath.Join(root, name)
	obs := hostfs.NewProbe().Inspect(path, "orca", "file")
	if obs.Info == nil {
		return nil, nil, errors.New("orca_controller_file_identity_unverified")
	}
	id, ok := hostfs.Identity(path, obs.Info)
	if !ok || id.Links != 1 {
		return nil, nil, errors.New("orca_controller_file_identity_unverified")
	}
	witness := doc{"path": name, "device": id.Device, "file_id": id.File, "size": obs.Info.Size(), "mtime_ns": obs.Info.ModTime().UnixNano()}
	if !jsonFile {
		h := sha256.New()
		if e := hostfs.CopyVerified(path, obs.Info, limit, h); e != nil {
			return nil, nil, errors.New("orca_controller_file_identity_unverified")
		}
		witness["sha256"] = hex.EncodeToString(h.Sum(nil))
		return witness, nil, nil
	}
	raw, err := hostfs.ReadMetadata(path, obs.Info, limit)
	if err != nil {
		return nil, nil, errors.New("orca_controller_file_identity_unverified")
	}
	witness["sha256"] = hashController(raw)
	v, err := hostfs.DecodeJSON(raw)
	data, ok := v.(doc)
	if err != nil || !ok {
		return nil, nil, errors.New("orca_controller_metadata_json_invalid")
	}
	return witness, data, nil
}

func controllerKey(v any) (string, error) {
	k, err := base64.StdEncoding.Strict().DecodeString(text(v))
	if err != nil || len(k) != 32 || base64.StdEncoding.EncodeToString(k) != text(v) {
		return "", errors.New("orca_pairing_public_key_invalid")
	}
	return hashController(k), nil
}

// Orca stores encodeURIComponent(environmentId) after the host prefix.
func controllerHost(id string) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString("runtime:")
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.ContainsRune("-_.!~*'()", rune(c)) {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		}
	}
	return b.String()
}

func controllerCanonicalHost(value string) string {
	if value == "local" {
		return value
	}
	kind, v, ok := strings.Cut(value, ":")
	if !ok || (kind != "runtime" && kind != "ssh") || v == "" || strings.Contains(v, "|") {
		return ""
	}
	id, e := url.PathUnescape(v)
	if e != nil || !utf8.ValidString(id) {
		return ""
	}
	return kind + strings.TrimPrefix(controllerHost(id), "runtime")
}

func controllerPair(s controllerSelection, pair, keyfile doc) (doc, error) {
	rows, ok := pair["environments"].([]any)
	if textOfNum(pair["version"]) != "1" || !ok {
		return nil, errors.New("orca_pairing_store_invalid")
	}
	type entry struct {
		keys   map[string]bool
		source string
	}
	byID := map[string]entry{}
	for _, v := range rows {
		row, _ := v.(doc)
		id := text(row["id"])
		endpoints, ok := row["endpoints"].([]any)
		if _, dup := byID[id]; !validText(id, 4096) || dup || !ok {
			return nil, errors.New("orca_pairing_environment_invalid")
		}
		item := entry{map[string]bool{}, text(row["source"])}
		for _, v := range endpoints {
			ep, _ := v.(doc)
			k, e := controllerKey(ep["publicKeyB64"])
			if e != nil {
				return nil, e
			}
			item.keys[k] = true
		}
		byID[id] = item
	}
	target := byID[s.environment]
	if len(target.keys) != 1 || target.source == "ephemeral-vm" || s.environment == "unresolved-owner" {
		return nil, errors.New("orca_pairing_environment_ambiguous")
	}
	var authority string
	for k := range target.keys {
		authority = k
	}
	for id, row := range byID {
		if id != s.environment && row.keys[authority] {
			return nil, errors.New("orca_paired_host_unverified")
		}
	}
	if keyfile != nil {
		k, e := controllerKey(keyfile["publicKeyB64"])
		if e != nil {
			return nil, e
		}
		if k == authority {
			return nil, errors.New("orca_controller_and_executor_key_not_distinct")
		}
	}
	physical, e := controllerRootID(s.root)
	if e != nil {
		return nil, e
	}
	return doc{"controller_only": true, "environment": s.environment, "root": s.root, "profile_id": physical, "authority": authority, "host": controllerHost(s.environment),
		"workspace": s.workspace, "sid": s.sid, "provider": nil, "provider_home": nil, "native_ids": []string{}, "deleted_native_ids": []string{}}, nil
}

func controllerFields(m doc, names ...string) bool {
	if m == nil {
		return false
	}
	for name := range m {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

func controllerKeys(m doc) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type controllerTabs struct {
	selected             []doc
	otherHost, otherTabs int
}

func (c *controllerTabs) observeUI(root doc, s controllerSelection, host string) error {
	if !controllerFields(root, "schemaVersion", "workspaceSession", "workspaceSessionsByHostId", "remoteLayoutSnapshots") || textOfNum(root["schemaVersion"]) != "1" {
		return errors.New("orca_controller_restore_fields_unverified")
	}
	hosts, ok := root["workspaceSessionsByHostId"].(doc)
	if !ok && present(root, "workspaceSessionsByHostId") {
		return errors.New("orca_controller_host_projection_unverified")
	}
	namespaces := map[string]bool{}
	walk := func(owner string, raw any, field string) error {
		state, _ := raw.(doc)
		if !controllerFields(state, "unifiedTabs") {
			return errors.New("orca_controller_workspace_restore_fields_unverified")
		}
		trees, ok := state["unifiedTabs"].(doc)
		if !ok {
			return errors.New("orca_controller_workspace_restore_fields_unverified")
		}
		ids := map[string]bool{}
		for _, ws := range controllerKeys(trees) {
			items, ok := trees[ws].([]any)
			if !ok {
				return errors.New("orca_controller_unified_tab_unverified")
			}
			for _, x := range items {
				t, _ := x.(doc)
				id := text(t["id"])
				target := text(t["entityId"])
				if !controllerFields(t, "id", "entityId", "contentType", "worktreeId", "groupId", "agentSessionAgent", "executionHostId") || !validText(id, 512) || !validText(target, 512) || !validText(t["contentType"], 512) || !validText(t["groupId"], 512) || t["worktreeId"] != ws || ids[id] {
					return errors.New("orca_controller_unified_tab_unverified")
				}
				ids[id] = true
				actual := owner
				if v, ok := t["executionHostId"]; ok {
					actual = controllerCanonicalHost(text(v))
					if actual == "" {
						return errors.New("orca_controller_unified_tab_unverified")
					}
				}
				if target != s.sid || t["contentType"] != "agent-session" {
					c.otherTabs++
					continue
				}
				// Only the selected namespace and the global workspaceSession can own a selected projection.
				if field == "workspaceSessionsByHostId" && owner != host || actual != host {
					c.otherHost++
					continue
				}
				if ws != s.workspace {
					return errors.New("orca_remote_tab_workspace_mismatch")
				}
				c.selected = append(c.selected, doc{"projection": field, "host": actual, "workspace": ws, "tab_id": id, "session_id": target})
			}
		}
		return nil
	}
	if raw, ok := root["workspaceSession"]; ok {
		if err := walk("local", raw, "workspaceSession"); err != nil {
			return err
		}
	}
	for _, raw := range controllerKeys(hosts) {
		canonical := controllerCanonicalHost(raw)
		if canonical == "" || namespaces[canonical] {
			return errors.New("orca_controller_host_namespace_ambiguous")
		}
		namespaces[canonical] = true
		if err := walk(canonical, hosts[raw], "workspaceSessionsByHostId"); err != nil {
			return err
		}
	}
	snapshots, ok := root["remoteLayoutSnapshots"].(doc)
	if !ok && present(root, "remoteLayoutSnapshots") {
		return errors.New("orca_controller_snapshot_unverified")
	}
	for _, env := range controllerKeys(snapshots) {
		snapshot, _ := snapshots[env].(doc)
		trees, ok := snapshot["workspaces"].(doc)
		if !controllerFields(snapshot, "workspaces") || !ok {
			return errors.New("orca_controller_snapshot_unverified")
		}
		for _, ws := range controllerKeys(trees) {
			state, _ := trees[ws].(doc)
			items, ok := state["tabs"].([]any)
			if !controllerFields(state, "worktree", "tabs") || state["worktree"] != ws || !ok {
				return errors.New("orca_controller_snapshot_restore_fields_unverified")
			}
			ids := map[string]bool{}
			for _, x := range items {
				t, _ := x.(doc)
				id := text(t["id"])
				if !controllerFields(t, "id", "type", "agent", "sessionId", "replacesSessionId") || !validText(id, 512) || ids[id] || !validText(t["type"], 512) {
					return errors.New("orca_controller_snapshot_tab_unverified")
				}
				ids[id] = true
				if env == s.environment && t["replacesSessionId"] == s.sid {
					return errors.New("orca_remote_snapshot_replacement_unverified")
				}
				if t["sessionId"] != s.sid || t["type"] != "agent-session" {
					c.otherTabs++
					continue
				}
				if env != s.environment {
					c.otherHost++
					continue
				}
				if ws != s.workspace || !validText(t["agent"], 512) {
					return errors.New("orca_remote_snapshot_binding_unverified")
				}
				c.selected = append(c.selected, doc{"projection": "remoteLayoutSnapshots", "host": host, "workspace": ws, "tab_id": id, "session_id": s.sid})
			}
		}
	}
	return nil
}

func controllerObservation(s controllerSelection) (doc, error) {
	paths, code := listDir(s.root)
	if code != "present" {
		return nil, errors.New("orca_controller_physical_root_unverified")
	}
	presentFiles := map[string]bool{}
	profiles := []string{}
	for _, p := range paths {
		n := filepath.Base(p)
		if controllerProfileJSON.MatchString(n) {
			profiles = append(profiles, n)
		} else if !slices.Contains([]string{"orca-environments.json", "orca-e2ee-keypair.json", "orca-profile-index.json", "profiles", journalV2, journalV4}, n) {
			return nil, errors.New("orca_controller_additional_profile_or_recovery_source_unverified")
		}
		presentFiles[n] = true
	}
	files := map[string]any{}
	var registered doc
	if presentFiles["profiles"] || presentFiles["orca-profile-index.json"] {
		if !presentFiles["profiles"] || !presentFiles["orca-profile-index.json"] {
			return nil, errors.New("orca_controller_profile_set_unverified")
		}
		names, meta, e := controllerRegisteredProfiles(s.root, files)
		if e != nil {
			return nil, e
		}
		profiles = append(profiles, names...)
		registered = meta
	}
	w, pair, e := controllerFile(s.root, "orca-environments.json", 1<<20, true)
	if e != nil {
		return nil, e
	}
	files["orca-environments.json"] = w
	var key doc
	if presentFiles["orca-e2ee-keypair.json"] {
		w, k, e := controllerFile(s.root, "orca-e2ee-keypair.json", 8192, true)
		if e != nil {
			return nil, e
		}
		key = k
		files["orca-e2ee-keypair.json"] = w
	}
	owner, e := controllerPair(s, pair, key)
	if e != nil {
		return nil, e
	}
	if presentFiles[journalV2] && presentFiles[journalV4] {
		return nil, errors.New("orca_controller_multiple_journals_unverified")
	}
	journalState := "absent"
	for _, name := range []string{journalV2, journalV4} {
		if !presentFiles[name] {
			continue
		}
		w, _, e := controllerFile(s.root, name, 256<<20, false)
		if e != nil {
			return nil, e
		}
		files[name] = w
		j := readJournal(s.root, filepath.Join(s.root, name))
		if len(j.errors) > 0 {
			return nil, errors.New("orca_controller_journal_metadata_unverified")
		}
		found := false
		for _, r := range j.records {
			h := controllerCanonicalHost(r.host)
			if h == "" || r.recovery {
				return nil, errors.New("orca_controller_journal_recovery_unverified")
			}
			if r.id != s.sid {
				continue
			}
			found = true
			if h == owner["host"] {
				return nil, errors.New("orca_controller_owned_journal_copy_requires_qualified_recovery")
			}
		}
		if !found {
			return nil, errors.New("orca_controller_journal_owner_unproven")
		}
		journalState = "same_id_foreign_owner_preserved"
	}
	if len(profiles) == 0 || len(profiles) > 24 {
		return nil, errors.New("orca_controller_profile_sources_unverified")
	}
	tabs := controllerTabs{selected: []doc{}}
	var total int64
	for _, name := range profiles {
		w, state, e := controllerFile(s.root, name, 16<<20, true)
		if e != nil {
			return nil, e
		}
		files[name] = w
		total += w["size"].(int64)
		if total > 64<<20 {
			return nil, errors.New("orca_controller_profile_budget_exceeded")
		}
		offset := len(tabs.selected)
		if e = tabs.observeUI(state, s, text(owner["host"])); e != nil {
			return nil, e
		}
		for _, item := range tabs.selected[offset:] {
			item["source"] = name
		}
	}
	view := doc{"remote_owner": owner, "files": files, "selected_refs": tabs.selected, "selected_ref_count": len(tabs.selected), "preserved_same_id_refs": tabs.otherHost,
		"unselected_ref_count": tabs.otherTabs, "journal_observation": journalState}
	if registered != nil {
		view["registered_profiles"] = registered
	}
	return view, nil
}
