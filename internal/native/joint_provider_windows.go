package native

import (
	"errors"
	"maps"
	"os"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

// JointProvider owns the native child journal. Validate must work offline,
// including after the approved native records have disappeared.
type JointProvider struct {
	Plan     func(selection options, frontend doc, id, path, digest string) (doc, error)
	Validate func(child, frontend doc, selection options, id, path, digest string) error
	Step     func(verb string, parent doc, timeout []string) (doc, error)
	Hold     func(parent doc) (func(), error)
	Frontend *JointAdapter
}

func jointWriterFor(selection options) string {
	if val(selection, "engine") == "codex" {
		return jointWriter
	}
	return "ratel.offline-provider-joint.v1"
}

// Pass each frontend only the selectors it can resolve. The provider
// receives the full selection, including explicit native overrides.
func jointFrontOptions(selection options) options {
	engine := val(selection, "engine")
	if engine == "codex" {
		return selection
	}
	o := maps.Clone(selection)
	switch val(o, "client") {
	case "paseo":
		for _, k := range []string{"pi_agent_dir", "pi_session_dir", "claude_config_dir", "antigravity_root"} {
			delete(o, k)
		}
	case "t3code":
		delete(o, "pi_bin")
		delete(o, "claude_bin")
	}
	return o
}

func providerSources(client, profile string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return records.FreezeOtherFrontendRoots(nil, home, client, profile)
}

func guardProviderSources(p doc) (func(), error) {
	scope, _ := p["scope"].(doc)
	f, _ := p["frontend"].(doc)
	paths, err := providerSources(str(scope["client"]), str(f["profile"]))
	if err != nil {
		return nil, err
	}
	if canonical(paths) != canonical(p["protection_paths"]) {
		return nil, errors.New("independent frontend protection paths changed")
	}
	return reserveJointSources(paths)
}

func publishProviderJoint(provider JointProvider, selection options, f doc, id, path, export string) (doc, error) {
	client := val(selection, "client")
	paths, err := providerSources(client, str(f["profile"]))
	if err != nil {
		return nil, err
	}
	if provider.Plan == nil {
		return nil, unproven
	}
	inner, err := provider.Plan(selection, f, id, path, jointApproval(selection, f, nil).digest)
	if err != nil {
		return nil, err
	}
	value, err := hostfs.DecodeJSON([]byte(canonical(inner)))
	if err != nil {
		return nil, err
	}
	child, _ := value.(doc)
	p, err := providerDocument(provider, selection, f, child, id, path, paths)
	if err != nil {
		return nil, err
	}
	if err = legacy.PublishOfflinePlan(path, export, p, nil); err != nil {
		return nil, err
	}
	return p, nil
}

func validateProviderJoint(provider JointProvider, selection options, p doc) error {
	f, _ := p["frontend"].(doc)
	child, _ := p["native_plan"].(doc)
	paths, _ := p["protection_paths"].([]any)
	if len(paths) == 0 {
		return unproven
	}
	expected, err := providerDocument(provider, selection, f, child, str(p["operation_id"]), str(p["plan_path"]), paths)
	if err != nil {
		return err
	}
	if expected["plan_sha256"] != p["plan_sha256"] {
		return errors.New("joint child commitments differ from the approved plan")
	}
	return nil
}

func providerDocument(provider JointProvider, selection options, f, child doc, id, path string, paths any) (doc, error) {
	engine := val(selection, "engine")
	digest := jointApproval(selection, f, nil).digest
	root, profile := str(f["native_root"]), str(f["profile"])
	ids, err := jointIDs(f["native_ids"])
	if err != nil || len(slices.Compact(slices.Clone(ids))) != len(ids) || hostfs.Local(root) == "" || hostfs.Local(profile) == "" ||
		legacy.PathSpelling(root) == legacy.PathSpelling(profile) || f["engine"] != engine || child["engine"] != engine ||
		child["operation_id"] != id+"-1" || child["frontend_sha256"] != digest || child["native_root"] != root ||
		canonical(child["native_ids"]) != canonical(f["native_ids"]) || provider.Validate == nil || provider.Step == nil {
		return nil, errors.New("unverified native child identity, selection or frontend binding")
	}
	if err = provider.Validate(child, f, selection, id, path, digest); err != nil {
		return nil, err
	}
	actions, _ := child["actions"].([]any)
	if len(actions) == 0 {
		return nil, unproven
	}
	aids := make([]string, len(actions))
	for i, raw := range actions {
		a, _ := raw.(doc)
		aids[i] = str(a["action_id"])
	}
	first, _ := actions[0].(doc)
	family := str(first["kind"])
	store := "storage-" + sha([]byte(root))[:16]
	batch := doc{"batch_id": store + ":" + family + ":" + root, "child_operation_id": id + "-1", "storage_id": store, "mutation_family": family, "location": root, "action_ids": aids, "action_count": len(aids), "depends_on": []string{}}
	stores := []any{doc{"storage_id": store, "path": root, "label": engine, "scan_status": "ok", "errors": []string{}}}
	p, err := assembleJoint(selection, f, child, batch, nil, stores, ids, id, path, hash(child))
	if err != nil {
		return nil, err
	}
	p["protection_paths"] = paths
	p["plan_sha256"], err = legacy.PlanHash(p)
	return p, err
}
