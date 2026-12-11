package connection

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestFirstPaseoImportRequiresExactStatus(t *testing.T) {
	home := t.TempDir()
	executable := filepath.Join(t.TempDir(), "Paseo.exe")
	locator := doc{"pid": json.Number("41"), "serverId": "srv_fixture", "startedAt": "2026-01-01T00:00:00Z", "listen": "127.0.0.1:31001"}
	plan := doc{"profile": home, "executable": executable, "version": "0.20.2", "locator": locator, "bundled": true}
	reply := doc{"home": home, "daemonNode": executable, "daemonVersion": "0.20.2", "localDaemon": "running", "connectedDaemon": "reachable"}
	for name, value := range locator {
		reply[name] = value
	}
	if !exactPaseoDaemon(plan, reply) || !missingPaseoRegistry(plan) {
		t.Fatal("failed to qualify the temporary profile and exact local daemon")
	}
	for key, value := range (doc{
		"home": t.TempDir(), "daemonNode": filepath.Join(t.TempDir(), "Paseo.exe"), "daemonVersion": "different",
		"localDaemon": "stopped", "connectedDaemon": "unreachable", "serverId": "srv_other",
		"pid": json.Number("42"), "startedAt": "2026-01-02T00:00:00Z", "listen": "127.0.0.1:31002",
	}) {
		original := reply[key]
		reply[key] = value
		if exactPaseoDaemon(plan, reply) {
			t.Errorf("accepted a changed %s", key)
		}
		reply[key] = original
	}
	plan["bundled"] = false
	if missingPaseoRegistry(plan) {
		t.Fatal("accepted an unbundled runtime for first import")
	}
}
