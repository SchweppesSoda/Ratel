package connection

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

// PaseoAntigravityLaunch interprets the same provider declaration for
// binding preparation and for later reads of an exported manifest.
func PaseoAntigravityLaunch(provider map[string]any, row paseo.Row) (string, string, error) {
	if provider["extends"] != nil {
		return "", "", code("antigravity_cli_provider_implementation_unqualified")
	}
	command, _ := provider["command"].([]any)
	if len(command) < 1 || len(command) > 3 ||
		len(command) > 1 && command[1] != "acp" || len(command) > 2 && command[2] != "--disable-telemetry" {
		return "", "", code("antigravity_cli_provider_command_unqualified")
	}
	if len(row.References) == 0 || row.OpaqueSession {
		return "", "", code("paseo_antigravity_handle_unqualified")
	}
	binary := hostfs.Local(str(command[0]))
	if binary == "" {
		return "", "", code("antigravity_cli_runtime_resolution_unproven")
	}
	const unknown = code("binding_antigravity_launch_evidence_required")
	env := map[string]string{}
	if raw, exists := provider["env"]; exists {
		add := func(name, value any) bool {
			key := strings.ToUpper(str(name))
			v, ok := value.(string)
			if _, dup := env[key]; dup || !ok || key == "" {
				return false
			}
			env[key] = v
			return true
		}
		switch x := raw.(type) {
		case doc:
			for k, v := range x {
				if !add(k, v) {
					return "", "", unknown
				}
			}
		case []any:
			for _, entry := range x {
				if !add(obj(entry)["name"], obj(entry)["value"]) {
					return "", "", unknown
				}
			}
		default:
			return "", "", unknown
		}
	}
	for k, v := range row.LaunchPaths {
		env[k] = v
	}
	home, supplied := env["USERPROFILE"]
	if !supplied {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", "", unknown
		}
	}
	home = hostfs.Local(home)
	selected := hostfs.NewProbe().Inspect(home, "Paseo Antigravity home", "dir")
	if selected.Status == "redirected" {
		return "", "", code("client_file_link_or_special")
	}
	if selected.Info == nil {
		return "", "", code("antigravity_cli_provider_selection_changed")
	}
	if env["HOME"] != "" {
		alias := hostfs.NewProbe().Inspect(env["HOME"], "Paseo HOME", "dir")
		if alias.Info == nil || !os.SameFile(selected.Info, alias.Info) {
			return "", "", code("antigravity_cli_launch_home_conflict")
		}
	}
	return binary, home, nil
}

// These observations live for a single read. None authorizes cleanup.
type paseoAntigravityProof struct {
	files    map[string]doc
	dirs     map[string][]any
	replicas map[string]string
	ids      map[string]map[string]bool
}

const agyUnverified = code("native_binding_unverified")

// A strict registry read stops on malformed plugin data. Use the inventory
// projection only to name the blocked agent, never to construct a binding.
func paseoAntigravityFailures(profile string, issue error) []doc {
	if issue.Error() != "paseo_antigravity_handle_unqualified" && issue.Error() != "paseo_metadata_shape_invalid" {
		return nil
	}
	rows, gaps := paseo.InventorySnapshot(profile)
	if len(gaps) > 0 {
		return nil
	}
	var failures []doc
	for _, row := range rows {
		if row.Provider != "antigravity" {
			continue
		}
		if row.OpaqueSession {
			failures = append(failures, doc{"agent_id": row.ID, "blocker_code": "antigravity_handle_unqualified"})
			continue
		}
		if row.Snapshot["launch_environment_present"] != true {
			continue
		}
		proof, raw, err := importObject(filepath.Dir(row.SourcePath), filepath.Base(row.SourcePath))
		if err != nil || proof["sha256"] != row.Snapshot["fingerprint"] {
			return nil
		}
		seen := map[string]bool{}
		for name := range obj(raw["launchEnv"]) {
			k := strings.ToUpper(name)
			if seen[k] {
				failures = append(failures, doc{"agent_id": row.ID, "blocker_code": agyUnverified.Error()})
				break
			}
			seen[k] = true
		}
	}
	return failures
}

func (p *paseoAntigravityProof) directory(path string) error {
	if _, seen := p.dirs[path]; seen {
		return nil
	}
	e, err := observe(path, "binding_directory", "dir")
	if err != nil {
		return agyUnverified
	}
	p.dirs[path] = e.identity()
	return nil
}

func (p *paseoAntigravityProof) file(path, digest string) error {
	proof, seen := p.files[path]
	if !seen {
		var err error
		proof, _, err = frozen(filepath.Dir(path), filepath.Base(path), 512<<20, false)
		if err != nil {
			return agyUnverified
		}
		p.files[path] = proof
	}
	if digest != "" && proof["sha256"] != digest {
		return agyUnverified
	}
	return nil
}

func collectPaseoAntigravity(profile, binary string, config, server []byte, rows []paseo.Row) (*paseoAntigravityProof, error) {
	if !slices.ContainsFunc(rows, func(r paseo.Row) bool { return r.Provider == "antigravity" }) {
		return nil, nil
	}
	p := &paseoAntigravityProof{files: map[string]doc{}, dirs: map[string][]any{}, replicas: map[string]string{}, ids: map[string]map[string]bool{}}
	if p.directory(profile) != nil || p.file(binary, "") != nil ||
		p.file(filepath.Join(profile, "server-id"), hash(server)) != nil ||
		config != nil && p.file(filepath.Join(profile, "config.json"), hash(config)) != nil {
		return nil, agyUnverified
	}
	for _, row := range rows {
		if p.file(row.SourcePath, str(row.Snapshot["fingerprint"])) != nil {
			return nil, agyUnverified
		}
	}
	return p, nil
}

func (p *paseoAntigravityProof) binding(r paseo.Row, provider doc) (doc, error) {
	binary, home, err := PaseoAntigravityLaunch(provider, r)
	if err != nil || !strings.EqualFold(filepath.Base(binary), "agy.exe") ||
		p.file(binary, "") != nil || p.files[binary]["sha256"] == hash(nil) {
		return nil, agyUnverified
	}
	parent := filepath.Join(home, ".gemini")
	root := filepath.Join(parent, "antigravity-cli")
	if p.directory(home) != nil || p.directory(parent) != nil || p.directory(root) != nil {
		return nil, agyUnverified
	}
	ids, known := p.ids[root]
	if !known {
		source := filepath.Join(root, "conversation_summaries.db")
		before, err := agy.ReplicaIdentity(source)
		if err != nil {
			return nil, agyUnverified
		}
		value, rc := agy.Records(map[string][]string{"antigravity_root": {root}})
		rows, ok := obj(value)["records"].([]doc)
		if rc != 0 || obj(value)["goal_status"] != "complete" || !ok {
			return nil, agyUnverified
		}
		ids = map[string]bool{}
		for _, item := range rows {
			ids[str(item["record_id"])] = true
		}
		p.replicas[source] = before
		p.ids[root] = ids
	}
	for _, h := range r.References {
		if h.Provider != "antigravity" || h.Kind != "id" || !ids[h.Value] {
			return nil, code("native_handle_not_in_configured_home")
		}
	}
	return doc{"agent_id": r.ID, "engine": "antigravity", "root": root,
		"native_layout": "cli", "cli_binary": binary, "cli_user_home": home}, nil
}

func (p *paseoAntigravityProof) recheck() error {
	for path, before := range p.replicas {
		current, err := agy.ReplicaIdentity(path)
		if err != nil || current != before {
			return code("paseo_antigravity_database_changed")
		}
	}
	for path, before := range p.files {
		current, _, err := frozen(filepath.Dir(path), filepath.Base(path), 512<<20, false)
		if err != nil || !reflect.DeepEqual(before, current) {
			return code("paseo_binding_source_changed")
		}
	}
	for path, before := range p.dirs {
		current, err := observe(path, "binding_directory", "dir")
		if err != nil || !reflect.DeepEqual(before, current.identity()) {
			return code("paseo_binding_directory_changed")
		}
	}
	return nil
}
