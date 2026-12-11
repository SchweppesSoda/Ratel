package connection

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestPaseoOnlySourcesAndScope(t *testing.T) {
	const id = "a7bc7a56-0f98-47bc-9815-08027a846521"
	if !paseoRecordPath("agents/"+id+".json", id) || !paseoRecordPath("agents/work/"+id+".json", id) {
		t.Fatal("ordinary exact registry records were rejected")
	}
	for _, s := range []string{"agents/../" + id + ".json", "agents/w/other/" + id + ".json", "agents//" + id + ".json", "agents/" + id + ".json.bak", "./agents/" + id + ".json"} {
		if paseoRecordPath(s, id) {
			t.Fatalf("unproven registry path %q", s)
		}
	}
	for _, k := range []string{"all_projects", "engine", "paseo_bindings", "magpie_bindings", "t3code_only", "recover_joint_reservations"} {
		if e := checkPaseoOptions(map[string][]string{k: {"true"}}, "apply"); e == nil {
			t.Fatal(k)
		}
	}
	if runtime.GOOS != "windows" {
		return
	}
	root := t.TempDir()
	root, e := legacy.PhysicalPath(root)
	if e != nil {
		t.Fatal(e)
	}
	install, e := paseoInstall()
	if e != nil {
		t.Fatal(e)
	}
	ev := doc{"schema_version": paseoEvidence, "root": root, "root_identity": []int{1, 2}, "server_id": "srv_fixture", "agent_id": id, "provider": "antigravity", "record_path": "agents/" + id + ".json", "record_sha256": strings.Repeat("a", 64), "install": install, "runtime": []any{}, "version": "0.20.2"}
	parts := []doc{}
	for _, f := range []string{"Paseo.exe", paseoArchive, paseoRunner} {
		parts = append(parts, doc{"path": f, "identity": []int{1, 2}, "size": 30, "mode": 438, "mtime_ns": 777, "sha256": strings.Repeat("a", 64)})
	}
	ev["runtime"] = parts
	const oid = "paseo-test-approval"
	p := paseoParent(ev, oid, filepath.Join(root, "frozen.json"))
	data, e := legacy.CanonicalJSON(p)
	if e != nil {
		t.Fatal(e)
	}
	normalized, e := hostfs.DecodeJSON(data)
	if e != nil {
		t.Fatal(e)
	}
	parent := obj(normalized)
	a, e := paseoBind(parent)
	if e != nil || a.root != root || a.childID != oid+"-1" {
		t.Fatalf("ordinary frozen scope %v", e)
	}
	parent["child_batches"].([]any)[0].(doc)["action_ids"] = []string{"some_other_action"}
	if _, e = paseoBind(parent); e == nil {
		t.Fatal("changed child action list accepted")
	}
	parent = obj(normalized)
	parent["child_batches"] = p["child_batches"]
	obj(parent["scope"])["all_projects"] = true
	if _, e = paseoBind(parent); e == nil {
		t.Fatal("expanded parent selection accepted")
	}
	// Rehashed, malformed export from an untrusted reader. Array values in
	// place of two matching strings must fail closed without a Go panic.
	ev["schema_version"] = paseoFileEvidence
	ev["registry_file"] = doc{"identity": []int{1, 2}, "size": 30, "mode": 438, "mtime_ns": 1, "path": []string{id}, "sha256": []string{id}}
	ev["record_path"], ev["record_sha256"] = []string{id}, []string{id}
	data, e = legacy.CanonicalJSON(paseoParent(ev, oid, filepath.Join(root, "broken.json")))
	if e != nil {
		t.Fatal(e)
	}
	normalized, e = hostfs.DecodeJSON(data)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = paseoBind(obj(normalized)); e == nil {
		t.Fatal("malformed registry file proof accepted")
	}
	if e = os.Mkdir(filepath.Join(root, "agent-timelines"), 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = paseoRow(root, id); e == nil || e.Error() != "paseo_legacy_timeline_unqualified" {
		t.Fatalf("legacy timeline: %v", e)
	}
}
