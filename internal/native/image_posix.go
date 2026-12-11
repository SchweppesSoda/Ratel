//go:build !windows

package native

import (
	"os"
	"os/exec"
	"runtime"
)

func openImage(path string) (*os.File, error) { return os.Open(path) }
func bindImage(cmd *exec.Cmd, f *os.File) {
	// The kernel executes the original open inode even if its name is replaced.
	cmd.ExtraFiles = []*os.File{f}
	cmd.Path = "/dev/fd/3"
	if runtime.GOOS == "linux" {
		cmd.Path = "/proc/self/fd/3"
	}
}
