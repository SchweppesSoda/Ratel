package frontrecords

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestBoundPaseoQualifiesOpaqueIDWithItsExplicitStore(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "frontend")
	dir := filepath.Join(profile, "agents")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(path string, v any) {
		t.Helper()
		raw, e := json.Marshal(v)
		if e == nil {
			e = os.WriteFile(path, raw, 0600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	owner := filepath.Join(profile, "server-id")
	if e := os.WriteFile(owner, []byte("server-one\n"), 0600); e != nil {
		t.Fatal(e)
	}
	stores := []doc{}
	for _, id := range []string{"a", "b"} {
		native := filepath.Join(root, id)
		if e := os.Mkdir(native, 0700); e != nil {
			t.Fatal(e)
		}
		write(filepath.Join(dir, id+".json"), doc{"id": id, "provider": "codex", "cwd": root, "createdAt": "2026-10-21", "updatedAt": "2026-10-21", "persistence": doc{"provider": "codex", "sessionId": "common-native-id"}})
		stores = append(stores, doc{"agent_id": id, "engine": "codex", "root": native})
	}
	path := filepath.Join(root, "bindings.json")
	m := doc{"schema_version": "larj.paseo-bindings.v1", "profile_root": profile, "server_id": "server-one", "native_stores": stores, "runtime_binaries": []string{filepath.Join(root, "launcher")}, "desktop_profiles": []doc{}}
	write(path, m)
	o := options{"client": {"paseo"}, "paseo_bindings": {path}}
	value, rc := Run([]string{"records"}, o)
	if rc != 0 {
		t.Fatal(value)
	}
	rows := value.(doc)["targets"].([]doc)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		ref := row["references"].([]doc)[0]
		record := obj(ref["native_record"])
		// A Windows temporary directory can have a separate physical spelling.
		expected, err := legacy.PhysicalPath(filepath.Join(root, text(row["record_id"])))
		if err != nil || record["record_id"] != "common-native-id" || obj(record["store"])["path"] != expected || ref["evidence_complete"] != true || row["cleanup_eligible"] != false {
			t.Fatal(row)
		}
	}
	o["paseo_root"] = []string{root}
	if _, rc = Run([]string{"records"}, o); rc == 0 {
		t.Fatal("different frontend root accepted")
	}
	delete(o, "paseo_root")
	o["record_id"] = []string{"a"}
	m["native_stores"] = stores[:1]
	write(path, m)
	value, rc = Run([]string{"records"}, o)
	if rc != 1 || obj(value.(doc)["error"])["message"] != "paseo_agent_native_root_unbound" {
		t.Fatal("selector masked an unbound neighbor", value)
	}
	m["native_stores"] = stores
	write(path, m)
	if e := os.WriteFile(owner, []byte("other-server\n"), 0600); e != nil {
		t.Fatal(e)
	}
	value, rc = Run([]string{"records"}, o)
	if rc != 1 || obj(value.(doc)["error"])["message"] != "paseo_binding_server_id_changed" {
		t.Fatal("changed server owner accepted", value)
	}
}
