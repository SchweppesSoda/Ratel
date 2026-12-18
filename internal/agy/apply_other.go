//go:build !windows

package agy

func applyNative(a approved, o map[string][]string, mark func(string, bool) error) error {
	return failure("file_lease_platform_unqualified")
}
func discardRecovery(a approved) error { return cleanupAbsent(a) }
