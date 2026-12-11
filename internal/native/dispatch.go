package native

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func manualOperationID(fingerprint string) string {
	return "native-" + strings.TrimPrefix(fingerprint, "v1:")[:32]
}
func rpcDeadline(o options) (time.Duration, error) {
	v := val(o, "timeout")
	if v == "" {
		return 30 * time.Second, nil
	}
	n, e := strconv.ParseFloat(v, 64)
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 || n > 3600 {
		return 0, errors.New("invalid native RPC deadline")
	}
	return time.Duration(n * float64(time.Second)), nil
}
func frozenDocument(p manualPlan) (doc, error) {
	z := p.proof
	id := manualOperationID(p.fingerprint)
	d := doc{"schema_version": "larj.agent-plan.v1", "document_type": "agent_cleanup_plan", "mode": "agent", "operation": "purge", "operation_id": id,
		"target":        doc{"codex_home": z.root, "storage_id": "storage-" + sha([]byte(z.root))[:16], "platforms": []string{"native"}},
		"authorization": doc{"authorization_required": true, "blockers": []doc{}, "mutation_kind": "codex_app_server_thread_delete", "root_actions": p.approvals},
		"native_scope":  z.wire(), "native_plan_fingerprint": p.fingerprint, "runtime_sha256": p.imageSHA}
	if p.purpose != "" {
		d["native_anomaly_operation"] = p.purpose
	}
	if p.purpose == agentIndexPurpose {
		agentIndexMetadata(d, p)
	}
	h, e := legacy.PlanHash(d)
	d["plan_sha256"] = h
	return d, e
}
func (z writeProof) inspect(o options) (*catalog, map[string]string, error) {
	if e := z.validateSource(o); e != nil {
		return nil, nil, e
	}
	c := preparedSnapshot(z.root)
	f, e := digestLeaves(c, len(z.cascades) > 0)
	return c, f, e
}
func dispatchManual(c *catalog, o options, p manualPlan, view doc) (any, int) {
	if p.proof == nil {
		return blocked("delete", "native_runtime_unverified", "Pass the exact Codex executable in the preview and review the resulting fingerprint.")
	}
	if e := nativeWriteEligible(c, p); e != nil {
		return blocked("delete", "native_operation_unqualified", e.Error())
	}
	deadline, e := rpcDeadline(o)
	if e != nil {
		return blocked("delete", "invalid_timeout", e.Error())
	}
	z := *p.proof
	d, e := frozenDocument(p)
	if e != nil {
		return blocked("delete", "native_plan_unverified", e.Error())
	}
	id := str(d["operation_id"])
	path, e := legacy.BatchPlanLocation(z.root, id)
	if e != nil {
		return blocked("delete", "native_operation_store_unverified", e.Error())
	}
	result, e := executeNativeBatch(o, p, deadline, d, nil)
	if e != nil {
		return doc{"command": "delete", "operation_id": id, "plan_path": path, "goal_status": "unknown", "error": e.Error()}, 1
	}
	answer := shallow(result)
	answer["command"] = "delete"
	answer["plan_path"] = path
	answer["plan_fingerprint"] = p.fingerprint
	if result["goal_status"] == "complete" {
		return answer, 0
	}
	return answer, 1
}

func executeNativeBatch(o options, p manualPlan, deadline time.Duration, d doc, beforeRequest func(*server) error) (doc, error) {
	z := *p.proof
	return legacy.ExecuteBatch(z.root, d, func(mark legacy.Checkpoint) (out legacy.BatchResult, err error) {
		out = legacy.BatchResult{Goal: "unknown", Details: doc{"third_party_references_deleted": false}}
		fence, e := hostfs.FenceDirectory(z.root)
		if e != nil {
			return out, e
		}
		defer fence()
		before, current, e := z.inspect(o)
		if e != nil {
			return out, e
		}
		if !same(current, z.leaves) {
			return out, changed
		}
		var now manualPlan
		if p.purpose == "" {
			now, e = approveBoundManual(before, o, z.frontend)
		} else {
			now, e = indexedPlan(before, o, p.ids, p.purpose)
		}
		if e != nil || now.fingerprint != p.fingerprint {
			return out, errors.New("native approval changed before app-server initialization")
		}
		removed := map[string]bool{}
		for _, sid := range p.ids {
			if p.purpose == agentIndexPurpose {
				if e := desktopClosure(); e != nil {
					return out, e
				}
			}
			aid := z.selectedActions[sid]
			srv, e := openServer(z.root, z.runtime, p.imageSHA, deadline)
			if e != nil {
				return out, e
			}
			// Recheck ownership after initialization and immediately before the
			// single irreversible write. An ambiguous response ends this loop.
			attempted := false
			e = func() error {
				defer srv.close()
				fresh, values, e := z.inspect(o)
				if e != nil {
					return e
				}
				if !survivorsEqual(z.leaves, values, removed) {
					return changed
				}
				single := manualPlan{ids: []string{sid}, approvals: []doc{}}
				if p.purpose != "" {
					if _, e = isolatedAnomaly(fresh, sid); e != nil {
						return e
					}
				}
				a, _, e := manualAction(fresh, sid, z.runtime, fresh.summary)
				if e != nil {
					return e
				}
				single.approvals = append(single.approvals, a)
				if e = nativeWriteEligible(fresh, single); e != nil {
					return e
				}
				if p.purpose == agentIndexPurpose {
					if e := desktopClosureExcept(srv.cmd.Process.Pid); e != nil {
						return e
					}
				}
				if beforeRequest != nil {
					if e := beforeRequest(srv); e != nil {
						return e
					}
				}
				if e = mark(aid, "mutation_started", false); e != nil {
					return e
				}
				attempted = true
				return srv.request(2, "thread/delete", doc{"threadId": sid})
			}()
			if !attempted {
				return out, e
			}
			_, after, cold := z.inspect(o)
			complete := true
			if cold == nil {
				observedChange := false
				for _, member := range z.affected(sid) {
					if digest, exists := after[member]; exists {
						complete = false
						if digest != z.leaves[member] {
							observedChange = true
						}
						continue
					}
					removed[member] = true
					observedChange = true
				}
				if observedChange {
					out.Modified = true
					if m := mark(aid, "mutation_observed", true); m != nil {
						return out, m
					}
				}
			}
			if e != nil {
				return out, e
			}
			if cold != nil {
				return out, cold
			}
			if !complete || !survivorsEqual(z.leaves, after, removed) {
				return out, errors.New("native cold read did not confirm the exact approved change")
			}
			if e = mark(aid, "verified", false); e != nil {
				return out, e
			}
			out.Verified = append(out.Verified, aid)
		}
		out.Goal = "complete"
		out.ScanComplete = true
		return out, nil
	})
}
func frozenProof(m doc) (writeProof, error) {
	z := writeProof{root: str(m["root"])}
	if hostfs.Local(z.root) == "" {
		return z, unproven
	}
	z.store, _ = m["store_identity"].(doc)
	z.database, _ = m["database_identity"].(doc)
	names, ok := m["protection_paths"].([]any)
	if !ok || len(names) == 0 {
		return z, unproven
	}
	for _, name := range names {
		if hostfs.Local(str(name)) == "" {
			return z, unproven
		}
		z.protected = append(z.protected, str(name))
	}
	selected, ok := m["selected"].(doc)
	if !ok || len(selected) == 0 {
		return z, unproven
	}
	z.selectedActions = map[string]string{}
	for k, v := range selected {
		if !validID(k) || str(v) == "" {
			return z, unproven
		}
		z.selectedActions[k] = str(v)
	}
	z.selected = selectedIDs(z.selectedActions)
	if raw, exists := m["cascade_descendants"]; exists {
		groups, ok := raw.(doc)
		if !ok || len(groups) == 0 {
			return z, unproven
		}
		z.cascades = map[string][]string{}
		seen := map[string]bool{}
		for root, children := range groups {
			ids, ok := children.([]any)
			if z.selectedActions[root] == "" || !ok || len(ids) == 0 {
				return z, unproven
			}
			for _, item := range ids {
				id := str(item)
				if !validID(id) || seen[id] || z.selectedActions[id] != "" {
					return z, unproven
				}
				seen[id] = true
				z.cascades[root] = append(z.cascades[root], id)
			}
		}
		before, ok := m["selected_leaf_digests"].(doc)
		if !ok || len(before) != len(seen)+len(z.selected) {
			return z, unproven
		}
		z.selectedBefore = map[string]string{}
		for _, root := range z.selected {
			for _, id := range z.affected(root) {
				digest := str(before[id])
				if len(digest) != 64 {
					return z, unproven
				}
				z.selectedBefore[id] = digest
			}
		}
	}
	return z, nil
}

func (z writeProof) verifyEnd(started bool, keeperDigest string) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "unknown"}
	if !started {
		return r, errors.New("no durable native dispatch was recorded")
	}
	_, current, e := z.inspect(options{})
	if e != nil {
		return r, e
	}
	for _, sid := range z.selected {
		complete := true
		for _, member := range z.affected(sid) {
			if digest, exists := current[member]; exists {
				complete = false
				if old := z.selectedBefore[member]; old != "" && old != digest {
					r.Modified = true
				}
				delete(current, member)
			} else {
				r.Modified = true
			}
		}
		if complete {
			r.Verified = append(r.Verified, z.selectedActions[sid])
		}
	}
	r.ScanComplete = true
	if hash(current) != keeperDigest || len(r.Verified) != len(z.selected) {
		return r, fmt.Errorf("original selected records or original keeper set do not match the requested end state")
	}
	r.Goal = "complete"
	return r, nil
}

// Operation recovers a Codex direct-delete journal. A status query projects
// the durable phase. Verify compares fresh native metadata to the original
// target and survivor digest. Neither operation opens the native executable.
func Operation(words []string, o options) (any, int, bool) {
	if v, rc, ok := aggregateOperation(words, o); ok {
		return v, rc, true
	}
	if v, rc, ok := topDeleteOperation(words, o); ok {
		return v, rc, true
	}
	if v, rc, ok := agentIndexOperation(words, o); ok {
		return v, rc, true
	}
	if v, rc, ok := emptyOperation(words, o); ok {
		return v, rc, true
	}
	if len(words) != 2 || words[0] != "operation" || (words[1] != "status" && words[1] != "verify") {
		return nil, 0, false
	}
	id := val(o, "operation_id")
	if !strings.HasPrefix(id, "native-") {
		return nil, 0, false
	}
	path := val(o, "plan")
	rootHint := val(o, "codex_home")
	if rootHint == "" {
		rootHint = val(o, "operation_home")
	}
	if path == "" && rootHint != "" {
		var e error
		path, e = legacy.BatchPlanLocation(rootHint, id)
		if e != nil {
			return nil, 0, false
		}
	}
	if path == "" {
		return nil, 0, false
	}
	plan, e := legacy.ReadPlan(path)
	if e != nil {
		return nil, 0, false
	}
	scope, ok := plan["native_scope"].(doc)
	if !ok {
		return nil, 0, false
	}
	var modified, started bool
	deny := func(e error) (any, int, bool) {
		return doc{"command": "operation", "subcommand": words[1], "operation_id": id, "goal_status": "unknown", "goal_satisfied": false, "modified": modified, "mutation_started": started, "error": e.Error()}, 1, true
	}
	if plan["operation_id"] != id {
		return deny(errors.New("operation ID does not match private plan"))
	}
	z, e := frozenProof(scope)
	if e != nil {
		return deny(e)
	}
	target, _ := plan["target"].(doc)
	if str(target["codex_home"]) != z.root {
		return deny(unproven)
	}
	for _, hint := range []string{val(o, "codex_home"), val(o, "operation_home")} {
		if hint != "" && legacy.PathSpelling(hint) != legacy.PathSpelling(z.root) {
			return deny(errors.New("requested home does not match original native operation"))
		}
	}
	before, e := legacy.LookupBatch(z.root, id)
	if e != nil {
		modified, started = legacy.ContendedBatchFacts(z.root, id, str(plan["plan_sha256"]))
		m, s, _ := legacy.InterruptedFacts(z.root, id, str(plan["plan_sha256"]))
		modified, started = modified || m, started || s
		return deny(e)
	}
	src := before.Plan
	if src == nil {
		src = before.Receipt
	}
	if src["plan_sha256"] != plan["plan_sha256"] {
		return deny(unproven)
	}
	for _, v := range []doc{before.Receipt, before.Result, before.State} {
		modified = modified || v["modified"] == true
		started = started || v["mutation_started"] == true
	}
	var d doc
	if words[1] == "status" {
		if before.Receipt != nil {
			d = shallow(before.Receipt)
		} else if before.Result != nil {
			d = shallow(before.Result)
		} else if before.State != nil {
			d = shallow(before.State)
		} else {
			return deny(unproven)
		}
		if before.Locked {
			d["goal_status"] = "unknown"
			d["apply_locked"] = true
		}
	} else {
		d, e = legacy.VerifyBatch(z.root, plan, func(j legacy.BatchJournal) (r legacy.BatchResult, err error) {
			return z.verifyEnd(j.State["mutation_started"] == true, str(scope["keeper_digest"]))
		})
		if e != nil {
			return deny(e)
		}
		if d["receipt_sha256"] != nil {
			modified, started = modified || d["modified"] == true, started || d["mutation_started"] == true
			e = legacy.WithApprovedReceipt(z.root, id, str(plan["plan_sha256"]), func() error {
				_, err := z.verifyEnd(started, str(scope["keeper_digest"]))
				return err
			})
			if e != nil {
				return deny(e)
			}
			d = shallow(d)
			d["fresh_native_verification"] = true
		}
	}
	d = shallow(d)
	d["command"] = "operation"
	d["subcommand"] = words[1]
	d["plan_path"] = path
	if d["goal_status"] == "complete" {
		return d, 0, true
	}
	return d, 1, true
}
