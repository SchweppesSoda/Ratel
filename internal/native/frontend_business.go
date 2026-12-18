package native

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

// Only Desktop uses this evidence. No payload in an independent store is
// a deletion target. Classify names before reading, including on cold load.
type profileLayout string

// These stable categories carry no user-controlled paths or SQLite errors.
type profileRisk string

func (r profileRisk) Error() string { return string(r) }
func (r profileRisk) Unwrap() error { return errOccupied }

const (
	paseoService profileLayout = "paseo_workspace_service"
	t3Service    profileLayout = "t3_project_service"
	paseoReplica profileLayout = "paseo_browser_replica"
	t3Replica    profileLayout = "t3_browser_replica"
	cindyLocal   profileLayout = "cindy_local_history"

	rejectedMember = -1
	protectedDir   = -2
	// Only the directory itself is a boundary. No consumer uses its children
	// for native recovery. Its root remains pinned against replacement.
	auxiliaryDir = -3
	// Credentials or ordinary service state with no native recovery consumer.
	// Check identity and exclude writers without requesting the contents.
	opaqueMember = -4
)

func businessLayout(src records.FrontendSource, home, roaming string, paths []string) profileLayout {
	if src.Configured || roaming == "" {
		return ""
	}
	has := func(name string) bool { return slices.Contains(paths, filepath.Join(src.Path, name)) }
	switch src.Kind {
	case records.Paseo:
		if src.Path == filepath.Join(home, ".paseo") && has("projects") {
			return paseoService
		}
	case records.T3:
		if src.Path == filepath.Join(home, ".t3") && has("userdata") && len(paths) > 1 {
			return t3Service
		}
	case records.Cindy:
		if src.Path == filepath.Join(roaming, "CindyGlobal") && has("codex-home") && has("codex-accounts") {
			return cindyLocal
		}
	case records.PaseoBrowser, records.T3Browser:
		if has("IndexedDB") && has("Local Storage") && has("Session Storage") && has("WebStorage") {
			if src.Kind == records.T3Browser && src.Path == filepath.Join(roaming, "t3code-v2") {
				return t3Replica
			}
			if src.Kind == records.PaseoBrowser && src.Path == filepath.Join(roaming, "Paseo") {
				return paseoReplica
			}
		}
	}
	return ""
}

func (layout profileLayout) member(root, path string) int {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || filepath.Join(root, rel) != path || hostfs.Local(path) != path {
		return rejectedMember
	}
	rel = filepath.ToSlash(rel)
	switch layout {
	case paseoService:
		switch rel {
		case "agents", "creations", "agent-requests", "agent-timelines", "schedules", "runtime", "runtime/managed-processes", "projects", "terminal-worker":
			return protectedDir
		case "projects/icons", "models", "desktop-attachments", "uploads", "cache":
			return auxiliaryDir
		case "daemon-keypair.json", "push-tokens.json", "daemon.log", "terminal-worker.log":
			return opaqueMember
		case "projects/workspaces.json", "projects/projects.json", "projects/workspace-labels.json":
			return 4 << 20
		case "config.json":
			return 64 << 10
		case "server-id":
			return 17
		}
		if name, ok := strings.CutPrefix(rel, "creations/"); ok {
			return (storageProof{layout: workspaceReceipts}).limit(name)
		}
	case t3Service:
		switch rel {
		case "userdata", "runtime", "userdata/backups", "userdata/imports", "userdata/snapshots":
			return protectedDir
		case "bin", "caches", "tools", "worktrees", "userdata/attachments", "userdata/themes", "userdata/logs", "userdata/secrets", "userdata/browser-artifacts":
			return auxiliaryDir
		case "usage-host-id", "userdata/anonymous-id", "userdata/environment-id", "userdata/keybindings.json", "userdata/client-settings.json", "userdata/desktop-settings.json", "userdata/settings.json", "userdata/usage-model-rates.json", "userdata/cli-command-first-launch", "userdata/shell-environment-cache.json", "userdata/connection-catalog.json":
			return opaqueMember
		case "userdata/statev2.sqlite", "userdata/statev2.sqlite-wal", "userdata/statev2.sqlite-shm":
			return 32 << 20
		case "userdata/server-owner.sqlite":
			return 0
		case "userdata/server-owner.sqlite-journal":
			return 512
		}
	case paseoReplica, t3Replica:
		return layout.browserMember(rel)
	case cindyLocal:
		return localHistoryMember(rel)
	}
	return rejectedMember
}

func (layout profileLayout) origin() string {
	if layout == t3Replica {
		return "t3code_app_0"
	}
	return "paseo_app_0"
}

func (layout profileLayout) browserMember(rel string) int {
	idb := "IndexedDB/" + layout.origin() + ".indexeddb."
	switch rel {
	case "IndexedDB", "Local Storage", "Local Storage/leveldb", "Session Storage", "WebStorage", idb + "leveldb", idb + "blob":
		return protectedDir
	case "Cache", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache", "Network", "Shared Dictionary", "logs", "blob_storage":
		return auxiliaryDir
	case "Preferences", "Local State", "window-state.json":
		return opaqueMember
	case "DIPS", "WebStorage/QuotaManager", "WebStorage/QuotaManager-journal", "WebStorage/QuotaManager-wal", "WebStorage/QuotaManager-shm":
		return 4 << 20
	}
	if layout == t3Replica {
		switch rel {
		case "v1-local-storage-imported":
			return 0
		case "gpu-cache-electron-version":
			return opaqueMember
		}
	}
	dir, name := filepath.ToSlash(filepath.Dir(rel)), filepath.Base(rel)
	if (dir == idb+"leveldb" || dir == "Local Storage/leveldb") && chromium.SessionStorageMember(name) {
		return 32 << 20
	}
	if dir == "Session Storage" && chromium.SessionStorageMember(name) {
		return 16 << 10
	}
	return rejectedMember
}

type businessProfile struct {
	root      string
	layout    profileLayout
	dirs      []any
	files     doc
	listing   map[string][]string
	scoped    bool
	remaining int64
}

// Inventory and the transaction use the same traversal. Do not substitute
// ordinary path enumeration for the transaction's nested directory handles.
func (p *businessProfile) collect(list directoryListing, dir string, paths []string) error {
	paths = p.relevant(paths)
	if len(p.dirs) > 128 || len(p.files)+len(paths) > 1024 {
		return unproven
	}
	slices.Sort(paths)
	p.listing[dir] = paths
	// Resolve every immediate role before opening any nested store.
	roles := make([]int, len(paths))
	for i, path := range paths {
		roles[i] = p.layout.member(p.root, path)
		if p.scoped {
			if p.layout == paseoService && filepath.Base(dir) == "agents" {
				if _, e := observed(path, "dir"); e == nil {
					roles[i] = protectedDir
				}
			}
		}
		if roles[i] == rejectedMember {
			switch filepath.Base(path) {
			case "plugins", "plugin-settings", "paseo.db", "workflows", "server-runtime.json", "Partitions", "Service Worker":
				return profileRisk("unverified_execution_or_recovery_source")
			}
			if dir == p.root {
				return profileRisk("unclassified_profile_member")
			}
			return profileRisk("unexpected_recovery_or_sidecar_member")
		}
	}
	for i, path := range paths {
		limit := roles[i]
		switch limit {
		case protectedDir, auxiliaryDir:
			meta, e := directoryEvidence(path)
			if e != nil {
				return e
			}
			p.dirs = append(p.dirs, meta)
			if limit == protectedDir {
				children, e := list(path, 1024)
				if e != nil {
					return e
				}
				if e = p.collect(list, path, children); e != nil {
					return e
				}
			}
		case opaqueMember:
			id, _, e := identity(path)
			if e != nil {
				return e
			}
			p.files[path] = doc{"file_id": id.Inode, "device": id.Device, "size": id.Size, "mtime": id.Modified}
		default:
			s, e := os.Lstat(path)
			if e != nil || !s.Mode().IsRegular() || s.Size() > int64(limit) || s.Size() > p.remaining {
				return unproven
			}
			p.remaining -= s.Size()
			p.files[path] = nil
		}
	}
	return nil
}

// Parse a bounded prefix and hash the full approved image through one handle.
func inspectedImage(path string, limit int, read func(io.Reader) error) (doc, error) {
	h := sha256.New()
	id, e := readFile(path, func(r io.Reader) error {
		l := io.LimitReader(r, int64(limit)+1)
		if err := read(io.TeeReader(l, h)); err != nil {
			return err
		}
		_, err := io.Copy(h, l)
		return err
	})
	if e != nil || id.Size > int64(limit) {
		return nil, unproven
	}
	return doc{"file_id": id.Inode, "device": id.Device, "sha256": hex.EncodeToString(h.Sum(nil))}, nil
}

func memberDigest(r io.Reader, limit int) (string, error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, int64(limit)+1))
	if err != nil || n > int64(limit) {
		return "", changed
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (p *businessProfile) qualify(list directoryListing, children []string) (doc, error) {
	if err := p.collect(list, p.root, children); err != nil {
		return nil, err
	}
	var err error
	switch p.layout {
	case paseoService:
		err = p.workspace()
	case t3Service:
		err = p.projects()
	case cindyLocal:
		err = p.history()
	case t3Replica, paseoReplica:
		err = p.replica()
	default:
		err = unproven
	}
	if err != nil {
		return nil, profileRisk(string(p.layout) + "_evidence_incomplete")
	}
	return p.seal(list)
}
func (p *businessProfile) seal(list directoryListing) (doc, error) {
	for path := range p.files {
		if p.files[path] != nil {
			continue
		}
		var digest string
		id, err := readFile(path, func(r io.Reader) error {
			var e error
			digest, e = memberDigest(r, p.layout.member(p.root, path))
			return e
		})
		if err != nil {
			return nil, errOccupied
		}
		p.files[path] = doc{"file_id": id.Inode, "device": id.Device, "sha256": digest}
	}
	for dir, before := range p.listing {
		after, e := list(dir, 4096)
		after = p.relevant(after)
		slices.Sort(after)
		if e != nil || !slices.Equal(after, before) {
			return nil, changed
		}
	}
	proof := doc{"approved_directory_metadata": p.dirs, "metadata_files": p.files, "profile_v2": string(p.layout)}
	if !validDirectoryProof(p.root, proof) {
		return nil, profileRisk("profile_layout_incomplete")
	}
	return proof, nil
}

func (layout profileLayout) valid(root string, dirs []any, files doc) bool {
	if hostfs.Local(root) != root || root == "" || len(dirs) < 3 || len(dirs) > 128 || len(files) == 0 || len(files) > 1024 {
		return false
	}
	seen := map[string]bool{}
	for i, raw := range dirs {
		info, _ := raw.(doc)
		name := str(info["path"])
		identity, _ := info["identity"].([]any)
		if len(info) != 2 || len(identity) != 2 || identity[0] == nil || identity[1] == nil || i == 0 && name != root || i == 1 && name != filepath.Dir(root) {
			return false
		}
		if i > 1 {
			role := layout.member(root, name)
			if layout == paseoService && filepath.Dir(name) == filepath.Join(root, "agents") {
				role = protectedDir
			}
			if !seen[filepath.Dir(name)] || seen[name] || (role != protectedDir && role != auxiliaryDir) {
				return false
			}
		}
		seen[name] = true
	}
	for path, raw := range files {
		f, _ := raw.(doc)
		if !seen[filepath.Dir(path)] || seen[path] || str(f["file_id"]) == "" || f["device"] == nil {
			return false
		}
		role := layout.member(root, path)
		if role == opaqueMember {
			if len(f) != 4 || f["mtime"] == nil || f["size"] == nil {
				return false
			}
		} else {
			fields := 3
			if layout == cindyLocal && path == filepath.Join(root, "cindy.db"+migrationSuffix) && f["migrations"] != nil {
				fields++
			}
			if role < 0 || len(f) != fields || !digestName.MatchString(str(f["sha256"])) {
				return false
			}
		}
	}
	has := func(rel string) bool { return files[filepath.Join(root, rel)] != nil }
	base := filepath.Base(root)
	switch layout {
	case cindyLocal:
		var active, location bool
		for file := range files {
			if filepath.Dir(file) == root && cindyStoreName.MatchString(filepath.Base(file)) && !strings.Contains(filepath.Base(file), ".bak.") && strings.HasSuffix(file, ".db") {
				active = true
			}
			if filepath.Base(filepath.Dir(file)) == "locations" {
				location = true
			}
		}
		return base == "CindyGlobal" && active && location && has("codex-home/state_5.sqlite")
	case t3Service:
		return base == ".t3" && has("userdata/statev2.sqlite") && has("userdata/server-owner.sqlite")
	case paseoService:
		return base == ".paseo" && has("server-id") && seen[filepath.Join(root, "creations")]
	case paseoReplica, t3Replica:
		return (layout == paseoReplica && base == "Paseo" || layout == t3Replica && base == "t3code-v2" && has("v1-local-storage-imported")) && has("IndexedDB/"+layout.origin()+".indexeddb.leveldb/CURRENT") && has("Local Storage/leveldb/CURRENT") && has("Session Storage/CURRENT") && has("WebStorage/QuotaManager")
	}
	return false
}
