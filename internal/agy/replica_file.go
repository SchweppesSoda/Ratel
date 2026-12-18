package agy

import "path/filepath"

// PrivateReplicaFile reserves a fenced, private directory for one SQLite
// snapshot and returns its unpublished database name with a cleanup callback.
func PrivateReplicaFile(parent string) (string, func(), error) {
	dir, release, err := newReplicaSpace(parent)
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(dir, "copy.db"), release, nil
}
