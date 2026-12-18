//go:build !windows

package agy

import "os"

func newReplicaSpace(parent string) (string, func(), error) {
	path, e := os.MkdirTemp(parent, "ratel-agy-scan-")
	if e != nil {
		return "", nil, e
	}
	st, e := os.Lstat(path)
	if e != nil {
		return "", nil, e
	}
	return path, func() {
		if clearReplicaSpace(path, st) {
			_ = os.Remove(path)
		}
	}, nil
}
