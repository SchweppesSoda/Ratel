package frontrecords

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

type paseoJointScope struct {
	engine, binary, agentHome, sessionPath string
	nativeID, configHash, desktop          string
}

func paseoJointEngine(w doc) string {
	// The original Codex witnesses predate the provider field.
	if _, present := w["engine"]; !present {
		return "codex"
	}
	return text(w["engine"])
}

// Only the frontend runtimes get exclusive leases. The native writer may
// need to start its own pinned executable while Paseo is locked.
func (j *paseoJointScope) bind(m *explicitManifest, selected string) error {
	if len(m.desktops) != 0 {
		return errors.New("paseo_joint_desktop_replica_unqualified")
	}
	store, bound := m.stores[selected]
	if !bound || store.engine != j.engine {
		return errors.New("paseo_joint_provider_binding_changed")
	}
	data, e := ordinaryBytes(m.path, 1<<20)
	if e != nil || sha(data) != m.digest {
		return errors.New("binding_manifest_changed")
	}
	v, e := hostfs.DecodeJSON(data)
	if e != nil {
		return e
	}
	manifest := obj(v)
	if m.runtimes, e = boundPaths(manifest["runtime_binaries"], true); e != nil {
		return e
	}
	switch j.engine {
	case "pi":
		j.agentHome = store.agent
	case "antigravity":
		row := m.agy.rows[selected]
		j.agentHome = text(row["cli_user_home"])
		if j.binary == "" {
			j.binary = text(row["cli_binary"])
		}
	}
	if j.agentHome != "" {
		if hostfs.NewProbe().Inspect(j.agentHome, "provider home", "dir").Info == nil {
			return errors.New("paseo_joint_provider_home_unavailable")
		}
		if j.agentHome, e = legacy.PhysicalPath(j.agentHome); e != nil {
			return e
		}
	}
	if j.binary != "" {
		if hostfs.NewProbe().Inspect(j.binary, "provider binary", "file").Info == nil {
			return errors.New("paseo_joint_provider_binary_unavailable")
		}
		if j.binary, e = legacy.PhysicalPath(j.binary); e != nil {
			return e
		}
	}
	for _, item := range array(manifest["native_stores"]) {
		row := obj(item)
		if b, declared := row["codex_binary"]; declared && (j.engine != "codex" || !paseoPhysicalMatch(text(b), j.binary, "file")) {
			return errors.New("paseo_joint_codex_binary_conflict")
		}
		if j.engine == "antigravity" && (!paseoPhysicalMatch(text(row["cli_binary"]), j.binary, "file") ||
			!paseoPhysicalMatch(text(row["cli_user_home"]), j.agentHome, "dir")) {
			return errors.New("paseo_joint_antigravity_binding_conflict")
		}
	}
	declaredRoot := m.root
	if m.root, e = legacy.PhysicalPath(declaredRoot); e != nil {
		return e
	}
	if m.root != declaredRoot {
		m.sourceIdentities[m.root] = m.sourceIdentities[declaredRoot]
		delete(m.sourceIdentities, declaredRoot)
	}
	m.ownerPath = filepath.Join(m.root, "server-id")
	if m.path, e = legacy.PhysicalPath(m.path); e != nil {
		return e
	}
	declared := m.runtimes
	m.runtimes = nil
	for _, bin := range declared {
		if hostfs.NewProbe().Inspect(bin, "Paseo runtime", "file").Info == nil {
			return errors.New("paseo_joint_runtime_unavailable")
		}
		path, e := legacy.PhysicalPath(bin)
		if e != nil {
			return e
		}
		if path == j.binary && j.engine == "antigravity" {
			continue
		}
		if path == j.binary || slices.Contains(m.runtimes, path) {
			return errors.New("paseo_joint_independent_runtime_required")
		}
		m.runtimes = append(m.runtimes, path)
	}
	return nil
}

func paseoPhysicalMatch(path, want, kind string) bool {
	if hostfs.NewProbe().Inspect(path, "Paseo binding", kind).Info == nil {
		return false
	}
	got, e := legacy.PhysicalPath(path)
	return e == nil && got == want
}

// A cold check after Pi has committed may no longer have a session header.
// The original plan already matched ID, cwd and path to that header. Check
// the same immutable registration and still resolve every retained header.
func (j *paseoJointScope) references(m *explicitManifest, rows []paseo.Row, selected string, after bool) (map[string][]doc, error) {
	if j == nil || j.engine != "pi" || after || j.sessionPath == "" || hostfs.NewProbe().Entry(j.sessionPath).Status != "missing" {
		return m.paseoReferences(rows)
	}
	others := make([]paseo.Row, 0, len(rows))
	matched := false
	for _, row := range rows {
		if row.ID != selected {
			others = append(others, row)
			continue
		}
		for _, h := range row.References {
			if h.Kind == "path" && h.Value == j.sessionPath {
				matched = true
			} else if h.Kind != "id" || h.Value != j.nativeID {
				return nil, errors.New("paseo_joint_pi_handle_changed")
			}
		}
	}
	if !matched {
		return nil, errors.New("paseo_joint_pi_handle_changed")
	}
	refs, e := m.paseoReferences(others)
	if e != nil {
		return nil, e
	}
	refs[selected] = []doc{{"native_id": j.nativeID, "native_record": doc{"path": j.sessionPath}}}
	return refs, nil
}

func (j *paseoJointScope) qualify(m *explicitManifest, rows []paseo.Row, refs map[string][]doc, selected string, after bool) error {
	root := m.stores[selected].root
	if j.agentHome != "" && (!outsideRoot(j.agentHome, m.root) || !outsideRoot(m.root, j.agentHome)) {
		return errors.New("paseo_joint_provider_home_overlaps_frontend")
	}
	// paseoReferences has already checked that all handles for an agent
	// identify a single record in the explicitly bound store.
	if !after {
		if len(refs[selected]) == 0 {
			return errors.New("paseo_joint_native_handle_required")
		}
		j.nativeID = text(refs[selected][0]["native_id"])
		if j.engine == "pi" {
			j.sessionPath = text(obj(refs[selected][0]["native_record"])["path"])
		}
	}
	if !offlineUUID.MatchString(j.nativeID) || j.engine == "pi" && (hostfs.Local(j.sessionPath) == "" || outsideRoot(j.sessionPath, root)) {
		return errors.New("paseo_joint_native_handle_required")
	}
	for id, handles := range refs {
		if id != selected && len(handles) > 0 && strings.EqualFold(text(handles[0]["native_id"]), j.nativeID) {
			return errors.New("paseo_joint_shared_native_handle")
		}
	}
	appdata := os.Getenv("APPDATA")
	if appdata == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return e
		}
		appdata = filepath.Join(home, "AppData", "Roaming")
	}
	j.desktop = filepath.Join(appdata, "Paseo", "IndexedDB", "paseo_app_0.indexeddb.leveldb")
	if hostfs.NewProbe().Inspect(j.desktop, "Paseo replica", "dir").Status != "missing" {
		return errors.New("paseo_joint_desktop_replica_unqualified")
	}
	config := filepath.Join(m.root, "config.json")
	if hostfs.NewProbe().Entry(config).Status != "missing" {
		data, e := ordinaryBytes(config, 1<<20)
		if e != nil {
			return e
		}
		j.configHash = sha(data)
		// The plugin binding has already validated the exact ACP command,
		// CLI home, executable and envelope in paseoLaunch.
		if j.engine != "antigravity" {
			if e = j.checkProvider(data, rows, root); e != nil {
				return e
			}
		}
	}
	if j.binary != "" && (!outsideRoot(j.binary, root) || !outsideRoot(j.binary, m.root)) {
		return errors.New("paseo_joint_provider_binary_overlaps_store")
	}
	return j.checkPaths(rows, root, nil)
}

func (j *paseoJointScope) checkProvider(data []byte, rows []paseo.Row, root string) error {
	value, e := hostfs.DecodeJSON(data)
	d := obj(value)
	if e != nil || d["version"] != json.Number("1") {
		return errors.New("paseo_config_unverified")
	}
	for _, key := range []string{"agents", "providers", j.engine} {
		nested, present := d[key]
		if !present {
			return nil
		}
		if d = obj(nested); d == nil {
			return errors.New("paseo_config_unverified")
		}
	}
	if _, inherited := d["extends"]; inherited {
		return errors.New("paseo_joint_provider_implementation_unverified")
	}
	if raw, given := d["command"]; given {
		args := array(raw)
		if len(args) != 1 || hostfs.Local(text(args[0])) == "" {
			return errors.New("paseo_joint_provider_command_unverified")
		}
		if j.binary == "" {
			j.binary, e = legacy.PhysicalPath(text(args[0]))
			if e != nil {
				return e
			}
		}
		if !paseoPhysicalMatch(text(args[0]), j.binary, "file") {
			return errors.New("paseo_joint_provider_binary_conflict")
		}
	}
	env, given := d["env"]
	if given && obj(env) == nil {
		return errors.New("paseo_joint_provider_environment_unverified")
	}
	paths := map[string]string{}
	for key, v := range obj(env) {
		key = strings.ToUpper(key)
		if _, dup := paths[key]; dup || key == "" {
			return errors.New("paseo_joint_provider_environment_unverified")
		}
		s, ok := v.(string)
		if !ok {
			return errors.New("paseo_joint_provider_environment_unverified")
		}
		paths[key] = s
	}
	return j.checkPaths(rows, root, paths)
}

func (j *paseoJointScope) checkPaths(rows []paseo.Row, root string, config map[string]string) error {
	expected := map[string]map[string]string{
		"codex":  {"CODEX_HOME": root},
		"claude": {"CLAUDE_CONFIG_DIR": root},
		"pi":     {"PI_CODING_AGENT_DIR": j.agentHome, "PI_CODING_AGENT_SESSION_DIR": root},
	}
	for name, want := range expected[j.engine] {
		for _, row := range rows {
			path, supplied := row.LaunchPaths[name]
			if !supplied {
				path, supplied = config[name]
			}
			if supplied && (hostfs.Local(path) == "" || !paseoPhysicalMatch(path, want, "dir")) {
				return errors.New("paseo_joint_provider_home_conflict")
			}
		}
	}
	return nil
}

func (j *paseoJointScope) describe(w doc) {
	id, root := text(w["selected"]), text(w["profile"])
	w["record_ids"] = []string{id}
	w["native_ids"] = []any{j.nativeID}
	w["native_root"] = w["native"]
	if j.engine != "codex" {
		w["engine"] = j.engine
	}
	if j.binary != "" {
		w[j.engine+"_bin"] = j.binary
	}
	if j.engine == "pi" {
		w["pi_agent_dir"], w["pi_session_dir"], w["session_path"] = j.agentHome, w["native"], j.sessionPath
	}
	if j.engine == "antigravity" {
		w["cli_user_home"] = j.agentHome
	}
	w["absent_desktop_replica"] = j.desktop
	w["actions"] = []doc{{"kind": "delete_paseo_frontend", "action_id": "paseo-registry:" + id, "path": filepath.Join(root, "agents", id+".json")}}
	w["approved_directory_metadata"] = paseoApprovedDirectories(root)
}

// PaseoJointPlan observes the bound frontend without creating child journals.
func PaseoJointPlan(o map[string][]string) (map[string]any, error) {
	engine := last(o, "engine")
	if last(o, "client") != "paseo" || !slices.Contains([]string{"codex", "claude", "pi", "antigravity"}, engine) {
		return nil, errors.New("paseo_joint_exact_provider_required")
	}
	for key, values := range o {
		if len(values) != 1 || !slices.Contains([]string{"paseo_bindings", "paseo_root", "client", "engine", "record_id", engine + "_bin"}, key) {
			return nil, errors.New("paseo_joint_exact_selector_required")
		}
	}
	binary := last(o, engine+"_bin")
	if (engine == "codex" || len(o[engine+"_bin"]) > 0) && hostfs.Local(binary) == "" {
		return nil, errors.New("paseo_joint_explicit_binary_required")
	}
	w, e := paseoWitness(o, last(o, "record_id"), false, &paseoJointScope{engine: engine, binary: binary})
	if e != nil {
		return nil, e
	}
	if hostfs.NewProbe().Entry(filepath.Join(text(w["profile"]), "paseo.pid")).Status != "missing" {
		return nil, errors.New("paseo_offline_existing_pid_record")
	}
	return w, nil
}

func paseoJointView(p doc, after bool) error {
	w := obj(p["proof"])
	id := text(w["selected"])
	engine := paseoJointEngine(w)
	j := &paseoJointScope{engine: engine, binary: text(w[engine+"_bin"]), sessionPath: text(w["session_path"])}
	o := options{"client": {"paseo"}, "paseo_bindings": {text(w["manifest"])}}
	want := w
	ids := array(w["native_ids"])
	if len(ids) != 1 {
		return errors.New("paseo_joint_native_handle_required")
	}
	j.nativeID = text(ids[0])
	if after {
		want = offlineAfter(w)
	}
	got, e := paseoWitness(o, id, after, j)
	if e != nil {
		return e
	}
	if !sameJSON(got, want) {
		return errors.New("paseo_joint_frozen_bindings_or_files_changed")
	}
	return nil
}

// PaseoJointFront runs inside the coordinator's authorized parent operation.
// Only a complete, verified native callback permits the frontend commit.
func PaseoJointFront(verb string, parent map[string]any, runNative func() error) (map[string]any, error) {
	if !slices.Contains([]string{"apply", "verify", "status"}, verb) || verb == "apply" && runNative == nil {
		return nil, errors.New("paseo_joint_invalid_operation")
	}
	id := text(parent["operation_id"])
	path, e := legacy.PlanLocation(id, "")
	if e != nil || parent["plan_path"] != path || !strings.HasPrefix(id, "joint-paseo-") {
		return nil, errors.New("paseo_joint_parent_identity_unverified")
	}
	stored, e := legacy.ReadPlan(path)
	if e != nil || !sameJSON(stored, parent) {
		return doc{"operation_id": id, "goal_status": "blocked", "modified": false, "mutation_started": false}, errors.New("paseo_joint_original_approval_changed")
	}
	p, ch, e := paseoJointChild(stored)
	if e != nil {
		return nil, e
	}
	return jointOfflineFront(verb, p, ch, paseoJointView, func(p doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return paseoTransaction(p, tx, mark, runNative)
	})
}

func paseoJointChild(parent doc) (doc, doc, error) {
	w := obj(parent["frontend"])
	selection := obj(parent["selection"])
	if !sameJSON(selection["client"], []string{"paseo"}) ||
		!sameJSON(selection["engine"], []string{paseoJointEngine(w)}) ||
		!sameJSON(selection["record_id"], w["record_ids"]) ||
		text(w["native_root"]) != text(w["native"]) {
		return nil, nil, errors.New("paseo_joint_selection_mismatch")
	}
	p := doc{"schema_version": offlineSchema, "operation_id": parent["operation_id"], "plan_sha256": parent["plan_sha256"], "proof": w,
		"scope": doc{"client": "paseo", "record_ids": w["record_ids"]}, "approved_directory_metadata": w["approved_directory_metadata"],
		"startup_lease": filepath.Join(text(w["profile"]), "paseo.pid")}
	ch, e := offlineChild(p)
	if e != nil {
		return nil, nil, e
	}
	ch["operation_id"] = text(parent["operation_id"]) + "-2"
	ch["parent_operation_id"] = parent["operation_id"]
	ch["plan_sha256"], e = legacy.PlanHash(ch)
	return p, ch, e
}
