package herdrrecords

import (
	"encoding/json"
	"github.com/SchweppesSoda/Ratel/internal/refreport"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const encodedSnapshot = `{"version":3,"active":null,"selected":0,"workspaces":[{"identity_cwd":"cwd","tabs":[{"panes":{"12":{"cwd":"path","agent_session":{"source":"herdr:pi","agent":"pi","kind":"id","value":"十二"}},"0":{"cwd":"path","agent_session":{"source":"herdr:codex","agent":"codex","kind":"id","value":"zero"}},"8":{"cwd":"path","launch_argv":["MUST_STAY_PRIVATE"]}},"zoomed":false,"layout":{"Split":{"direction":"Vertical","ratio":0.3,"first":{"Pane":0},"second":{"Pane":12}}}}]},{"invalid":true}]}`

func TestIndependentPanesKeepWireOrderAndRedactArguments(t *testing.T) {
	items, codes := parse([]byte(encodedSnapshot))
	if len(items) != 2 || items[0].value != "十二" || items[1].value != "zero" || !slices.Equal(codes, []string{"snapshot_argv_restore_not_covered", "snapshot_text_invalid"}) {
		t.Fatalf("items=%+v codes=%v", items, codes)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(encodedSnapshot), 0600); err != nil {
		t.Fatal(err)
	}
	result, code := Run(map[string][]string{"herdr_root": {dir}})
	d := result.(doc)
	if code != 1 || d["count"] != 2 {
		t.Fatal(d)
	}
	for _, row := range d["records"].([]doc) {
		ref := row["references"].([]doc)[0]
		if ref["evidence_complete"] != false || row["cleanup_eligible"] != false || row["project_key"] != nil {
			t.Fatal(row)
		}
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "MUST_STAY_PRIVATE") {
		t.Fatal("projected a launch argument")
	}
}
func TestSnapshotShapeAndUnicodeEngine(t *testing.T) {
	variants := map[string]string{
		`{"version":3,"version":8}`: "snapshot_duplicate_field",
		`{"version":true}`:          "snapshot_version_unsupported",
		`{"version":3,"active":null,"selected":NaN,"workspaces":[]}`: "snapshot_json_invalid",
		`{"version":3,"active":null,"selected":-1,"workspaces":[]}`:  "snapshot_integer_invalid",
		`{"version":3,"selected":0,"workspaces":[]}`:                 "snapshot_active_missing",
		strings.ReplaceAll(encodedSnapshot, `"Pane":12`, `"Pane":0`): "snapshot_layout_invalid",
		strings.ReplaceAll(encodedSnapshot, `"Pane":12`, `"Pane":5`): "snapshot_layout_pane_missing",
		strings.ReplaceAll(encodedSnapshot, `"12":`, `"00":`):        "snapshot_panes_invalid",
	}
	for raw, want := range variants {
		_, codes := parse([]byte(raw))
		if len(codes) == 0 || codes[0] != want {
			t.Errorf("want %s got %v", want, codes)
		}
	}
	if refreport.EngineName("unsupported:Straße_Σς") != "unsupported:strasse-σσ" {
		t.Fatal("frozen engine policy case fold mismatch")
	}
}
func TestPlainSnapshotsCannotReadThroughNeighborHardlink(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "private")
	if err := os.WriteFile(secret, []byte(encodedSnapshot), 0600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "session.json")
	if err := os.Link(secret, dst); err != nil {
		t.Skipf("fixture hard link unavailable: %v", err)
	}
	items, codes, _ := snapshotFile(dst)
	if len(items) != 0 || !slices.Equal(codes, []string{"herdr_metadata_file_aliased"}) {
		t.Fatalf("aliased read: %d %v", len(items), codes)
	}
}
