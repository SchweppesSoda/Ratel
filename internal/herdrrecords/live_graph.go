package herdrrecords

import (
	"encoding/json"
	"math"
)

type liveGraph struct {
	refs   []observation
	states []doc
	counts map[string]int
	errors []string
}

func protocolVersion(row doc, kind string) (string, string) {
	n, ok := unsigned(row["protocol"], 64)
	if row["type"] != kind || !ok || n != 22 {
		return "", "live_protocol_unsupported"
	}
	if !boundedText(row["version"], 128) {
		return "", "live_version_invalid"
	}
	return text(row["version"]), ""
}
func checkStatus(row doc) string {
	switch text(row["agent_status"]) {
	case "idle", "working", "blocked", "done", "unknown":
	default:
		return "live_agent_status_invalid"
	}
	if _, ok := row["focused"].(bool); !ok {
		return "live_focus_invalid"
	}
	return ""
}
func rowList(raw any) ([]doc, string) {
	a, ok := list(raw)
	if !ok {
		return nil, "live_collection_invalid"
	}
	out := make([]doc, 0, len(a))
	for _, v := range a {
		m, ok := v.(doc)
		if !ok {
			return nil, "live_collection_invalid"
		}
		out = append(out, m)
	}
	return out, ""
}
func rowIndex(rows []doc, k string) (map[string]doc, string) {
	index := map[string]doc{}
	for _, row := range rows {
		if !boundedText(row[k], 512) {
			return nil, "live_metadata_field_invalid"
		}
		id := text(row[k])
		if _, dup := index[id]; dup {
			return nil, "live_duplicate_identity"
		}
		index[id] = row
	}
	return index, ""
}
func numerical(m doc, fields ...string) bool {
	for _, f := range fields {
		if _, ok := unsigned(m[f], 64); !ok {
			return false
		}
	}
	return true
}
func coordinates(v any) string {
	m, ok := v.(doc)
	if !ok {
		return "live_layout_geometry_invalid"
	}
	for _, k := range []string{"x", "y", "width", "height"} {
		if _, ok := unsigned(m[k], 16); !ok {
			return "live_metadata_field_invalid"
		}
	}
	return ""
}
func valueKey(o observation) [4]string { return [4]string{o.source, o.agent, o.kind, o.value} }
func (g *liveGraph) qualify(s doc) string {
	all := map[string][]doc{}
	for _, k := range []string{"workspaces", "tabs", "panes", "layouts", "agents"} {
		rows, code := rowList(s[k])
		if code != "" {
			return code
		}
		all[k] = rows
	}
	for k, v := range all {
		g.counts[k] = len(v)
	}
	ws, code := rowIndex(all["workspaces"], "workspace_id")
	if code != "" {
		return code
	}
	tabs, code := rowIndex(all["tabs"], "tab_id")
	if code != "" {
		return code
	}
	panes, code := rowIndex(all["panes"], "pane_id")
	if code != "" {
		return code
	}
	for _, w := range all["workspaces"] {
		if c := checkStatus(w); c != "" {
			return c
		}
		if !numerical(w, "number", "pane_count", "tab_count") || !boundedText(w["active_tab_id"], 512) {
			return "live_metadata_field_invalid"
		}
		t := tabs[text(w["active_tab_id"])]
		if t == nil || t["workspace_id"] != w["workspace_id"] {
			return "live_workspace_tab_mismatch"
		}
	}
	for _, t := range all["tabs"] {
		if c := checkStatus(t); c != "" {
			return c
		}
		if !numerical(t, "number", "pane_count") || !boundedText(t["workspace_id"], 512) {
			return "live_metadata_field_invalid"
		}
		if ws[text(t["workspace_id"])] == nil {
			return "live_tab_workspace_missing"
		}
	}
	for _, pair := range []struct {
		k   string
		idx map[string]doc
	}{{"focused_workspace_id", ws}, {"focused_tab_id", tabs}, {"focused_pane_id", panes}} {
		if v := s[pair.k]; v != nil {
			if !boundedText(v, 512) {
				return "live_metadata_field_invalid"
			}
			if pair.idx[text(v)] == nil {
				return "live_focused_identity_missing"
			}
		}
	}
	terminalIDs := map[string]bool{}
	tabPanes := map[string]map[string]bool{}
	paneRefs := map[string][4]string{}
	for _, p := range all["panes"] {
		for _, k := range []string{"workspace_id", "tab_id", "terminal_id"} {
			if !boundedText(p[k], 512) {
				return "live_metadata_field_invalid"
			}
		}
		w, t, id, term := text(p["workspace_id"]), text(p["tab_id"]), text(p["pane_id"]), text(p["terminal_id"])
		if ws[w] == nil || tabs[t] == nil || tabs[t]["workspace_id"] != w || terminalIDs[term] {
			return "live_pane_identity_mismatch"
		}
		terminalIDs[term] = true
		if c := checkStatus(p); c != "" {
			return c
		}
		if !numerical(p, "revision") {
			return "live_metadata_field_invalid"
		}
		if tabPanes[t] == nil {
			tabPanes[t] = map[string]bool{}
		}
		tabPanes[t][id] = true
		g.states = append(g.states, doc{"workspace_id": w, "tab_id": t, "pane_id": id, "agent_status": p["agent_status"]})
		if raw := p["agent_session"]; raw != nil {
			obs, c := readAgent(raw, "live/workspaces/"+w+"/tabs/"+t+"/panes/"+id+"/agent_session")
			if c != "" {
				return "live_metadata_field_invalid"
			}
			g.refs = append(g.refs, obs)
			paneRefs[id] = valueKey(obs)
			if !obs.supported {
				g.errors = unique(g.errors, "live_agent_session_unsupported")
			}
		}
	}
	if _, code = rowIndex(all["agents"], "terminal_id"); code != "" {
		return code
	}
	agentPanes := map[string]bool{}
	for _, a := range all["agents"] {
		if !boundedText(a["pane_id"], 512) {
			return "live_metadata_field_invalid"
		}
		id, term := text(a["pane_id"]), text(a["terminal_id"])
		p := panes[id]
		if p == nil || p["terminal_id"] != term || agentPanes[id] || text(a["workspace_id"]) != text(p["workspace_id"]) || text(a["tab_id"]) != text(p["tab_id"]) {
			return "live_agent_pane_mismatch"
		}
		agentPanes[id] = true
		if c := checkStatus(a); c != "" {
			return c
		}
		if !numerical(a, "revision") {
			return "live_metadata_field_invalid"
		}
		if _, ok := a["state_change_seq"]; ok && !numerical(a, "state_change_seq") {
			return "live_metadata_field_invalid"
		}
		prior, had := paneRefs[id]
		if raw := a["agent_session"]; raw != nil {
			obs, c := readAgent(raw, "live/agents/"+term+"/agent_session")
			if c != "" {
				return "live_metadata_field_invalid"
			}
			if !had || prior != valueKey(obs) {
				g.refs = append(g.refs, obs)
				g.errors = unique(g.errors, "live_agent_reference_conflict")
			}
			if !obs.supported {
				g.errors = unique(g.errors, "live_agent_session_unsupported")
			}
		} else if had {
			g.errors = unique(g.errors, "live_agent_reference_conflict")
		}
	}
	for id, p := range panes {
		if p["agent"] != nil && !agentPanes[id] {
			g.errors = unique(g.errors, "live_agent_coverage_incomplete")
		}
	}
	workspaceTabCount, workspacePaneCount := map[string]int{}, map[string]int{}
	for _, t := range all["tabs"] {
		id, w := text(t["tab_id"]), text(t["workspace_id"])
		n, _ := unsigned(t["pane_count"], 64)
		if n != uint64(len(tabPanes[id])) {
			g.errors = unique(g.errors, "live_pane_coverage_incomplete")
		}
		workspaceTabCount[w]++
		workspacePaneCount[w] += len(tabPanes[id])
	}
	for _, w := range all["workspaces"] {
		id := text(w["workspace_id"])
		nt, _ := unsigned(w["tab_count"], 64)
		np, _ := unsigned(w["pane_count"], 64)
		if nt != uint64(workspaceTabCount[id]) {
			g.errors = unique(g.errors, "live_tab_coverage_incomplete")
		}
		if np != uint64(workspacePaneCount[id]) {
			g.errors = unique(g.errors, "live_workspace_pane_coverage_incomplete")
		}
	}
	layouts := map[string]bool{}
	for _, l := range all["layouts"] {
		if !boundedText(l["tab_id"], 512) || !boundedText(l["workspace_id"], 512) {
			return "live_metadata_field_invalid"
		}
		t, w := text(l["tab_id"]), text(l["workspace_id"])
		_, zoom := l["zoomed"].(bool)
		if tabs[t] == nil || tabs[t]["workspace_id"] != w || layouts[t] || !zoom {
			return "live_layout_identity_mismatch"
		}
		layouts[t] = true
		if c := coordinates(l["area"]); c != "" {
			return c
		}
		rows, c := rowList(l["panes"])
		if c != "" {
			return c
		}
		lp, c := rowIndex(rows, "pane_id")
		if c != "" {
			return c
		}
		for _, pane := range rows {
			id := text(pane["pane_id"])
			_, focus := pane["focused"].(bool)
			if panes[id] == nil || panes[id]["tab_id"] != t || !focus {
				return "live_layout_pane_mismatch"
			}
			if c := coordinates(pane["rect"]); c != "" {
				return c
			}
		}
		if len(lp) != len(tabPanes[t]) {
			g.errors = unique(g.errors, "live_layout_pane_coverage_incomplete")
		}
		if !boundedText(l["focused_pane_id"], 512) {
			return "live_metadata_field_invalid"
		}
		if lp[text(l["focused_pane_id"])] == nil {
			return "live_layout_focus_missing"
		}
		rows, c = rowList(l["splits"])
		if c != "" {
			return c
		}
		if _, c = rowIndex(rows, "id"); c != "" {
			return c
		}
		for _, split := range rows {
			dir := text(split["direction"])
			ratio, ok := split["ratio"].(json.Number)
			if dir != "right" && dir != "down" || !ok {
				return "live_layout_geometry_invalid"
			}
			v, e := ratio.Float64()
			if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 3.4028235e38 {
				return "live_layout_geometry_invalid"
			}
			if c := coordinates(split["rect"]); c != "" {
				return c
			}
		}
	}
	if len(layouts) != len(tabs) {
		g.errors = unique(g.errors, "live_layout_coverage_incomplete")
	}
	return ""
}
