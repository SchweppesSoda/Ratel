package connection

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

//go:embed paseo_daemon_rpc.cjs
var paseoDaemonBridge string

const paseoDelete = "delete_paseo_daemon_agent"
const paseoEvidence = "larj.paseo-daemon-delete.v1"
const paseoFileEvidence = "larj.paseo-daemon-delete.v2"

var paseoDigest = regexp.MustCompile("^[a-f0-9]{64}$")

func paseoInstall() (string, error) {
	home, e := os.UserHomeDir()
	if runtime.GOOS != "windows" || e != nil || hostfs.Local(home) == "" {
		return "", code("paseo_windows_bundle_required")
	}
	return filepath.Join(home, "AppData", "Local", "Programs", "Paseo"), nil
}

func paseoProfile(raw string) (string, error) {
	if raw == "" {
		var provided bool
		raw, provided = os.LookupEnv("PASEO_HOME")
		if !provided {
			home, e := os.UserHomeDir()
			if e != nil {
				return "", e
			}
			raw = filepath.Join(home, ".paseo")
		} else if raw != "" && !filepath.IsAbs(raw) && filepath.VolumeName(raw) == "" && !strings.Contains(raw, "://") && !strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "\\") {
			var e error
			raw, e = filepath.Abs(raw)
			if e != nil {
				return "", code("paseo_profile_unverified")
			}
		}
	}
	if _, e := dirID(raw); e != nil {
		return "", code("paseo_profile_unverified")
	}
	return legacy.PhysicalPath(raw)
}

func paseoRow(root, id string) (*paseo.Row, error) {
	marker := hostfs.NewProbe().Inspect(filepath.Join(root, "agent-timelines"), "Paseo legacy timelines", "")
	if marker.Status != "missing" {
		return nil, code("paseo_legacy_timeline_unqualified")
	}
	rows, e := paseo.InventoryRows(root)
	if e != nil {
		return nil, code("paseo_registry_inventory_incomplete")
	}
	seen := map[string]bool{}
	var selected *paseo.Row
	for i := range rows {
		r := &rows[i]
		if seen[r.ID] {
			return nil, code("paseo_registry_identity_ambiguous")
		}
		seen[r.ID] = true
		if r.ID == id {
			selected = r
		}
	}
	return selected, nil
}

func paseoRecordPath(path, id string) bool {
	if strings.Contains(path, "\\") || !filepath.IsLocal(filepath.FromSlash(path)) {
		return false
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return (len(parts) == 2 || len(parts) == 3) && parts[0] == "agents" && parts[len(parts)-1] == id+".json"
}

func paseoBundle(install string) ([]doc, error) {
	var result []doc
	for _, name := range []string{"Paseo.exe", paseoArchive, paseoRunner} {
		proof, _, e := frozen(install, name, 512<<20, false)
		if e != nil {
			return nil, code("paseo_runtime_unverified")
		}
		result = append(result, proof)
	}
	return result, nil
}

// The receipt and the original approval name the same profile and standard
// installation. Never run an executable whose path came solely from the plan.
func paseoRPC(ev doc, verb string, timeout int) (bool, string, error) {
	fail := func(e error) (bool, string, error) { return false, "", e }
	if verb != "probe" {
		return fail(code("paseo_rpc_verb_invalid"))
	}
	install, e := paseoInstall()
	if e != nil || install != str(ev["install"]) {
		return fail(code("paseo_runtime_location_changed"))
	}
	root := str(ev["root"])
	if hostfs.Local(root) == "" {
		return fail(code("paseo_profile_unverified"))
	}
	release, e := hostfs.FenceDirectory(root)
	if e != nil {
		return fail(code("paseo_profile_unverified"))
	}
	defer release()
	for _, pair := range [][2]string{{install, "Paseo.exe"}, {install, paseoArchive}, {install, paseoRunner}, {root, "server-id"}, {root, "paseo.pid"}} {
		path := filepath.Join(pair[0], filepath.FromSlash(pair[1]))
		drop, e := hostfs.FenceDirectory(filepath.Dir(path))
		if e != nil {
			return fail(code("paseo_frozen_identity_changed"))
		}
		defer drop()
		f, e := pinPaseoFile(path)
		if e != nil {
			return fail(code("paseo_frozen_identity_changed"))
		}
		defer f.Close()
		got, e := f.Stat()
		known := hostfs.NewProbe().Inspect(path, "Paseo frozen file", "file")
		if e != nil || known.Info == nil || !os.SameFile(known.Info, got) {
			return fail(code("paseo_frozen_identity_changed"))
		}
	}
	rootID, e := dirID(root)
	if e != nil || !equalJSON(rootID, ev["root_identity"]) {
		return fail(code("paseo_frozen_identity_changed"))
	}
	server, e := readID(root, "server-id", serverID)
	if e != nil || server != ev["server_id"] {
		return fail(code("paseo_frozen_identity_changed"))
	}
	parts, e := paseoBundle(install)
	if e != nil || !equalJSON(parts, ev["runtime"]) {
		return fail(code("paseo_frozen_identity_changed"))
	}
	loc, e := locator("paseo", root, server)
	if e != nil {
		return fail(code("paseo_local_daemon_unproven"))
	}
	req, e := json.Marshal(doc{"root": root, "server_id": server, "endpoint": loc["listen"], "provider": ev["provider"], "agent_id": ev["agent_id"], "version": ev["version"], "verb": verb, "record_path": ev["record_path"], "record_sha256": ev["record_sha256"]})
	if e != nil {
		return fail(e)
	}
	p := doc{"executable": filepath.Join(install, "Paseo.exe"), "profile": root, "bundled": true, "target": "paseo"}
	// Passing the embedded script as a direct argv entry leaves no mutable
	// script name to race and never involves a shell.
	raw, e := product(p, []string{"--disable-warning=DEP0040", "--eval", paseoDaemonBridge, "--", filepath.Join(install, filepath.FromSlash(paseoArchive))}, req, timeout)
	if e != nil {
		return fail(code("paseo_daemon_rpc_unverified"))
	}
	parsed, e := hostfs.DecodeJSON(raw)
	reply := obj(parsed)
	present, ok := reply["present"].(bool)
	version := str(reply["version"])
	if e != nil || !ok || !textVersion(version) || ev["version"] != nil && ev["version"] != version {
		return fail(code("paseo_daemon_rpc_unverified"))
	}
	return present, version, nil
}

func freezePaseo(root, id string, timeout int) (doc, error) {
	if !uuid.MatchString(id) {
		return nil, code("paseo_full_uuid_required")
	}
	identity, e := dirID(root)
	if e != nil {
		return nil, e
	}
	row, e := paseoRow(root, id)
	if e != nil {
		return nil, e
	}
	if row == nil {
		return nil, code("paseo_exact_agent_not_found")
	}
	rel, e := filepath.Rel(root, row.SourcePath)
	rel = filepath.ToSlash(rel)
	if e != nil || !paseoRecordPath(rel, id) {
		return nil, code("paseo_registry_filename_mismatch")
	}
	install, e := paseoInstall()
	if e != nil {
		return nil, e
	}
	bundle, e := paseoBundle(install)
	if e != nil {
		return nil, e
	}
	server, e := readID(root, "server-id", serverID)
	if e != nil {
		return nil, code("paseo_server_id_invalid")
	}
	registry, _, e := frozen(root, rel, 4<<20, false)
	if e != nil || registry["sha256"] != row.Snapshot["fingerprint"] {
		return nil, code("paseo_registry_file_changed")
	}
	ev := doc{"schema_version": paseoFileEvidence, "root": root, "root_identity": identity, "server_id": server, "agent_id": id, "provider": row.Provider, "record_path": rel, "record_sha256": row.Snapshot["fingerprint"], "registry_file": registry, "install": install, "runtime": bundle}
	found, version, e := paseoRPC(ev, "probe", timeout)
	if e != nil {
		return nil, e
	}
	if !found {
		return nil, code("paseo_daemon_agent_not_found")
	}
	ev["version"] = version
	if e = paseoPresent(ev); e != nil {
		return nil, e
	}
	return ev, nil
}

func paseoPresent(ev doc) error {
	root, id := str(ev["root"]), str(ev["agent_id"])
	row, e := paseoRow(root, id)
	if e != nil {
		return e
	}
	if row == nil || row.Provider != ev["provider"] || row.Snapshot["fingerprint"] != ev["record_sha256"] || row.SourcePath != filepath.Join(root, filepath.FromSlash(str(ev["record_path"]))) {
		return code("paseo_approved_agent_changed")
	}
	if ev["schema_version"] == paseoFileEvidence {
		current, _, err := frozen(root, str(ev["record_path"]), 4<<20, false)
		if err != nil || !equalJSON(current, ev["registry_file"]) {
			return code("paseo_registry_file_identity_changed")
		}
	}
	return nil
}

func paseoAbsent(ev doc, timeout int) error {
	present, _, e := paseoRPC(ev, "probe", timeout)
	if e != nil {
		return e
	}
	row, e := paseoRow(str(ev["root"]), str(ev["agent_id"]))
	if e != nil {
		return e
	}
	path := filepath.Join(str(ev["root"]), filepath.FromSlash(str(ev["record_path"])))
	if present || row != nil || hostfs.NewProbe().Inspect(path, "Paseo registry", "").Status != "missing" {
		return code("paseo_daemon_delete_after_unverified")
	}
	return nil
}
