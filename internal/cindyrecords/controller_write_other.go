//go:build !windows

package cindyrecords

import "github.com/SchweppesSoda/Ratel/internal/legacy"

func orphanRecords(options) (any, int) { return blocked("cindy_joint_windows_required") }

func controllerWrite(f cindyFrozen, expected doc, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	return legacy.BatchResult{}, bad("cindy_controller_single_file_commit_unavailable")
}
