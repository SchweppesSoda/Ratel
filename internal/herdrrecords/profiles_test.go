package herdrrecords

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeKeepsEachRawLocatorAndSharesPersistedEvidence(t *testing.T) {
	root := t.TempDir()
	content := []byte(`{"version":3,"workspaces":[{"identity_cwd":"/project","tabs":[{"layout":{"Pane":0},"panes":{"0":{"cwd":"/project","agent_session":{"source":"herdr:pi","agent":"pi","kind":"id","value":"shared"}}},"zoomed":false}]}],"active":0,"selected":0}`)
	if err := os.WriteFile(filepath.Join(root, "session.json"), content, 0600); err != nil {
		t.Fatal(err)
	}
	alias := root + string(filepath.Separator) + "."
	v, rc := Run(map[string][]string{"herdr_root": {root, alias, root}, "inspect_clients": {"true"}})
	d := v.(doc)
	if rc != 1 || d["count"] != 1 || len(d["errors"].([]doc)) != 2 {
		t.Fatal(d)
	}
	owners := d["client_ownership"].([]doc)
	if len(owners) != 2 {
		t.Fatalf("got %d runtime observations", len(owners))
	}
	for i, raw := range []string{root, alias} {
		session := owners[i]["sessions"].([]doc)[0]
		if session["endpoint"] != rawJoin(raw, "herdr.sock") || session["server_active"] != nil || owners[i]["coverage_complete"] != false {
			t.Fatalf("unexpected owner for %q: %v", raw, owners[i])
		}
	}
}
