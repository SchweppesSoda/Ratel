//go:build !windows

package maintenance

import (
	"errors"
	"os"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func bundleLink(path string) (object, bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return nil, false, errors.New("bundle_reference_pointer_unknown")
	}
	id, ok := hostfs.Identity(path, info)
	if !ok {
		return nil, false, errors.New("bundle_filesystem_identity_unavailable")
	}
	to, err := os.Readlink(path)
	if err != nil {
		return nil, false, err
	}
	end, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, end) || !info.ModTime().Equal(end.ModTime()) {
		return nil, false, errors.New("bundle_reference_changed")
	}
	return object{"identity": jsonID(id), "mtime_ns": info.ModTime().UnixNano(), "target": to, "directory": false}, true, nil
}
