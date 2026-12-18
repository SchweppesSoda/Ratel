package legacy

import (
	"errors"
	"reflect"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// WorkBuddyAttemptFacts is strictly historical. During a TxF namespace lease
// Windows may refuse the ordinary physical-root comparison even though the
// durable attempt in the checkout is already readable. Only two matching,
// bound snapshots may add facts to an unknown result. Never admit a writer
// or report completion through this path.
func WorkBuddyAttemptFacts(root, id, hash string) (modified, started bool) {
	modified, started, err := InterruptedFacts(root, id, hash)
	if err == nil || !operationID(id) || !validSHA(hash) {
		return modified, started
	}
	s, err := locate(root)
	if err != nil || s.checkBinding() != nil {
		return modified, started
	}
	first, err := s.loadBatch(id)
	if err != nil || !first.locked || first.plan["writer"] != "workbuddy_offline" || first.plan["plan_sha256"] != hash {
		return modified, started
	}
	second, err := s.loadBatch(id)
	if err != nil || !reflect.DeepEqual(first.raw, second.raw) || s.checkBinding() != nil {
		return modified, started
	}
	m, b := second.facts()
	return modified || m, started || b
}

// ExecuteWorkBuddyGroup holds each store's gate and durable attempt lock.
// Stage every observation in one transaction with the original files. A
// process death leaves all participating stores occupied until reconciled.
func ExecuteWorkBuddyGroup(plans []map[string]any, tx *hostfs.FileTransaction, execute func(Checkpoint) (BatchResult, error)) error {
	if tx == nil || execute == nil || len(plans) == 0 || len(plans) > 5 {
		return errors.New("invalid WorkBuddy transaction")
	}
	byRoot := map[string]doc{}
	for _, plan := range plans {
		root := text(obj(plan["target"])["codex_home"])
		if plan["schema_version"] != "larj.child-operation-plan.v1" || plan["writer"] != "workbuddy_offline" ||
			obj(plan["scope"])["client"] != "workbuddy" || len(list(plan["approved_directory_metadata"])) == 0 || !local(root) || byRoot[root] != nil {
			return errors.New("invalid WorkBuddy transaction scope")
		}
		byRoot[root] = plan
	}
	roots := make([]string, 0, len(plans))
	for root := range byRoot {
		roots = append(roots, root)
	}
	slices.Sort(roots)
	marks := make([]Checkpoint, len(plans))
	checkpoint := func(action, stage string, changed bool) error {
		for n := len(marks) - 1; n >= 0; n-- {
			if err := marks[n](action, stage, changed); err != nil {
				return err
			}
		}
		return nil
	}
	var enter func(int) (BatchResult, error)
	enter = func(i int) (BatchResult, error) {
		if i == len(roots) {
			return execute(checkpoint)
		}
		root := roots[i]
		plan := byRoot[root]
		var result BatchResult
		var runErr error
		_, err := executeFileGroupMember(root, plan, tx, list(plan["approved_directory_metadata"]), i == 0, func(mark Checkpoint) (BatchResult, error) {
			marks[i] = mark
			result, runErr = enter(i + 1)
			return result, runErr
		})
		if err != nil {
			return result, err
		}
		if marks[i] == nil {
			return result, errors.New("WorkBuddy batch already dispatched")
		}
		return result, runErr
	}
	_, err := enter(0)
	return err
}
