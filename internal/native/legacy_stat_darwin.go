package native

import (
	"os"
	"syscall"
)

func aggregateFstat(_ *os.File, _ doc) error { return nil }
func aggregateSystemStat(i os.FileInfo) (uint64, int64, any, bool) {
	d, ok := i.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, nil, false
	}
	return uint64(d.Mode), d.Ctimespec.Nano(), nil, true
}
