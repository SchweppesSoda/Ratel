//go:build windows

package native

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func openImage(path string) (*os.File, error) {
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return nil, errors.New("native dispatch requires a Windows executable image")
	}
	return hostfs.OpenReadLease(path)
}
func bindImage(cmd *exec.Cmd, _ *os.File) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
