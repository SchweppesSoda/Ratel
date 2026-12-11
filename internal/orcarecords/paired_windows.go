package orcarecords

import (
	"errors"
	"path/filepath"
	"slices"
)

// PairedImages supports flat JSON projections with an unambiguous pairing.
// Other profile layouts need their own complete restore-source proof.
func PairedImages(root, sid, authority, workspace string) (map[string]any, map[string][]byte, error) {
	if e := orcaClosed(); e != nil {
		return nil, nil, e
	}
	_, pair, e := controllerFile(root, "orca-environments.json", 1<<20, true)
	if e != nil {
		return nil, nil, e
	}
	env := ""
	for _, raw := range controllerItems(pair["environments"]) {
		row := asControllerDoc(raw)
		for _, endpoint := range controllerItems(row["endpoints"]) {
			k, e := controllerKey(asControllerDoc(endpoint)["publicKeyB64"])
			if e != nil {
				return nil, nil, e
			}
			if k == authority {
				env = text(row["id"])
			}
		}
	}
	if env == "" {
		return nil, nil, errors.New("orca_executor_pair_missing")
	}
	s := controllerSelection{root, sid, env, workspace}
	view, e := controllerObservation(s)
	if e != nil {
		return nil, nil, e
	}
	if view["selected_ref_count"] == 0 || asControllerDoc(view["remote_owner"])["authority"] != authority || view["registered_profiles"] != nil || view["journal_observation"] != "absent" {
		return nil, nil, errors.New("orca_controller_approval_unverified")
	}
	images := map[string][]byte{}
	files := asControllerDoc(view["files"])
	for name, w := range files {
		if !controllerProfileJSON.MatchString(name) {
			continue
		}
		file, state, e := controllerFile(root, name, 16<<20, true)
		if e != nil || compact(w) != compact(file) {
			return nil, nil, errors.New("orca_controller_file_changed")
		}
		changed := false
		for _, raw := range view["selected_refs"].([]doc) {
			if raw["source"] != name {
				continue
			}
			field := text(raw["projection"])
			var parent doc
			key := workspace
			agent := "agentSessionAgent"
			switch field {
			case "workspaceSession":
				parent = asControllerDoc(asControllerDoc(state[field])["unifiedTabs"])
			case "workspaceSessionsByHostId":
				for h, v := range asControllerDoc(state[field]) {
					if controllerCanonicalHost(h) == raw["host"] {
						parent = asControllerDoc(asControllerDoc(v)["unifiedTabs"])
					}
				}
			case "remoteLayoutSnapshots":
				snapshot := asControllerDoc(asControllerDoc(state[field])[env])
				parent = asControllerDoc(asControllerDoc(snapshot["workspaces"])[workspace])
				key, agent = "tabs", "agent"
			}
			tabs := controllerItems(parent[key])
			i := slices.IndexFunc(tabs, func(t any) bool { return asControllerDoc(t)["id"] == raw["tab_id"] })
			if i < 0 || asControllerDoc(tabs[i])[agent] != "codex" {
				return nil, nil, errors.New("orca_controller_codex_projection_unverified")
			}
			parent[key] = slices.Delete(tabs, i, i+1)
			changed = true
		}
		if changed {
			data := compact(state)
			if data == "" {
				return nil, nil, errors.New("orca_controller_projection_invalid")
			}
			images[filepath.Join(root, name)] = []byte(data)
		}
	}
	if len(images) == 0 {
		return nil, nil, errors.New("orca_controller_empty_selection")
	}
	return view, images, nil
}

func PairedClosed() error { return orcaClosed() }
