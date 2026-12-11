package records

import (
	"os"
	"syscall"
)

func unixMeta(info os.FileInfo) (uint32, int64, uint32) {
	s := info.Sys().(*syscall.Stat_t)
	return s.Mode, s.Ctim.Nano(), 0
}
