//go:build linux || darwin

package skillmgr

import "os"

func createLink(src, dst string) error { return os.Symlink(src, dst) }
