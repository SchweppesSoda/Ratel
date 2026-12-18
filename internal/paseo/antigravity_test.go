package paseo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryDirectoryReplacement(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "agents")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	snapshot := func() registryDirectory {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		d, ok := registryDirectoryAt(dir, info)
		if !ok {
			t.Fatal("missing directory identity")
		}
		return d
	}
	original := snapshot()
	if snapshot() != original {
		t.Fatal("unchanged directory reported as different")
	}
	if err := os.Rename(dir, filepath.Join(root, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	fresh := snapshot()
	if fresh.device == original.device && fresh.file == original.file {
		t.Fatal("replacement directory accepted")
	}
}

func TestPluginEnvelopeBoundOnlyForInventory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "agents"), 0700); err != nil {
		t.Fatal(err)
	}
	const sid = "11111111-1111-4111-8111-111111111111"
	const handle = "plugin:{\"version\":1,\"data\":{\"sessionId\":\"" + sid + "\"}}"
	runtime := Doc{"provider": "antigravity", "sessionId": handle}
	metadata := Doc{"cwd": root, "pluginProviderPersistence": Doc{"version": 1, "data": Doc{"conversationId": sid}}}
	row := Doc{"id": "task", "provider": "antigravity", "createdAt": "t", "updatedAt": "t", "cwd": root,
		"persistence": Doc{"provider": "antigravity", "sessionId": handle, "metadata": metadata}, "runtimeInfo": runtime}
	save := func() {
		t.Helper()
		raw, err := json.Marshal(row)
		if err == nil {
			err = os.WriteFile(filepath.Join(root, "agents", "task.json"), raw, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	save()
	rows, err := BoundRegistry(root)
	if err != nil || len(rows) != 1 || len(rows[0].References) != 3 || rows[0].OpaqueSession {
		t.Fatalf("qualified plugin references: %v %v", rows, err)
	}
	for _, ref := range rows[0].References {
		if ref.Value != sid || ref.Provider != "antigravity" {
			t.Fatal(ref)
		}
	}
	ordinary, err := InventoryRows(root)
	if err != nil || len(ordinary) != 1 || !ordinary[0].OpaqueSession || len(ordinary[0].References) != 0 {
		t.Fatal("only the read-only plugin projection may expose these references")
	}
	for _, malformed := range []string{sid, "plugin:{\"version\":1,\"version\":1,\"data\":{\"sessionId\":\"" + sid + "\"}}",
		"plugin:{\"version\":1,\"data\":{\"conversationId\":\"22222222-2222-4222-8222-222222222222\"}}"} {
		runtime["sessionId"] = malformed
		save()
		if _, err := BoundRegistry(root); err == nil {
			t.Fatal("unqualified plugin accepted")
		}
		rows, issues := InventorySnapshot(root)
		if len(rows) != 1 || len(issues) != 0 || !rows[0].OpaqueSession || len(rows[0].References) != 0 {
			t.Fatal(rows, issues)
		}
	}
}
