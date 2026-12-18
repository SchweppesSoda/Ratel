package native

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// CindyAbsentLocations is read-only. Include legacy title entries, missing
// parents, filename/header conflicts and other threads claiming a missing path.
func CindyAbsentLocations(root string, locations map[string]string) (doc, error) {
	c := preparedSnapshot(root)
	if !c.hasDB || len(c.failures) != 0 || c.writeSchemaIssue != "" || len(locations) == 0 {
		return nil, unproven
	}
	claims := c.collectClaims()
	if claims.err != nil {
		return nil, claims.err
	}
	for _, id := range c.ids() {
		if _, ok := locations[strings.ToLower(id)]; ok {
			return nil, changed
		}
	}
	for id, raw := range locations {
		path := strings.TrimPrefix(raw, `\\?\`)
		if !canonicalRollout(root, id, path) || filepath.Clean(path) != path || claims.nameConflicts[id] || len(claims.indexed[legacy.PathSpelling(path)]) != 0 {
			return nil, unproven
		}
		if _, e := observed(path, "file"); !errors.Is(e, os.ErrNotExist) {
			return nil, changed
		}
	}
	if _, err := hostfs.DirectoryIdentity(root); err != nil {
		return nil, err
	}
	return emptyScope(c)
}

// CheckCindyWriters checks process routing for location-only transactions
// that have no app-server child to provide the native census.
func CheckCindyWriters(root string) error { return cindyTargetClosure(root, 0) }
