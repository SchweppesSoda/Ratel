package legacy

import (
	"errors"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// ExecuteClaudeGroup commits the entire approved manifest and the original
// child's observation together, including the directory clocks on interruption.
func ExecuteClaudeGroup(root string, plan doc, tx *hostfs.FileTransaction, execute func(Checkpoint) (BatchResult, error)) (doc, error) {
	dirs := list(plan["approved_directory_metadata"])
	if tx == nil || plan["schema_version"] != "larj.child-operation-plan.v1" || plan["writer"] != "claude_joint_manifest" ||
		plan["mutation_family"] != "delete_claude_session" || obj(plan["target"])["codex_home"] != root || len(dirs) < 2 ||
		obj(dirs[0])["path"] != root || obj(dirs[1])["path"] != filepath.Join(root, "projects") || len(list(plan["actions"])) != 1 {
		return nil, errors.New("invalid Claude transaction scope")
	}
	return executeFileGroup(root, plan, tx, dirs, execute)
}
