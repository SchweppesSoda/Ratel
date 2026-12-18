package connection

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const emptyRegistryFailure = code("paseo_import_empty_registry_unverified")

// Fresh Paseo daemons first publish agents/ when their first import succeeds.
// Only the already-authorized import may ask the frozen, bundled product about
// that missing registry. Verifying a saved plan stays a passive local read.
func missingPaseoRegistry(p doc) bool {
	profile := str(p["profile"])
	return p["bundled"] == true && hostfs.Local(profile) != "" &&
		hostfs.NewProbe().Inspect(filepath.Join(profile, "agents"), "Paseo registry", "dir").Status == "missing"
}

func emptyPaseoSources(p doc) (doc, error) {
	profile, exe := str(p["profile"]), str(p["executable"])
	home, err := dirID(profile)
	if err != nil || !equalJSON(home, p["profile_identity"]) || !missingPaseoRegistry(p) || filepath.Base(exe) != "Paseo.exe" {
		return nil, emptyRegistryFailure
	}
	id, err := readID(profile, "server-id", serverID)
	if err != nil || id != str(p["profile_id"]) {
		return nil, emptyRegistryFailure
	}
	loc, err := locator("paseo", profile, id)
	if err != nil || !equalJSON(loc, p["locator"]) {
		return nil, emptyRegistryFailure
	}
	stable := doc{}
	for _, name := range []string{"server-id", "paseo.pid", "config.json"} {
		proof, _, err := frozen(profile, name, 1<<20, false)
		if err != nil || name == "config.json" && !equalJSON(proof, p["settings"]) {
			return nil, emptyRegistryFailure
		}
		stable[name] = proof
	}
	return stable, nil
}

func verifyPaseoBundle(p doc) error {
	exe := str(p["executable"])
	parts := make([]doc, 0, 3)
	for _, name := range []string{filepath.Base(exe), paseoArchive, paseoRunner} {
		proof, _, err := frozen(filepath.Dir(exe), name, 512<<20, false)
		if err != nil {
			return emptyRegistryFailure
		}
		parts = append(parts, proof)
	}
	if !equalJSON(parts, p["runtime"]) {
		return emptyRegistryFailure
	}
	return nil
}

func exactPaseoDaemon(p, status doc) bool {
	if status == nil || status["localDaemon"] != "running" || status["connectedDaemon"] != "reachable" ||
		status["daemonVersion"] != p["version"] || !sameDir(str(status["home"]), str(p["profile"])) {
		return false
	}
	reported := hostfs.Local(str(status["daemonNode"]))
	expected := hostfs.Local(str(p["executable"]))
	if reported == "" || expected == "" || !(reported == expected || runtime.GOOS == "windows" && strings.EqualFold(reported, expected)) {
		return false
	}
	loc := obj(p["locator"])
	for _, k := range []string{"pid", "serverId", "startedAt", "listen"} {
		if !equalJSON(status[k], loc[k]) {
			return false
		}
	}
	return true
}

func confirmPaseoFirstImport(p doc) error {
	if !missingPaseoRegistry(p) {
		return emptyRegistryFailure
	}
	before, err := emptyPaseoSources(p)
	if err != nil || verifyPaseoBundle(p) != nil {
		return emptyRegistryFailure
	}
	// The normal product CLI gets its local credentials directly from the
	// explicit home. The importer does not inspect or expose those credentials.
	get := func(words ...string) (any, error) {
		args := append(slices.Clone(paseoArgs(p)), words...)
		args = append(args, "--home", str(p["profile"]), "--json")
		b, err := product(p, args, nil, 20)
		if err != nil {
			return nil, err
		}
		return hostfs.DecodeJSON(b)
	}
	status, err := get("daemon", "status")
	if err != nil || !exactPaseoDaemon(p, obj(status)) {
		return emptyRegistryFailure
	}
	result, err := get("ls", "--all", "--global")
	rows, ok := result.([]any)
	if err != nil || !ok || len(rows) != 0 {
		return emptyRegistryFailure
	}
	status, err = get("daemon", "status")
	if err != nil || !exactPaseoDaemon(p, obj(status)) {
		return emptyRegistryFailure
	}
	after, err := emptyPaseoSources(p)
	if err != nil || !equalJSON(before, after) || verifyPaseoBundle(p) != nil {
		return emptyRegistryFailure
	}
	return nil
}
