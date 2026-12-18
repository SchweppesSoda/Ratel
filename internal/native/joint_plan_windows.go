package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Embedded stores must let the native client create its own files first.
// Seal the containing directory after verification, before taking the final
// provider leases. Cindy also shares the transaction for sibling leases
// when the native root is external and the profile is already sealed.
type JointCommit func(tx *hostfs.FileTransaction, seal func() error) error

// The frontend owns its writer lock and transaction. Only that transaction
// can call the provider, and only a proven provider receipt permits commit.
type JointAdapter struct {
	Providers map[string]JointProvider
	Plan      func(options) (doc, error)
	Front     func(verb string, plan doc, runNative func() error) (doc, error)
	FrontTx   func(verb string, plan doc, runNative JointCommit) (doc, error)
}

const jointWriter = "ratel.offline-codex-joint.v1"

func jointFields(client, engine string) string {
	fields := jointClientFields(client)
	if client == "cindy" && engine != "codex" {
		fields = "cindy_root cindy_db"
	}
	if fields == "" {
		return ""
	}
	switch engine {
	case "codex":
		if client == "cindy" {
			fields += " cindy_migration_backups cindy_orphans"
		}
		return fields + " codex_bin magpie_bindings"
	case "claude":
		return fields + " claude_config_dir claude_bin"
	case "pi":
		return fields + " pi_agent_dir pi_session_dir pi_bin"
	case "antigravity":
		return fields + " antigravity_root antigravity_bin"
	}
	return ""
}

func jointClientFields(client string) string {
	switch client {
	case "herdr":
		return "herdr_root herdr_bindings"
	case "orca":
		return "orca_root"
	case "native":
		return "codex_home"
	case "cindy":
		return "cindy_root cindy_db cindy_codex_home"
	case "paseo":
		return "paseo_root paseo_bindings"
	case "t3code":
		return "t3code_root t3code_bindings"
	}
	return ""
}

func jointSelection(o options, client string) (options, error) {
	engine := val(o, "engine")
	fields := jointFields(client, engine)
	if fields == "" || val(o, "client") != client || len(o["engine"]) != 1 || engine == "codex" && hostfs.Local(val(o, "codex_bin")) == "" || len(o["record_id"]) == 0 {
		return nil, errors.New("select explicit local frontend records, a single engine and its runtime binding")
	}
	selection := options{}
	for _, k := range strings.Fields("client engine record_id " + fields) {
		if len(o[k]) == 0 {
			continue
		}
		if k != "record_id" && len(o[k]) != 1 {
			return nil, errors.New("ambiguous joint selection")
		}
		selection[k] = slices.Clone(o[k])
	}
	seen := map[string]bool{}
	for _, id := range selection["record_id"] {
		if strings.TrimSpace(id) == "" || seen[id] {
			return nil, errors.New("select each exact record ID once")
		}
		seen[id] = true
	}
	return selection, nil
}

func jointApproval(selection options, f, companion doc) frontendApproval {
	scope := doc{"writer": jointWriterFor(selection), "selection": selection, "frontend": f}
	if companion != nil {
		scope["magpie_evidence"] = companion
	}
	return frontendApproval{val(selection, "client"), str(f["profile"]), hash(scope), nil}
}

func jointIDs(raw any) ([]string, error) {
	list, _ := raw.([]any)
	if len(list) == 0 {
		return nil, unproven
	}
	ids := make([]string, len(list))
	for i, v := range list {
		ids[i] = str(v)
		if ids[i] == "" {
			return nil, unproven
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func jointDocument(selection options, f doc, n nativeParent, companion doc) (doc, error) {
	client := val(selection, "client")
	id, path := str(n.doc["operation_id"]), str(n.doc["plan_path"])
	profile := str(f["profile"])
	nativeIDs, e := jointIDs(f["native_ids"])
	if e != nil || !slices.Equal(nativeIDs, n.members) || str(f["native_root"]) != n.proof.root || !strings.HasPrefix(id, "joint-"+client+"-") ||
		hostfs.Local(profile) == "" || client != "native" && legacy.PathSpelling(profile) == legacy.PathSpelling(n.proof.root) ||
		hostfs.Local(val(selection, "codex_bin")) != n.runtime["path"] || !slices.Equal(n.engines, selection["engine"]) {
		return nil, errors.New("frontend ownership differs from the approved native store, runtime or conversation tree")
	}
	if binary, supplied := f["codex_bin"]; supplied && legacy.PathSpelling(str(binary)) != legacy.PathSpelling(str(n.runtime["path"])) {
		return nil, errors.New("the bound and selected Codex executables differ")
	}
	stores, _ := n.doc["storages"].([]any)
	d, err := assembleJoint(selection, f, n.doc, n.batch, companion, stores, nativeIDs, id, path, n.doc["snapshot_id"])
	if err != nil || len(n.proof.vacant) == 0 {
		return d, err
	}
	if !n.proof.frontend.cindyJoint() && (client != "native" || profile != filepath.Join(n.proof.root, "sqlite")) {
		return nil, unproven
	}
	dirs, _ := d["approved_directory_metadata"].([]any)
	dirs = slices.Clone(dirs)
	for _, path := range keys(n.proof.vacant) {
		entry, _ := n.proof.vacant[path].(doc)
		clocks, _ := entry["approved_directory_metadata"].([]any)
		dirs = append(dirs, clocks...)
	}
	d["approved_directory_metadata"] = dirs
	d["plan_sha256"], err = legacy.PlanHash(d)
	return d, err
}

func assembleJoint(selection options, f, inner, nativeBatch, companion doc, stores []any, nativeIDs []string, id, path string, snapshot any) (doc, error) {
	client, profile := val(selection, "client"), str(f["profile"])
	records, e := jointIDs(f["record_ids"])
	chosen := slices.Clone(selection["record_id"])
	slices.Sort(chosen)
	if e != nil || !slices.Equal(chosen, records) {
		return nil, errors.New("the frontend proof does not cover the exact selected records")
	}
	frontActions, _ := f["actions"].([]any)
	if len(frontActions) == 0 {
		return nil, errors.New("missing frontend actions")
	}
	actions := slices.Clone(inner["actions"].([]any))
	seen := map[string]bool{}
	for _, item := range actions {
		action, _ := item.(doc)
		aid := str(action["action_id"])
		if aid == "" || seen[aid] || str(action["kind"]) == "" {
			return nil, unproven
		}
		seen[aid] = true
	}
	var aids []string
	for _, item := range frontActions {
		a, _ := item.(doc)
		aid := str(a["action_id"])
		if aid == "" || seen[aid] || str(a["kind"]) == "" {
			return nil, errors.New("missing or duplicate joint action")
		}
		aids = append(aids, aid)
		seen[aid] = true
		actions = append(actions, a)
	}
	store := "storage-" + sha([]byte(profile))[:16]
	family := str(frontActions[0].(doc)["kind"])
	if client == "native" {
		family = "delete_frontend_session"
	}
	batch := doc{"batch_id": store + ":" + family + ":" + profile, "child_operation_id": id + "-2", "storage_id": store,
		"mutation_family": family, "location": profile, "action_ids": aids, "action_count": len(aids), "depends_on": []string{id + "-1"}}
	scope := doc{"client": client, "engines": selection["engine"], "record_ids": selection["record_id"], "native_ids": nativeIDs, "all_projects": false, "projects": []string{}}
	if profile != f["native_root"] {
		stores = append(slices.Clone(stores), doc{"storage_id": store, "path": profile, "label": client, "scan_status": "ok", "errors": []string{}})
	}
	d := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "writer": jointWriterFor(selection), "operation_id": id, "plan_path": path,
		"selection": selection, "scope": scope, "frontend": f, "native_plan": inner, "actions": actions, "child_batches": []doc{nativeBatch, batch},
		"storages":    stores,
		"goal_status": "ready", "blockers": []doc{}, "counts": doc{"action_count": len(actions), "batch_count": 2, "blocked_count": 0},
		"related_stores": inner["related_stores"], "snapshot_id": "snapshot:v1:" + hash([]any{snapshot, jointApproval(selection, f, companion).digest})}
	if dirs, ok := f["approved_directory_metadata"]; ok {
		d["approved_directory_metadata"] = dirs
	}
	if e = attachMagpie(d, selection, companion); e != nil {
		return nil, e
	}
	d["plan_sha256"], e = legacy.PlanHash(d)
	return d, e
}

func jointOutput(path string, f doc) error {
	if cache, ok := f["web_cache"].(doc); ok {
		dir := filepath.Dir(str(cache["database"]))
		rel, err := filepath.Rel(legacy.PathSpelling(dir), legacy.PathSpelling(path))
		if err == nil && filepath.IsLocal(rel) {
			return errors.New("publish the plan and run receipt outside the approved browser cache")
		}
	}
	for _, key := range []string{"profile", "native_root", "pi_agent_dir", "cli_user_home"} {
		if str(f[key]) == "" {
			continue
		}
		rel, e := filepath.Rel(legacy.PathSpelling(str(f[key])), legacy.PathSpelling(path))
		if e == nil && (rel == "." || filepath.IsLocal(rel)) {
			return errors.New("publish the plan and run receipt outside both record stores")
		}
	}
	return nil
}

func newJoint(o options, client string, adapter JointAdapter) (doc, error) {
	selection, e := jointSelection(o, client)
	if e != nil {
		return nil, e
	}
	// Reject impossible Desktop leases before making private DB images or
	// reading native rows. Success here is disposable: makeWriteProof must
	// still discover and freeze the sources again after preparing the images.
	if client == "native" {
		ids := selection["record_id"]
		if len(ids) > 256 || slices.ContainsFunc(ids, func(id string) bool { return !IsThreadID(id) }) {
			return nil, unproven
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root := val(selection, "codex_home")
		if _, _, err = desktopProtection(nil, home, root, nil, ids...); err != nil {
			return nil, err
		}
		if err = targetClosure(root, 0); err != nil {
			return nil, err
		}
	}
	provider := adapter.Providers[val(selection, "engine")]
	if provider.Frontend != nil {
		adapter = *provider.Frontend
	}
	proof, e := adapter.Plan(jointFrontOptions(selection))
	if e != nil {
		return nil, e
	}
	// Use the same strict JSON types before publication and on cold recovery.
	raw, e := hostfs.DecodeJSON([]byte(canonical(proof)))
	f, ok := raw.(doc)
	if e != nil || !ok {
		return nil, unproven
	}
	members, e := jointIDs(f["native_ids"])
	if e != nil {
		return nil, e
	}
	var nonce [12]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return nil, e
	}
	id := "joint-" + client + "-" + hex.EncodeToString(nonce[:])
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		return nil, e
	}
	export, e := legacy.PlanLocation(id, val(o, "out"))
	if e != nil {
		return nil, e
	}
	for _, dst := range []string{path, export, nativeRunReceiptPath(export)} {
		if e = jointOutput(dst, f); e != nil {
			return nil, e
		}
	}
	if val(selection, "engine") != "codex" {
		return publishProviderJoint(provider, selection, f, id, path, export)
	}
	approval := jointApproval(selection, f, nil)
	nativeDoc, _, e := buildBoundDelete(str(f["native_root"]), val(selection, "codex_bin"), members, id, path, selection["engine"], approval)
	if e != nil {
		return nil, e
	}
	value, e := hostfs.DecodeJSON([]byte(canonical(nativeDoc)))
	if e != nil {
		return nil, e
	}
	n, e := parseNativeParent(value.(doc), approval)
	if e != nil {
		return nil, e
	}
	var companion doc
	if len(selection["magpie_bindings"]) > 0 {
		companion, e = freezeMagpie(selection, f, n, []string{path, export, nativeRunReceiptPath(export)})
		if e != nil {
			return nil, e
		}
		approval = jointApproval(selection, f, companion)
		first := n
		nativeDoc, _, e = buildBoundDelete(str(f["native_root"]), val(selection, "codex_bin"), members, id, path, selection["engine"], approval)
		if e != nil {
			return nil, e
		}
		value, e = hostfs.DecodeJSON([]byte(canonical(nativeDoc)))
		if e != nil {
			return nil, e
		}
		n, e = parseNativeParent(value.(doc), approval)
		if e != nil {
			return nil, e
		}
		if canonical(first.scope) != canonical(n.scope) || canonical(first.runtime) != canonical(n.runtime) ||
			canonical(first.doc["actions"].([]any)[0].(doc)["impact"]) != canonical(n.doc["actions"].([]any)[0].(doc)["impact"]) {
			return nil, errors.New("native targets changed while freezing Magpie bindings")
		}
	}
	d, e := jointDocument(selection, f, n, companion)
	if e != nil {
		return nil, e
	}
	if e = legacy.PublishOfflinePlan(path, export, d, nil); e != nil {
		return nil, e
	}
	return d, nil
}

func readJoint(id, client, export string, providers map[string]JointProvider) (doc, nativeParent, error) {
	var empty nativeParent
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		return nil, empty, e
	}
	d, e := legacy.ReadPlan(path)
	if e != nil {
		return nil, empty, e
	}
	if d["operation_id"] != id || d["plan_path"] != path {
		return nil, empty, errors.New("the original joint approval is unavailable")
	}
	if export != "" {
		copy, e := legacy.ReadPlan(export)
		if e != nil || copy["plan_sha256"] != d["plan_sha256"] {
			return nil, empty, errors.New("the supplied plan differs from the original joint approval")
		}
	}
	args, _ := d["selection"].(doc)
	o := options{}
	for k, v := range args {
		items, _ := v.([]any)
		for _, item := range items {
			o[k] = append(o[k], str(item))
		}
	}
	selection, e := jointSelection(o, client)
	if e != nil {
		return nil, empty, e
	}
	f, _ := d["frontend"].(doc)
	inner, _ := d["native_plan"].(doc)
	if d["writer"] != jointWriterFor(selection) {
		return nil, empty, unproven
	}
	if engine := val(selection, "engine"); engine != "codex" {
		if err := validateProviderJoint(providers[engine], selection, d); err != nil {
			return nil, empty, err
		}
		return d, empty, nil
	}
	h, e := legacy.PlanHash(inner)
	if e != nil || inner["plan_sha256"] != h || inner["operation_id"] != id || inner["plan_path"] != path {
		return nil, empty, errors.New("the nested native plan has changed")
	}
	companion, _ := d["magpie_evidence"].(doc)
	n, e := parseNativeParent(inner, jointApproval(selection, f, companion))
	if e != nil {
		return nil, empty, e
	}
	expected, e := jointDocument(selection, f, n, companion)
	// The first Paseo and T3 approvals predate per-client batch names.
	// Rebuild the old commitment from verified inputs, including both child
	// IDs. Never substitute a batch or an action from the supplied copy.
	if e == nil && companion == nil && (client == "paseo" || client == "t3code") && expected["plan_sha256"] != d["plan_sha256"] {
		const family = "delete_frontend_session"
		batch := expected["child_batches"].([]doc)[1]
		batch["batch_id"] = str(batch["storage_id"]) + ":" + family + ":" + str(batch["location"])
		batch["mutation_family"] = family
		expected["plan_sha256"], e = legacy.PlanHash(expected)
	}
	if e != nil || expected["plan_sha256"] != d["plan_sha256"] {
		return nil, empty, errors.New("the joint action set differs from the reviewed child commitments")
	}
	return d, n, nil
}
