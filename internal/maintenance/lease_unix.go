//go:build darwin || linux

package maintenance

import "errors"

func t3MaintenanceClosed(string) error { return errors.New("maintenance_windows_exclusion_required") }
func workBuddyClosed(string) error     { return errors.New("maintenance_windows_exclusion_required") }
func (*operation) bundleClosed() error { return errors.New("maintenance_windows_exclusion_required") }
func (*operation) executeBundleGroup(func() error) (object, error) {
	return nil, errors.New("maintenance_windows_exclusion_required")
}
func (*operation) executeCrashGroup(func(string) error) (object, error) {
	return nil, errors.New("maintenance_windows_exclusion_required")
}

type leases struct{}

func newLeases() *leases { return &leases{} }
func (*leases) prepareCrashQueue(*operation) error {
	return errors.New("maintenance_windows_exclusion_required")
}
func (*leases) close() error { return nil }
func (*leases) acquire(string, object, bool) error {
	return errors.New("maintenance_windows_exclusion_required")
}
func (*leases) dispose(object) error { return errors.New("maintenance_windows_exclusion_required") }
func freeBytes(string) (int64, bool) { return 0, false }
