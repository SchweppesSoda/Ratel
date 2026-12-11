package legacy

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// LookupOfficeBatch keeps a previously observed child visible during another
// child's dispatch. The error still bars completion and all new dispatches.
func LookupOfficeBatch(root, id string) (BatchJournal, error) {
	j, err := LookupBatch(root, id)
	if err == nil || !operationID(id) {
		return j, err
	}
	snapshot, readErr := contendedJournal(root, id)
	if readErr != nil {
		return j, err
	}
	return snapshot, err
}

// ExecuteOfficeGroup requires all three original journals, including the
// not-yet-started peers, before the first dispatch. Each store retains its
// own gate and history. A sealed earlier commit can be observed even if its
// process exited before releasing apply.lock. Never remove that marker.
func ExecuteOfficeGroup(plans []map[string]any, phase int, tx *hostfs.FileTransaction, dirs []any, execute func(Checkpoint) (BatchResult, error)) (map[string]any, error) {
	invalid := errors.New("office original batch or physical gate unavailable")
	if len(plans) != 3 || phase < 0 || phase >= len(plans) || tx == nil || len(dirs) == 0 || execute == nil {
		return nil, invalid
	}
	roots := make([]string, len(plans))
	parent := text(plans[0]["parent_operation_id"])
	for i, p := range plans {
		root := text(obj(p["target"])["codex_home"])
		if !operationID(parent) || p["parent_operation_id"] != parent || !operationID(text(p["operation_id"])) || p["writer"] != "qwenwork_offline" ||
			p["schema_version"] != "larj.child-operation-plan.v1" || !hashOK(p, "plan_sha256") || !local(root) || slices.Contains(roots[:i], root) {
			return nil, invalid
		}
		roots[i] = root
	}
	var result doc
	var hold func(int) error
	hold = func(i int) error {
		if i == len(plans) {
			var err error
			result, err = executeFileGroup(roots[phase], plans[phase], tx, dirs, execute)
			return err
		}
		s, err := locate(roots[i])
		if err != nil {
			return err
		}
		// executeFileGroup normally accepts new plans. Pin all existing
		// journal directories first so a missing attempt cannot be recreated.
		id := text(plans[i]["operation_id"])
		release, err := hostfs.FenceDirectory(filepath.Join(s.operations, id))
		if err != nil {
			return err
		}
		defer release()
		if i == phase {
			return hold(i + 1)
		}
		return s.locked(func(held bool) error {
			if !held {
				return invalid
			}
			j, err := s.loadBatch(id)
			if err != nil {
				return err
			}
			binding := j.plan
			if binding == nil {
				binding = j.receipt
			}
			if binding["plan_sha256"] != plans[i]["plan_sha256"] {
				return invalid
			}
			if err = s.admit(id); err != nil {
				return err
			}
			modified, started := j.facts()
			if i < phase {
				actions := list(j.plan["actions"])
				observed := len(actions) == 1 && j.public().MutationObserved(text(obj(actions[0])["action_id"]))
				if !modified || !started || !observed && j.receipt["goal_status"] != "complete" {
					return invalid
				}
			} else if j.locked || modified || started || j.state["current_action_state"] != "not_started" || !has(text(j.state["phase"]), "preflight", "blocked") {
				return invalid
			}
			return hold(i + 1)
		})
	}
	err := hold(0)
	return result, err
}
