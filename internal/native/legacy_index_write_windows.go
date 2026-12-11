package native

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func executeAggregate(initial *aggregateSnapshot, p, a doc) (doc, error) {
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return nil, fmt.Errorf("native transacted file namespace is unavailable: %w", e)
	}
	defer tx.Close()
	run := func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return aggregateWrite(initial, p, a, tx, mark)
	}
	if len(initial.trees) != 0 {
		return legacy.ExecuteIndexGroup(initial.root, p, tx, run)
	}
	return legacy.ExecuteBatch(initial.root, p, run)
}

// Enlist each approved directory before opening descendants. A failed rename
// may follow a successful lease of the other tree, so report cumulative effects.
func (s *aggregateSnapshot) fenceRollouts(tx *hostfs.FileTransaction, start func() error) (bool, error) {
	changedClock := false
	for _, name := range aggregateReserved {
		path := filepath.Join(s.root, name)
		id := s.trees[path]
		if id == nil {
			if err := tx.Reserve(path); err != nil {
				return changedClock, fmt.Errorf("cannot preserve absent %s: %w", name, err)
			}
			continue
		}
		dir, err := aggregateDirectory(tx, path, id)
		if err != nil {
			return changedClock, err
		}
		if !changedClock {
			if err = start(); err != nil {
				dir.Close()
				return false, err
			}
		}
		err = tx.FreezeNames(path)
		dir.Close()
		if err != nil {
			return changedClock, err
		}
		changedClock = true
	}
	return changedClock, nil
}

func aggregateWrite(initial *aggregateSnapshot, p, a doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	root, aid := initial.root, str(a["action_id"])
	r := legacy.BatchResult{Goal: "unknown", Details: doc{"counts": p["counts"]}}
	plan, e := legacy.BatchPlanLocation(root, str(p["operation_id"]))
	if e != nil {
		return r, e
	}
	control := filepath.Dir(filepath.Dir(filepath.Dir(plan)))
	stop, e := hostfs.FenceDirectory(control)
	if e != nil {
		return r, e
	}
	defer stop()
	stop, e = hostfs.FenceDirectory(root)
	if e != nil {
		return r, e
	}
	defer stop()
	database, e := aggregateDatabaseLease(root)
	if e != nil {
		return r, e
	}
	defer database.Close()
	owner := hostfs.NewProbe().Inspect(root, "native home", "dir").Info
	if owner == nil {
		return r, unproven
	}
	current, e := aggregateStat(root, owner)
	if e != nil || canonical(aggregateObject(current)) != canonical(aggregateObject(initial.owner)) {
		return r, changed
	}
	r.Modified, e = initial.fenceRollouts(tx, func() error { return mark(aid, "mutation_started", false) })
	if e != nil {
		return r, e
	}
	s, e := freezeAggregate(root)
	if e != nil {
		return r, fmt.Errorf("locked physical index inventory: %w", e)
	}
	if e = aggregateBefore(s, p, a); e != nil {
		return r, e
	}
	// Python approvals predate the full database and protection-root digests.
	// Carry the first observation into the locked portion of the same apply.
	if canonical(aggregateProof(s)) != canonical(aggregateProof(initial)) {
		return r, errors.New("native database or frontend locations changed between preflight and the original locked store")
	}
	if e = aggregateScope(preparedSnapshot(root), options{}); e != nil {
		return r, fmt.Errorf("locked full native scope: %w", e)
	}
	f, e := tx.OpenJournal(filepath.Join(root, aggregateName))
	if e != nil {
		return r, e
	}
	defer f.Close()
	held, e := aggregateHeldID(f)
	if e != nil || canonical(held) != canonical(aggregateObject(s.identity)) {
		return r, errors.New("the pinned aggregate file differs from the original approval")
	}
	if e = aggregateReadHeld(f, s.original); e != nil {
		return r, e
	}
	if e = aggregateHeldMetadata(f, s.identity); e != nil {
		return r, e
	}
	if e = desktopClosure(); e != nil {
		return r, e
	}
	backup, e := createAggregateBackup(control, p, a, s)
	if e != nil {
		return r, e
	}
	defer backup.close()
	details := doc{"codex_home": root, "index_path": s.path, "backup_id": backup.id, "backup_path": filepath.Join(backup.dir, aggregateRaw), "manifest_path": filepath.Join(backup.dir, aggregateManifest), "snapshot_fingerprint": s.fingerprint, "original_sha256": s.originalSHA, "new_sha256": s.expectedSHA, "removed_thread_ids": s.residual, "removed_line_count": len(s.removed), "temporary_backup_retained": true}
	proof := aggregateProof(s)
	r.Details["legacy_repair_proof"] = proof
	r.Details["execution_result"] = doc{"repair": details}
	// Staging occurs in an isolated stream view. Neither rollback nor process exit
	// can publish it before the durable attempt checkpoint and successful commit.
	if e = aggregateWriteHeld(f, s.desired); e != nil {
		return r, e
	}
	if e = f.Close(); e != nil {
		return r, e
	}
	if len(initial.trees) == 0 {
		// Historical tree-free plans mark the attempt after staging the
		// protected backup. Their original recovery boundary still applies.
		if e = mark(aid, "mutation_started", false); e != nil {
			return r, e
		}
		if e = tx.Commit(); e != nil {
			return r, fmt.Errorf("NTFS transaction outcome needs original-ID verification: %w", e)
		}
	} else if e = desktopClosure(); e != nil {
		return r, e
	}
	r.Modified = true
	if e = mark(aid, "mutation_observed", true); e != nil {
		return r, e
	}
	checked, e := aggregateVerify(root, p, a, proof, r.Details, "")
	if e != nil {
		return r, e
	}
	checked.Modified = true
	if e = mark(aid, "verified", true); e != nil {
		return r, e
	}
	if e = backup.discard(); e != nil {
		return r, fmt.Errorf("verified repair retains or requires inspection of its protected rollback material: %w", e)
	}
	details["temporary_backup_retained"] = false
	return checked, nil
}
