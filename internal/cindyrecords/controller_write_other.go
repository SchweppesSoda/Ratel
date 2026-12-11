//go:build !windows

package cindyrecords

import "github.com/SchweppesSoda/Ratel/internal/legacy"

func controllerWrite(f cindyFrozen, expected doc, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	return legacy.BatchResult{}, bad("cindy_controller_single_file_commit_unavailable")
}
