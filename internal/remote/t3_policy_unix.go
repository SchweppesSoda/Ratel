//go:build linux || darwin

package remote

import (
	"errors"
	"os"
	"runtime"
)

func t3PolicyAllows() bool {
	if runtime.GOOS == "darwin" {
		// Presence of managed preferences needs a platform-qualified policy
		// reader. This conservative result is only an unverified OpenCode hint.
		_, err := os.Lstat("/Library/Managed Preferences/com.t3tools.t3code.plist")
		return errors.Is(err, os.ErrNotExist) && jsonPolicyAllows("/Library/Application Support/T3Code/policy.json")
	}
	return jsonPolicyAllows("/etc/t3code/policy.json")
}
