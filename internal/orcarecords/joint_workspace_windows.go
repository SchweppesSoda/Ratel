package orcarecords

import (
	"errors"
	"slices"
)

// Workspace copies may disagree about selection and group order. Prune the
// exact structured entity in each copy, never a title or a recycled tab ID.
func (s *jointSnapshot) workspaceState(state doc, mobile doc) error {
	tabs, ok := state["unifiedTabs"].(doc)
	if !ok && present(state, "unifiedTabs") {
		return errors.New("orca_joint_unverified_workspace")
	}
	var tab, group string
	seen := map[string]bool{}
	keptGroups := map[string]bool{}
	for ws, list := range tabs {
		items, ok := list.([]any)
		if !ok {
			return errors.New("orca_joint_unverified_tab_list")
		}
		kept := []any{}
		for _, item := range items {
			row := asControllerDoc(item)
			id := text(row["id"])
			if id == "" || seen[id] || row["worktreeId"] != ws {
				return errors.New("orca_joint_ambiguous_tab")
			}
			seen[id] = true
			if row["entityId"] == s.sid {
				if tab != "" || ws != s.workspace || row["contentType"] != "agent-session" || row["agentSessionAgent"] != s.engine ||
					present(row, "executionHostId") && row["executionHostId"] != "local" || s.tab != "" && id != s.tab {
					return errors.New("orca_joint_tab_owner_changed")
				}
				tab, group = id, text(row["groupId"])
				continue
			}
			if ws == s.workspace {
				keptGroups[text(row["groupId"])] = true
			}
			kept = append(kept, item)
		}
		tabs[ws] = kept
	}
	if tab == "" {
		return nil
	}
	if state["activeTabId"] == tab {
		state["activeTabId"] = nil
	}
	if active := asControllerDoc(state["activeTabIdByWorktree"]); active[s.workspace] == tab {
		active[s.workspace] = nil
	}
	groups := asControllerDoc(state["tabGroups"])
	items := controllerItems(groups[s.workspace])
	retained := []any{}
	removed := false
	for _, item := range items {
		row := asControllerDoc(item)
		if row["id"] != group {
			retained = append(retained, item)
			continue
		}
		order, ok := row["tabOrder"].([]any)
		if !ok || row["worktreeId"] != s.workspace || !slices.Contains(order, any(tab)) {
			return errors.New("orca_joint_tab_group_mismatch")
		}
		order = slices.DeleteFunc(order, func(v any) bool { return v == tab })
		row["tabOrder"] = order
		if recent, ok := row["recentTabIds"].([]any); ok {
			row["recentTabIds"] = slices.DeleteFunc(recent, func(v any) bool { return v == tab })
		}
		if len(order) == 0 {
			if keptGroups[group] || removed {
				return errors.New("orca_joint_unselected_group_member")
			}
			removed = true
			continue
		}
		if row["activeTabId"] == tab {
			row["activeTabId"] = order[len(order)-1]
		}
		retained = append(retained, row)
	}
	if items != nil {
		groups[s.workspace] = retained
	}
	if removed {
		layouts := asControllerDoc(state["tabGroupLayouts"])
		if layout, ok := layouts[s.workspace]; ok {
			next, e := withoutGroup(asControllerDoc(layout), group)
			if e != nil {
				return e
			}
			if next == nil {
				delete(layouts, s.workspace)
			} else {
				layouts[s.workspace] = next
			}
		}
		active := asControllerDoc(state["activeGroupIdByWorktree"])
		if active[s.workspace] == group {
			delete(active, s.workspace)
			if len(retained) > 0 {
				active[s.workspace] = asControllerDoc(retained[0])["id"]
			}
		}
	}
	for _, device := range mobile {
		pick := asControllerDoc(asControllerDoc(device)[s.workspace])
		if pick["activeTabId"] == tab {
			pick["activeTabId"] = nil
		}
		if removed && pick["activeGroupId"] == group {
			pick["activeGroupId"] = nil
		}
		byGroup := asControllerDoc(pick["activeTabIdByGroupId"])
		if byGroup[group] == tab {
			delete(byGroup, group)
		}
	}
	if tab != s.tab {
		clone := *s
		clone.tab = tab
		if clone.references(state) {
			return errors.New("orca_joint_residual_tab_reference")
		}
	}
	return nil
}

func withoutGroup(layout doc, group string) (doc, error) {
	switch layout["type"] {
	case "leaf":
		if layout["groupId"] == group {
			return nil, nil
		}
		return layout, nil
	case "split":
		a, e := withoutGroup(asControllerDoc(layout["first"]), group)
		if e != nil {
			return nil, e
		}
		b, e := withoutGroup(asControllerDoc(layout["second"]), group)
		if e != nil {
			return nil, e
		}
		if a == nil {
			return b, nil
		}
		if b == nil {
			return a, nil
		}
		layout["first"], layout["second"] = a, b
		return layout, nil
	}
	return nil, errors.New("orca_joint_unknown_group_layout")
}

func (s *jointSnapshot) project(state doc, active bool) error {
	if textOfNum(state["schemaVersion"]) != "1" {
		return errors.New("orca_joint_unknown_profile_state_version")
	}
	mobile := asControllerDoc(state["mobileClientTabSelectionsByDeviceId"])
	for key, value := range state {
		switch key {
		case "workspaceSession":
			if asControllerDoc(value) == nil {
				return errors.New("orca_joint_workspace_shape")
			}
			if active {
				if e := s.workspaceState(value.(doc), mobile); e != nil {
					return e
				}
			}
		case "workspaceSessionsByHostId":
			hosts, ok := value.(doc)
			if !ok {
				return errors.New("orca_joint_unknown_host_layout")
			}
			for name, item := range hosts {
				if controllerCanonicalHost(name) == "" || asControllerDoc(item) == nil {
					return errors.New("orca_joint_unknown_workspace_host")
				}
				if name == "local" && active {
					if e := s.workspaceState(item.(doc), mobile); e != nil {
						return e
					}
				}
			}
		}
	}
	for key, value := range state {
		switch key {
		case "workspaceSessionsByHostId":
			value = asControllerDoc(value)["local"]
		case "remoteLayoutSnapshots":
			continue // Paired-controller snapshots have a different owner.
		}
		if s.references(value) {
			return errors.New("orca_joint_unselected_workspace_reference")
		}
	}
	return nil
}
