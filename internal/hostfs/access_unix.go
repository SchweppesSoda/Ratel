//go:build !windows

package hostfs

import "os"

func copyAccess(tmp *os.File, destination string) error { return nil }
func finishMode(tmp *os.File, mode os.FileMode) error   { return tmp.Chmod(mode) }
func replace(root *os.Root, dir, src, dst string) error { return root.Rename(src, dst) }
func syncDirectory(root *os.Root) error {
	dir, e := root.Open(".")
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
