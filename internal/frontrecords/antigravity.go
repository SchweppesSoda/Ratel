package frontrecords

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/connection"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

var unboundAntigravity = errors.New("binding_antigravity_launch_evidence_required")

// Retain only the launch inputs needed for this read. Nothing in this
// evidence grants a native or frontend write capability.
type agyEvidence struct {
	rows     map[string]doc
	settings doc
	files    map[string]doc
	dirs     map[string][]any
}

func (a *agyEvidence) directory(path string) error {
	if _, known := a.dirs[path]; known {
		return nil
	}
	id, ok := fileIdentity(path, "dir")
	if !ok {
		return unboundAntigravity
	}
	a.dirs[path] = id
	return nil
}

func (a *agyEvidence) check() error {
	for path, prior := range a.dirs {
		id, ok := fileIdentity(path, "dir")
		if !ok || !slicesEqualID(id, prior) {
			return unboundAntigravity
		}
	}
	for path, prior := range a.files {
		now, e := boundFile(path)
		if e != nil || !sameJSON(now, prior) {
			return unboundAntigravity
		}
	}
	return nil
}

func (m *explicitManifest) bindAntigravity(id string, row doc, store explicitStore, runtimes []string) error {
	t3 := m.client == "t3code"
	if m.agy.rows == nil {
		config, err := discoveryConfig(m.client, m.root)
		if err != nil || config["missing"] == true {
			return unboundAntigravity
		}
		raw, err := ordinaryBytes(text(config["path"]), 1<<20)
		if err != nil || sha(raw) != config["sha256"] {
			return unboundAntigravity
		}
		decoded, err := hostfs.DecodeJSON(raw)
		if err != nil || obj(decoded) == nil {
			return unboundAntigravity
		}
		m.discoveryConfig = config
		m.agy = agyEvidence{rows: map[string]doc{}, settings: obj(decoded), files: map[string]doc{}, dirs: map[string][]any{}}
	}
	if err := m.agy.directory(store.root); err != nil {
		return err
	}
	layout := text(row["native_layout"])
	var bins []string
	if t3 && !validID.MatchString(text(row["provider_instance_id"])) {
		return unboundAntigravity
	}
	if _, managed := row["acp_runtime_binaries"]; managed {
		if !t3 || !allowedFields(row, "thread_id", "engine", "root", "provider_instance_id", "acp_runtime_binaries") {
			return unboundAntigravity
		}
		var e error
		bins, e = boundPaths(row["acp_runtime_binaries"], true)
		if e != nil || len(bins) != 2 || filepath.Dir(bins[0]) != filepath.Dir(bins[1]) {
			return unboundAntigravity
		}
		names := []string{filepath.Base(bins[0]), filepath.Base(bins[1])}
		if !slices.Contains(names, "agy_acp_server.exe") || !slices.Contains(names, "localharness_external.exe") {
			return unboundAntigravity
		}
	} else {
		fields := []string{"engine", "root", "native_layout", "cli_binary", "cli_user_home"}
		if t3 {
			fields = append(fields, "thread_id", "provider_instance_id")
		} else {
			fields = append(fields, "agent_id")
		}
		if !allowedFields(row, fields...) || layout != "cli" && !(t3 && layout == "t3-instance-cli") {
			if t3 {
				return errors.New("t3code_binding_provider_fields_invalid")
			}
			return errors.New("antigravity_cli_binding_layout_unqualified")
		}
		home := hostfs.Local(text(row["cli_user_home"]))
		binary := hostfs.Local(text(row["cli_binary"]))
		if home == "" || !strings.EqualFold(filepath.Base(binary), "agy.exe") || m.agy.directory(home) != nil {
			return errors.New("antigravity_cli_binding_root_or_runtime_unproven")
		}
		if layout == "cli" {
			lexical := filepath.Join(home, ".gemini", "antigravity-cli")
			if e := m.agy.directory(lexical); e != nil {
				return errors.New("antigravity_cli_binding_root_or_runtime_unproven")
			}
			expected, e := legacy.PhysicalPath(lexical)
			if e != nil || expected != store.root {
				return errors.New("antigravity_cli_binding_root_or_runtime_unproven")
			}
		}
		bins = []string{binary}
	}
	for _, bin := range bins {
		if !slices.Contains(runtimes, bin) {
			return errors.New("antigravity_cli_binding_root_or_runtime_unproven")
		}
		if _, known := m.agy.files[bin]; known {
			continue
		}
		file, e := boundFile(bin)
		if e != nil || file["sha256"] == sha(nil) {
			return errors.New("antigravity_cli_runtime_file_unqualified")
		}
		m.agy.files[bin] = file
	}
	m.agy.rows[id] = row
	return nil
}

func (a *agyEvidence) paseoLaunch(r paseo.Row) error {
	config := a.settings
	provider := obj(obj(obj(config["agents"])["providers"])["antigravity"])
	if config["version"] != json.Number("1") {
		return errors.New("antigravity_cli_provider_config_unqualified")
	}
	binary, home, err := connection.PaseoAntigravityLaunch(provider, r)
	if err != nil {
		return err
	}
	row := a.rows[r.ID]
	sameLocation := func(path, field, kind string) bool {
		declared := hostfs.Local(text(row[field]))
		if path == declared {
			return true
		}
		left, ok := fileIdentity(path, kind)
		right, matched := fileIdentity(declared, kind)
		return ok && matched && slicesEqualID(left, right)
	}
	if !sameLocation(binary, "cli_binary", "file") || !sameLocation(home, "cli_user_home", "dir") {
		return errors.New("antigravity_cli_provider_selection_changed")
	}
	return nil
}
