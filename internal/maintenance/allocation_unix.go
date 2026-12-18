//go:build darwin || linux

package maintenance

import (
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"os"
)

const isWindows = false

func redirected(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func allocation(_ string, _ os.FileInfo, id hostfs.IdentityInfo) *int64 {
	if id.Allocated < 0 {
		return nil
	}
	return &id.Allocated
}
