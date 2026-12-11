package skillmgr

import (
	"fmt"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const manifestLimit = 1 << 20
const manifestCreate = "CREATE_DISCOVERY_MANIFEST"
const manifestUpdate = "UPDATE_DISCOVERY_MANIFEST"

func writesDiscovery(kind string) bool { return kind == manifestCreate || kind == manifestUpdate }

// The metadata reader rejects links, redirects, unstable files and oversized input.
func discoveryBytes(path string) ([]byte, error) {
	entry := hostfs.NewProbe().Inspect(path, "discovery manifest", "file")
	if entry.Status == "missing" {
		return nil, nil
	}
	if entry.Info == nil {
		return nil, fmt.Errorf("manifest unavailable (%s)", entry.Status)
	}
	return hostfs.ReadMetadata(path, entry.Info, manifestLimit)
}

func discoveryIdentity(path string) (document, error) {
	f, e := identity(path)
	if e != nil {
		return nil, e
	}
	raw, e := discoveryBytes(path)
	if e != nil {
		return nil, e
	}
	if raw != nil {
		f["sha256"] = hashBytes(raw)
	}
	return f, nil
}
func stepIdentity(kind, path string) (document, error) {
	if writesDiscovery(kind) {
		return discoveryIdentity(path)
	}
	return identity(path)
}
