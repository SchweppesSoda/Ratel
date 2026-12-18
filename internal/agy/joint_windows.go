package agy

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
	"golang.org/x/sys/windows"
)

// jointBinding comes from the verified frontend, never a caller-supplied child.
type jointBinding struct {
	Parent, Path, Client, Profile, Digest, Root, Binary string
	IDs                                                 []string
}

func (b jointBinding) child(evidence object, guards any) (object, error) {
	ids, ok := usefulIDs(b.IDs)
	if !ok || !equal(ids, evidence["ids"]) || !equal(ids, evidence["requested_ids"]) {
		return nil, failure("joint_exact_native_tree_required")
	}
	if !slices.Contains([]string{"t3code", "paseo", "cindy"}, b.Client) || !strings.HasPrefix(b.Parent, "joint-"+b.Client+"-") || len(b.Digest) != 64 || !strings.EqualFold(filepath.Base(b.Binary), "agy.exe") {
		return nil, failure("joint_binding_invalid")
	}
	id := b.Parent + "-1"
	var err error
	action := object{"kind": mutationFamily, "action_id": mutationFamily + ":" + id, "thread_id": ids[0], "affected_thread_ids": ids}
	p := object{
		"schema_version": "larj.child-operation-plan.v1", "document_type": "operation_plan", "writer": "antigravity-cli",
		"operation_id": id, "parent_operation_id": b.Parent, "plan_path": b.Path, "frontend_sha256": b.Digest, "native_root": b.Root, "native_ids": ids, "engine": "antigravity", "related_stores": []any{}, "mutation_family": mutationFamily,
		"target": object{"codex_home": b.Root}, "actions": []object{action}, "authorization": object{"blockers": []any{}},
		"scope":          object{"client": "antigravity", "record_ids": ids, "projects": []string{}, "all_projects": false, "engines": []string{"antigravity"}},
		"joint_frontend": object{"client": b.Client, "profile": b.Profile, "sha256": b.Digest},
		"guard_sources":  guards, "antigravity_cli_evidence": evidence,
	}
	p["plan_sha256"], err = legacy.PlanHash(p)
	return p, err
}

// Freeze takes two independent snapshots before publication. No journal is
// created until the frontend holds its write exclusion and enters apply.
func (b jointBinding) freeze() (object, error) {
	if _, ok := usefulIDs(b.IDs); !ok {
		return nil, failure("scope_invalid")
	}
	for _, path := range []string{b.Profile, b.Root, b.Binary} {
		actual, err := legacy.PhysicalPath(path)
		if err != nil || actual != path {
			return nil, failure("joint_binding_invalid")
		}
	}
	guards, err := discoverSources(nil, b.Client, b.Profile)
	if err != nil {
		return nil, err
	}
	evidence, err := fileEvidence(b.Root, b.Binary, b.IDs)
	if err != nil {
		return nil, err
	}
	again, err := fileEvidence(b.Root, b.Binary, b.IDs)
	if err != nil || !equal(again, evidence) {
		return nil, failure("profile_changed_before_mutation")
	}
	p, err := b.child(evidence, guards)
	if err != nil {
		return nil, err
	}
	a, err := bindApproved(p)
	if err != nil {
		return nil, err
	}
	return p, a.guards(nil)
}

type jointChild struct{ a approved }

// Step never turns a missing receipt or an interrupted attempt into a retry.
func (c jointChild) step(verb string) object {
	a := c.a
	args := map[string][]string{"operation_id": {a.id}}
	command := "operation"
	var completed bool
	if verb == "apply" {
		command = "delete"
		args["clients_closed"] = []string{"true"}
		args["authorized_plan_sha256"] = []string{a.hash}
		if err := legacy.AcceptBatch(a.root, a.plan); err != nil {
			m, s := legacy.ContendedBatchFacts(a.root, a.id, a.hash)
			return a.view(verb, "unknown", "antigravity_cli_journal_unavailable", m, s)
		}
	} else {
		j, err := legacy.LookupBatch(a.root, a.id)
		if errors.Is(err, os.ErrNotExist) {
			return a.view(verb, "ready", "", false, false)
		}
		modified, started := j.MutationFacts()
		completed = err == nil && modified && started && a.jointCompleted(j)
	}
	result, _, _ := dispatch(command, verb, a.plan, args)
	fact := obj(result)
	if completed && fact != nil && fact["goal_status"] != "complete" {
		// A later failed physical check must still block frontend commit.
		// Historical completion only describes the original dispatch.
		fact["previously_completed"] = true
		fact["modified"], fact["mutation_started"] = true, true
	}
	return fact
}

func (a approved) jointCompleted(j legacy.BatchJournal) bool {
	if j.Receipt != nil {
		return j.Receipt["plan_sha256"] == a.hash && (j.Receipt["goal_status"] == "complete" || j.Receipt["previously_completed"] == true)
	}
	if !equal(j.Plan, a.plan) {
		return false
	}
	return slices.ContainsFunc(j.Events, func(event object) bool {
		return event["operation_id"] == a.id && event["plan_sha256"] == a.hash &&
			(event["event"] == "operation_finished" || event["event"] == "verification_finished") &&
			event["goal_status"] == "complete"
	})
}

// Hold the verified shared files and retained evidence through frontend
// commit. T3 and Paseo take the runtime lease back themselves.
func (c jointChild) holdAfter() (func(), error) {
	a := c.a
	// Prevent a selected trajectory or its recovery file from reappearing
	// between the last native scan and the frontend transaction commit.
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		return nil, err
	}
	var leases []*fileLease
	release := func() { dropAll(leases); tx.Close() }
	changes, _ := objectsIn(a.evidence["changes"])
	for _, unit := range changes {
		if err = tx.Reserve(join(a.root, filepath.FromSlash(asText(unit["path"])))); err != nil {
			release()
			return nil, failure("joint_native_name_changed")
		}
	}
	pin := func(root string, proof object) error {
		l, err := openLease(root, proof, 0, windows.FILE_SHARE_READ)
		if err == nil {
			leases = append(leases, l)
		}
		return err
	}
	units, _ := objectsIn(a.evidence["preserved"])
	for _, unit := range units {
		files, _ := objectsIn(unit["files"])
		for _, f := range files {
			if err := pin(a.root, f); err != nil {
				release()
				return nil, err
			}
		}
	}
	shared, _ := objectsIn(a.evidence["summary_files"])
	if cache := obj(a.evidence["cache"]); cache != nil {
		shared = append(slices.Clone(shared), obj(cache["before"]))
	}
	for _, f := range shared {
		current, _, err := maintenance.FrozenFile(a.root, asText(f["path"]), maxFile, 0)
		if err != nil || !equal(f["identity"], current["identity"]) || pin(a.root, current) != nil {
			release()
			return nil, failure("joint_shared_file_changed")
		}
	}
	n, err := a.physicalRemaining()
	if err != nil || n != 0 || a.guards(nil) != nil || cleanupAbsent(a) != nil {
		release()
		return nil, failure("joint_completion_changed")
	}
	if obj(a.plan["joint_frontend"])["client"] == "cindy" {
		l, err := openLease(filepath.Dir(a.runtime), obj(obj(a.evidence["runtime"])["file"]), 0, 0)
		if err != nil {
			release()
			return nil, err
		}
		leases = append(leases, l)
	}
	return release, nil
}

func providerBinding(o map[string][]string, f object, id, path, digest string) (jointBinding, error) {
	ids, ok := texts(f["native_ids"])
	b := jointBinding{Parent: id, Path: path, Client: arg(o, "client"), Profile: asText(f["profile"]), Digest: digest, Root: asText(f["native_root"]), Binary: asText(f["antigravity_bin"]), IDs: slices.Clone(ids)}
	if !ok || f["engine"] != "antigravity" || !slices.Equal(o["engine"], []string{"antigravity"}) || len(o["cindy_codex_home"]) != 0 {
		return b, failure("joint_binding_invalid")
	}
	for key, want := range map[string]string{"antigravity_root": b.Root, "antigravity_bin": b.Binary, b.Client + "_root": b.Profile} {
		if hostfs.Local(want) == "" || len(o[key]) != 0 && (len(o[key]) != 1 || legacy.PathSpelling(arg(o, key)) != legacy.PathSpelling(want)) {
			return b, failure("joint_binding_conflict")
		}
	}
	slices.Sort(b.IDs)
	return b, nil
}

func AntigravityJointPlan(o map[string][]string, f object, id, path, digest string) (object, error) {
	b, err := providerBinding(o, f, id, path, digest)
	if err != nil {
		return nil, err
	}
	return b.freeze()
}

func AntigravityJointValidate(child, f object, o map[string][]string, id, path, digest string) error {
	b, err := providerBinding(o, f, id, path, digest)
	if err != nil {
		return err
	}
	evidence := obj(child["antigravity_cli_evidence"])
	want, err := b.child(evidence, child["guard_sources"])
	runtime := obj(evidence["runtime"])
	a := approved{evidence: evidence, ids: b.IDs}
	if err != nil || !equal(child, want) || evidence["root"] != b.Root || runtime["root"] != filepath.Dir(b.Binary) || obj(runtime["file"])["path"] != filepath.Base(b.Binary) || a.qualified() != nil {
		return failure("joint_child_changed")
	}
	return nil
}

func approvedJoint(parent object) (jointChild, error) {
	p := obj(parent["native_plan"])
	a, err := bindApproved(p)
	if err != nil {
		return jointChild{}, err
	}
	digest, err := legacy.PlanHash(p)
	if err != nil || a.hash != digest || a.id != asText(parent["operation_id"])+"-1" || obj(p["joint_frontend"]) == nil {
		return jointChild{}, failure("joint_child_changed")
	}
	return jointChild{a}, nil
}

func AntigravityJointStep(verb string, parent object, _ []string) (object, error) {
	c, err := approvedJoint(parent)
	if err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"apply", "status", "verify"}, verb) {
		return nil, failure("joint_verb_invalid")
	}
	return c.step(verb), nil
}

func AntigravityJointHold(parent object) (func(), error) {
	c, err := approvedJoint(parent)
	if err != nil {
		return nil, err
	}
	return c.holdAfter()
}
