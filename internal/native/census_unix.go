//go:build !windows && !linux

package native

import "errors"

func desktopClosure() error { return desktopClosureExcept(0) }

// A child is eligible for exclusion only while Ratel holds its process and
// the approved executable, after checking both file identity and contents.
func desktopClosureExcept(ownedPID int) error {
	return errors.New("desktop process attribution is unavailable on this operating system")
}
