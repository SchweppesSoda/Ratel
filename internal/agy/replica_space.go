package agy

import (
	"os"
	"path/filepath"
)

// Keep cleanup restricted to the four SQLite names created by the replica.
func clearReplicaSpace(temp string, original os.FileInfo) bool {
	current, e := os.Lstat(temp)
	if e != nil || !os.SameFile(original, current) {
		return false
	}
	dir, e := os.OpenRoot(temp)
	if e != nil {
		return false
	}
	defer dir.Close()
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		name := filepath.Base("copy.db" + suffix)
		entry, e := dir.Lstat(name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !entry.Mode().IsRegular() {
			return false
		}
		if dir.Remove(name) != nil {
			return false
		}
	}
	return true
}
