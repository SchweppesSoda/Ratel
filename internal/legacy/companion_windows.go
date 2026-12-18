package legacy

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// JointFrontendChild derives only the second batch. Optional Magpie stores
// follow the pair and remain bound to the same complete parent digest.
func JointFrontendChild(parent doc, client, writer string) (doc, error) {
	id := text(parent["operation_id"])
	batches := list(parent["child_batches"])
	if !strings.HasPrefix(id, "joint-"+client+"-") || len(batches) < 2 || !hashOK(parent, "plan_sha256") {
		return nil, errors.New("invalid joint frontend parent")
	}
	batch := obj(batches[1])
	deps := list(batch["depends_on"])
	if obj(batches[0])["child_operation_id"] != id+"-1" || batch["child_operation_id"] != id+"-2" ||
		len(deps) != 1 || deps[0] != id+"-1" {
		return nil, errors.New("invalid joint frontend dependency")
	}
	for i, raw := range batches[2:] {
		store := obj(raw)
		after := list(store["depends_on"])
		if obj(parent["magpie_evidence"])["schema_version"] != "ratel.magpie-companion.v1" ||
			store["mutation_family"] != "delete_magpie_records" || store["child_operation_id"] != fmt.Sprintf("%s-%d", id, i+3) ||
			len(after) != 2 || after[0] != id+"-1" || after[1] != id+"-2" {
			return nil, errors.New("invalid companion after the joint frontend")
		}
	}
	child, err := ChildDocument(parent, batch)
	if err != nil {
		return nil, err
	}
	child["writer"], child["parent_sha256"] = writer, parent["plan_sha256"]
	if client == "cindy" && writer == "cindy_joint_database" {
		// The joint reader reconstructs the parent from both proofs. Bind
		// independent lease clocks without expanding the Cindy write set.
		local := list(obj(parent["frontend"])["approved_directory_metadata"])
		if all := list(parent["approved_directory_metadata"]); len(all) > len(local) {
			child["independent_lease_clocks"] = all[len(local):]
		}
	}
	child["plan_sha256"], err = PlanHash(child)
	return child, err
}

// CompanionStep binds one physical store to its original parent and commits
// its after-image and observation in the same NTFS transaction. A cold reader
// can prove the commit even if termination left the final result unpublished.
func CompanionStep(parent doc, index int, dirs []any, apply bool, verify func() error, acquire func(*hostfs.FileTransaction) error, stage func(*hostfs.FileTransaction, func() error) error, before ...func() error) (doc, error) {
	fact := doc{"goal_status": "unknown", "mutation_started": false, "modified": false}
	batches := list(parent["child_batches"])
	project := index == 0 && len(batches) == 1 && parent["writer"] == "ratel.native-project.v1" && strings.HasPrefix(text(parent["operation_id"]), "project-")
	if index < 0 || index == 0 && !project || index >= len(batches) || verify == nil {
		return fact, errors.New("invalid companion batch")
	}
	b := obj(batches[index])
	root, cid := text(b["location"]), text(b["child_operation_id"])
	ids := list(b["action_ids"])
	family := text(b["mutation_family"])
	if !local(root) || b["storage_id"] != storageID(root) || len(ids) != 1 || text(ids[0]) == "" ||
		!(project && family == "delete_native_project" || !project && has(family, "delete_frontend_session", "delete_magpie_records")) || !hashOK(parent, "plan_sha256") {
		return fact, errors.New("invalid companion approval")
	}
	aid := text(ids[0])
	child := doc{
		"schema_version": "larj.child-operation-plan.v1", "operation_id": cid,
		"parent_operation_id": parent["operation_id"], "parent_sha256": parent["plan_sha256"],
		"target":          doc{"codex_home": root, "storage_id": b["storage_id"]},
		"mutation_family": family, "actions": []doc{{"action_id": aid, "kind": family}},
		"approved_directory_metadata": dirs,
	}
	digest, e := PlanHash(child)
	if e != nil {
		return fact, e
	}
	child["plan_sha256"] = digest
	uncertain := func(reason error) (doc, error) {
		m, s := ContendedBatchFacts(root, cid, digest)
		m2, s2, _ := InterruptedFacts(root, cid, digest)
		fact["goal_status"] = "unknown"
		fact["modified"] = fact["modified"] == true || m || m2
		fact["mutation_started"] = fact["mutation_started"] == true || s || s2
		return fact, reason
	}
	j, e := LookupBatch(root, cid)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return uncertain(e)
	}
	if e == nil {
		if !j.BoundTo(digest) {
			return uncertain(errors.New("companion journal belongs to another approval"))
		}
		fact["modified"], fact["mutation_started"] = j.MutationFacts()
		if j.Locked && j.State["phase"] == "executing" && j.DirectoryClockChanged(aid, dirs) {
			fact["modified"] = true
		}
		if j.PreviouslyCompleted() {
			fact["previously_completed"] = true
		}
		if j.CommitRecorded(aid) {
			if e = verify(); e != nil {
				return fact, e
			}
			delete(fact, "previously_completed")
			fact["goal_status"] = "complete"
			return fact, nil
		}
		// A rollback can advance NTFS directory clocks. Keep cumulative facts,
		// but distinguish that from a committed Desktop data mutation. Only a
		// fresh verification may settle a finished attempt under its original ID.
		if !apply && !j.Locked && j.Receipt == nil && family == "delete_frontend_session" && strings.HasPrefix(cid, "joint-native-") && j.State["mutation_started"] == true && !j.PreviouslyCompleted() {
			if j.Result["goal_status"] == "completed_with_residuals" && j.Result["desktop_before_verified"] == true {
				if len(before) == 1 {
					if e := before[0](); e != nil {
						return fact, e
					}
				}
				fact["desktop_before_verified"] = true
				fact["goal_status"] = "completed_with_residuals"
				return fact, nil
			}
			if len(before) == 1 && j.State["phase"] == "recovery_required" && j.Result["goal_status"] == "unknown" {
				return VerifyBatch(root, child, func(current BatchJournal) (BatchResult, error) {
					r := BatchResult{Goal: "unknown"}
					if current.Locked || current.Receipt != nil || current.PreviouslyCompleted() || current.State["phase"] != "recovery_required" || current.Result["goal_status"] != "unknown" {
						return r, errors.New("companion changed during verification")
					}
					for _, event := range current.Events {
						if has(text(event["event"]), "mutation_observed", "verified") {
							return r, errors.New("companion has commit evidence")
						}
					}
					if err := before[0](); err != nil {
						return r, err
					}
					r.Goal, r.ScanComplete, r.Details = "completed_with_residuals", true, doc{"desktop_before_verified": true}
					return r, nil
				})
			}
		}
		if j.Locked || fact["modified"] == true || fact["mutation_started"] == true || j.Receipt != nil {
			return fact, errors.New("unresolved companion attempt requires its original commit evidence")
		}
	}
	fact["goal_status"] = "ready"
	if !apply {
		// Check the shared store before dispatching a different child. The
		// write gate repeats admission at the actual transaction boundary.
		if family == "delete_magpie_records" {
			s, err := locate(root)
			if err == nil {
				err = s.locked(func(held bool) error {
					if held {
						return s.admit(cid)
					}
					return nil
				})
			}
			if err != nil {
				fact["goal_status"] = "blocked"
				return fact, err
			}
		}
		return fact, nil
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return fact, e
	}
	defer tx.Close()
	// A JSON-only Desktop has the same physical root as the provider. Its
	// file leases must span both gates without recursively taking that gate.
	if acquire != nil {
		if e = acquire(tx); e != nil {
			return fact, e
		}
	}
	result, e := executeFileGroup(root, child, tx, dirs, func(mark Checkpoint) (BatchResult, error) {
		r := BatchResult{Goal: "blocked"}
		start := func() error { return mark(aid, "mutation_started", false) }
		if err := stage(tx, start); err != nil {
			return r, err
		}
		if err := mark(aid, "mutation_observed", true); err != nil {
			return r, err
		}
		r.Modified = true
		if err := verify(); err != nil {
			return r, err
		}
		if err := mark(aid, "verified", false); err != nil {
			return r, err
		}
		r.Goal, r.ScanComplete, r.Verified = "complete", true, []string{aid}
		return r, nil
	})
	if e != nil {
		return uncertain(e)
	}
	if result["goal_status"] == "complete" {
		if e = verify(); e != nil {
			result["goal_status"], result["goal_satisfied"], result["previously_completed"] = "unknown", false, true
			return result, e
		}
	}
	return result, nil
}
