package records

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

var errPiBinding = errors.New("Pi frontend, runtime or exact native session binding differs from approval")

// Resolve the provider handle from the immutable frontend proof. T3's map also
// contains retained handles, which must never enter the selection.
func piJointTargets(o options, f doc) (map[string]string, string, error) {
	ids := stringValues(f["native_ids"])
	root, agent := stringAt(f, "native_root"), stringAt(f, "pi_agent_dir")
	bin := stringAt(f, "pi_bin")
	targets := map[string]string{}
	if f["engine"] != "pi" || len(ids) == 0 || f["pi_session_dir"] != root || arg(o, "engine") != "pi" {
		return nil, "", errPiBinding
	}
	switch arg(o, "client") {
	case "t3code":
		image := asObject(f["image"])
		bin = stringAt(image, "pi_bin")
		for path, v := range asObject(image["pi_sessions"]) {
			id, _ := v.(string)
			if slices.Contains(ids, id) {
				if targets[id] != "" {
					return nil, "", errPiBinding
				}
				targets[id] = path
			}
		}
	case "paseo", "cindy", "herdr":
		if len(ids) != 1 {
			return nil, "", errPiBinding
		}
		targets[ids[0]] = stringAt(f, "session_path")
	default:
		return nil, "", errPiBinding
	}
	if len(targets) != len(ids) || len(stringAt(asObject(asObject(f["objects"])[bin]), "sha256")) != 64 {
		return nil, "", errPiBinding
	}
	for key, want := range map[string]string{"pi_agent_dir": agent, "pi_session_dir": root, "pi_bin": bin} {
		if hostfs.Local(want) == "" || len(o[key]) > 1 || len(o[key]) == 1 && norm(arg(o, key)) != norm(want) {
			return nil, "", errPiBinding
		}
	}
	for id, path := range targets {
		rel, e := filepath.Rel(root, path)
		if !uuidPattern.MatchString(id) || e != nil || !filepath.IsLocal(rel) || !strings.EqualFold(filepath.Ext(path), ".jsonl") {
			return nil, "", errPiBinding
		}
	}
	return targets, bin, nil
}

func PiJointPlan(selection options, frontend doc, id, path, digest string) (doc, error) {
	targets, bin, e := piJointTargets(selection, frontend)
	if e != nil {
		return nil, e
	}
	agent, root := stringAt(frontend, "pi_agent_dir"), stringAt(frontend, "native_root")
	profile := ""
	if arg(selection, "client") == "cindy" {
		profile = stringAt(frontend, "profile")
	}
	p, proof, e := piJointScan(agent, root, profile, targets, false)
	if e != nil {
		return nil, e
	}
	actions, e := frozenBindings(nativeScope{engine: "pi", root: root, owner: root}, p)
	if e != nil {
		return nil, e
	}
	child := doc{"schema_version": "larj.child-operation-plan.v1", "writer": "ratel.pi-joint.v1", "parent_operation_id": id, "operation_id": id + "-1", "parent_path": path,
		"frontend_sha256": digest, "native_root": root, "native_ids": frontend["native_ids"], "engine": "pi", "pi_agent_dir": agent, "pi_bin": bin,
		"target": doc{"codex_home": root, "storage_id": storageKey(root)}, "mutation_family": "delete_pi_session", "actions": actions, "membership": proof, "native_plan_fingerprint": p.fingerprint}
	if profile != "" {
		child["cindy_profile"] = profile
	}
	return child, nil
}

func PiJointValidate(child, frontend doc, selection options, id, path, digest string) error {
	targets, bin, e := piJointTargets(selection, frontend)
	if e != nil {
		return e
	}
	root, agent := stringAt(frontend, "native_root"), stringAt(frontend, "pi_agent_dir")
	target := asObject(child["target"])
	if profile, exists := child["cindy_profile"]; exists && (arg(selection, "client") != "cindy" || profile != frontend["profile"]) {
		return errPiBinding
	}
	proof := asObject(child["membership"])
	dirs := asObject(proof["directories"])
	if child["schema_version"] != "larj.child-operation-plan.v1" || child["writer"] != "ratel.pi-joint.v1" || child["parent_operation_id"] != id || child["operation_id"] != id+"-1" || child["parent_path"] != path ||
		child["frontend_sha256"] != digest || child["native_root"] != root || child["pi_agent_dir"] != agent || child["pi_bin"] != bin || child["engine"] != "pi" || child["mutation_family"] != "delete_pi_session" ||
		target["codex_home"] != root || target["storage_id"] != storageKey(root) || hashJSON(child["native_ids"]) != hashJSON(frontend["native_ids"]) || dirs[root] == nil || dirs[agent] == nil || asObject(proof["retained"]) == nil {
		return errPiBinding
	}
	var payloads []doc
	for _, a := range objectValues(child["actions"]) {
		payload := asObject(asObject(a["impact"])["external_action_payload"])
		sid := stringAt(payload, "session_id")
		file := targets[sid]
		if file == "" || a["kind"] != "delete_pi_session" || a["thread_id"] != sid || a["action_id"] != payload["action_id"] || asObject(payload["header"])["session_id"] != sid ||
			payload["pi_root"] != norm(agent) || payload["session_root"] != norm(root) || payload["path"] != norm(file) || dirs[filepath.Dir(file)] == nil {
			return errPiBinding
		}
		delete(targets, sid)
		payloads = append(payloads, payload)
	}
	if len(targets) != 0 || child["native_plan_fingerprint"] != "sha256:"+hashJSON(doc{"schema_version": 1, "actions": payloads}) {
		return errPiBinding
	}
	return nil
}

func piRecheck(child doc, after bool) (nativePlan, error) {
	targets := map[string]string{}
	root := stringAt(child, "native_root")
	for _, a := range objectValues(child["actions"]) {
		payload := asObject(asObject(a["impact"])["external_action_payload"])
		targets[stringAt(payload, "session_id")] = filepath.Join(root, filepath.FromSlash(stringAt(payload, "relative_path")))
	}
	p, proof, e := piJointScan(stringAt(child, "pi_agent_dir"), root, stringAt(child, "cindy_profile"), targets, after)
	if e != nil {
		return p, e
	}
	if hashJSON(proof) != hashJSON(child["membership"]) {
		return p, errors.New("Pi original directories or retained transcripts changed")
	}
	if !after {
		actions, e := frozenBindings(nativeScope{engine: "pi", root: root, owner: root}, p)
		if e != nil || hashJSON(actions) != hashJSON(child["actions"]) || p.fingerprint != child["native_plan_fingerprint"] {
			return p, errPiBinding
		}
	}
	return p, nil
}

func piDispose(child doc, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	r := legacy.BatchResult{}
	release, e := piJointFence(asObject(child["membership"]))
	if e != nil {
		return r, e
	}
	defer release()
	p, e := piRecheck(child, false)
	if e != nil {
		return r, e
	}
	var nodes []*pinnedNode
	for _, a := range p.actions {
		files, e := plainNodes(nativeScope{engine: "pi", root: stringAt(child, "native_root")}, a)
		if e != nil {
			return r, e
		}
		node, e := pinNode(files[0])
		if e != nil {
			return r, e
		}
		defer node.close()
		if e = hostfs.CheckStreams(node.handle, false); e != nil {
			return r, e
		}
		nodes = append(nodes, node)
	}
	for _, node := range nodes {
		aid := node.spec.action
		if e = mark(aid, "mutation_started", false); e != nil {
			return r, e
		}
		if e = node.remove(); e != nil {
			return r, e
		}
		r.Modified = true
		if e = mark(aid, "mutation_observed", true); e != nil {
			return r, e
		}
	}
	if _, e = piRecheck(child, true); e != nil {
		return r, e
	}
	for _, node := range nodes {
		if e = mark(node.spec.action, "verified", false); e != nil {
			return r, e
		}
		r.Verified = append(r.Verified, node.spec.action)
	}
	r.Goal, r.ScanComplete = "complete", true
	return r, nil
}

func PiJointStep(verb string, parent doc, _ []string) (doc, error) {
	child := copyDoc(asObject(parent["native_plan"]))
	child["parent_sha256"] = parent["plan_sha256"]
	h, e := legacy.PlanHash(child)
	if e != nil {
		return nil, e
	}
	child["plan_sha256"] = h
	root, id := stringAt(child, "native_root"), stringAt(child, "operation_id")
	j, e := legacy.LookupBatch(root, id)
	missing := errors.Is(e, os.ErrNotExist)
	goal, m, s := stateEvidence(j)
	fail := func(reason error) (doc, error) {
		changed, started, _ := legacy.InterruptedFacts(root, id, h)
		cm, cs := legacy.ContendedBatchFacts(root, id, h)
		return doc{"goal_status": "unknown", "modified": m || changed || cm, "mutation_started": s || started || cs, "blockers": []doc{{"blocker_code": "pi_joint_unverified", "message": reason.Error()}}}, reason
	}
	if missing {
		goal = "ready"
	} else {
		if e != nil {
			return fail(e)
		}
		anchor := j.Plan
		if anchor == nil {
			anchor = j.Receipt
		}
		if anchor["plan_sha256"] != h || j.Locked {
			return fail(errors.New("Pi original journal is conflicted or interrupted"))
		}
	}
	fact := doc{"goal_status": goal, "modified": m, "mutation_started": s, "blockers": []doc{}}
	if verb == "status" {
		return fact, nil
	}
	if verb != "verify" && verb != "apply" {
		return fail(errPiBinding)
	}
	if m || s || goal == "complete" || j.Receipt != nil {
		if goal != "complete" || !m || !s {
			return fail(errors.New("Pi dispatch lacks a confirmed completion"))
		}
		if _, e = piRecheck(child, true); e != nil {
			return fail(e)
		}
		return fact, nil
	}
	if _, e = piRecheck(child, false); e != nil {
		fact["goal_status"] = "blocked"
		return fact, e
	}
	if verb == "verify" {
		return fact, nil
	}
	result, e := legacy.ExecuteBatch(root, child, func(mark legacy.Checkpoint) (legacy.BatchResult, error) { return piDispose(child, mark) })
	if e != nil {
		return fail(e)
	}
	return result, nil
}

// Keep the approved names absent and the retained files read-only through
// the frontend commit. A second scan checks identity under these leases.
func PiJointHold(parent doc) (func(), error) {
	return piJointHold(parent, false)
}

// Cindy owns the enclosing directory lease before this callback. A second
// transaction trying to reserve its descendants would conflict with it.
func PiJointHoldFrozen(parent doc) (func(), error) {
	child := asObject(parent["native_plan"])
	profile := stringAt(child, "cindy_profile")
	if profile == "" || profile != asObject(parent["frontend"])["profile"] ||
		filepath.Join(profile, "pi-agent-home", "sessions") != child["native_root"] {
		return nil, errPiBinding
	}
	return piJointHold(parent, true)
}

func piJointHold(parent doc, frozen bool) (func(), error) {
	child := asObject(parent["native_plan"])
	proof := asObject(child["membership"])
	var tx *hostfs.FileTransaction
	var e error
	closeDirs := func() {}
	if !frozen {
		closeDirs, e = piJointFence(proof)
		if e != nil {
			return nil, e
		}
		tx, e = hostfs.StartFileTransaction()
		if e != nil {
			closeDirs()
			return nil, e
		}
	}
	var files []*os.File
	release := func() {
		for _, f := range files {
			f.Close()
		}
		if tx != nil {
			tx.Close()
		}
		closeDirs()
	}
	for path := range asObject(proof["retained"]) {
		name, e := windows.UTF16PtrFromString(path)
		if e != nil {
			release()
			return nil, e
		}
		h, e := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if e != nil {
			release()
			return nil, e
		}
		files = append(files, os.NewFile(uintptr(h), path))
	}
	for _, a := range objectValues(child["actions"]) {
		path := stringAt(asObject(asObject(a["impact"])["external_action_payload"]), "path")
		if frozen {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				release()
				return nil, errPiBinding
			}
			continue
		}
		if e = tx.Reserve(path); e != nil {
			release()
			return nil, fmt.Errorf("Pi target reservation failed: %w", e)
		}
	}
	if _, e = piRecheck(child, true); e != nil {
		release()
		return nil, e
	}
	return release, nil
}
