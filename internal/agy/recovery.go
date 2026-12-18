package agy

import "github.com/SchweppesSoda/Ratel/internal/hostfs"

func cleanupAbsent(a approved) error {
	if hostfs.NewProbe().Inspect(a.recovery, "Antigravity recovery", "dir").Status == "missing" {
		return nil
	}
	return failure("recovery_images_unqualified")
}
