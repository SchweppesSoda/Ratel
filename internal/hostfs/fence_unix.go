//go:build !windows

package hostfs

import (
	"errors"
	"os"
)

// POSIX callers hold an os.Root and use its descriptor-relative operations.
func FenceDirectory(dir string) (func(), error) {
	if NewProbe().Inspect(dir, "directory fence", "dir").Info == nil {
		return nil, errors.New("directory fence unavailable")
	}
	return func() {}, nil
}
func publishClaim(root *os.Root, dir, tmp, name string) error { return root.Link(tmp, name) }
