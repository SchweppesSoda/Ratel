package herdrrecords

import (
	"encoding/json"
	"testing"
)

func TestLiveGraphRetainsObservationsBeforeInvalidAgent(t *testing.T) {
	n := json.Number("1")
	workspace := doc{"workspace_id": "w", "active_tab_id": "t", "number": n, "tab_count": n, "pane_count": n, "agent_status": "working", "focused": true}
	tab := doc{"workspace_id": "w", "tab_id": "t", "number": n, "pane_count": n, "agent_status": "working", "focused": true}
	pane := doc{"workspace_id": "w", "tab_id": "t", "pane_id": "p", "terminal_id": "term", "revision": n, "agent_status": "working", "focused": true, "agent_session": doc{"source": "herdr:codex", "agent": "codex", "kind": "id", "value": "sample"}}
	snapshot := doc{"workspaces": []any{workspace}, "tabs": []any{tab}, "panes": []any{pane}, "layouts": []any{}, "agents": []any{doc{"pane_id": "foreign", "terminal_id": "term"}}}
	graph := &liveGraph{counts: map[string]int{}}
	if code := graph.qualify(snapshot); code != "live_agent_pane_mismatch" {
		t.Fatalf("expected mismatched agent diagnostic, got %q", code)
	}
	if len(graph.refs) != 1 || graph.refs[0].value != "sample" || len(graph.states) != 1 || graph.counts["agents"] != 1 {
		t.Fatalf("lost observations collected before the mismatched agent: %+v", graph)
	}
}

func TestOriginalMarkerRejectsMalformedPIDAndEpoch(t *testing.T) {
	for _, marker := range []string{"1:0", "4294967295:" + maxEpoch} {
		if code := markerError([]byte(marker)); code != "" {
			t.Errorf("%q: %s", marker, code)
		}
	}
	for _, marker := range []string{"0:1", "4294967296:1", "1:-1", "1:2\n", "1:" + maxEpoch + "0", "2:3:4"} {
		if code := markerError([]byte(marker)); code != "live_marker_invalid" {
			t.Errorf("accepted invalid marker %q", marker)
		}
	}
}
