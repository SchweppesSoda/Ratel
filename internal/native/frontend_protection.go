package native

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

type frontendObstacle struct {
	source   records.FrontendSource
	occupied bool
	reason   string
}

type frontendObstacles []frontendObstacle

// Distinguish identical early refusals for different reviewed families.
// Observe names and physical IDs only. This is never a plan or evidence
// that the executable contents, record membership or leases were checked.
func rejectedSelection(o options) doc {
	ids := slices.Clone(o["record_id"])
	slices.Sort(ids)
	request := doc{"record_count": len(ids), "record_ids_sha256": sha([]byte(strings.Join(ids, "\n"))), "authorizes_delete": false}
	if root := hostfs.Local(val(o, "codex_home")); root != "" {
		request["codex_home"] = root
		if id, err := ownerID(root); err == nil {
			request["store_identity"] = id
		}
		if id, err := plainID(filepath.Join(root, "state_5.sqlite")); err == nil {
			request["database_identity"] = id
		}
	}
	if binary := hostfs.Local(val(o, "codex_bin")); binary != "" {
		request["codex_bin"] = binary
		if id, err := plainID(binary); err == nil {
			request["binary_identity"] = id
		}
	}
	return request
}

// Serialize only at the operation and inspection boundaries. Inspection
// fields are observations, never input to the authorization decision.
func (b frontendObstacle) report() doc {
	code, gap := "frontend_path_unverified", "Physical directory identity and membership"
	if b.occupied {
		code = "frontend_store_unqualified"
		switch b.source.Kind {
		case records.Paseo:
			gap = "Agent registrations, creation claims, timelines, schedules and pending requests"
		case records.T3:
			gap = "Provider history, projections, imported sessions, backups and resume cursors"
		case records.Cindy:
			gap = "Historical owners, execution devices, account locations, switches and backup databases"
		case records.PaseoBrowser:
			gap = "Replica payloads, external blobs, local and session storage and quota buckets"
		case records.T3Browser:
			gap = "Runtime bindings, opaque values, external blobs, local and session storage and quota buckets"
		case records.Orca:
			gap = "Managed homes, workspace recovery and journals"
		case records.Herdr:
			gap = "Pane ownership, session history and restore copies"
		default:
			gap = "Separate ownership of overlapping profile roots"
		}
	}
	result := doc{"blocker_code": code, "severity": "error", "scope": b.source.Path, "source_kind": string(b.source.Kind), "message": gap + " require verification and writer exclusion through commit.", "retryable": true}
	if b.reason != "" {
		result["risk"] = b.reason
	}
	if b.occupied {
		if id, err := ownerID(b.source.Path); err == nil {
			result["source_identity"] = id
		}
	}
	return result
}
func (b frontendObstacles) reports() []doc {
	out := make([]doc, len(b))
	for i, v := range b {
		out[i] = v.report()
	}
	return out
}

func (b frontendObstacles) Error() string {
	var paths []string
	for _, v := range b {
		path := v.source.Path
		if v.reason != "" {
			path += " (" + v.reason + ")"
		}
		paths = append(paths, path)
	}
	return "independent frontend protection required: " + strings.Join(paths, ", ")
}

// TxF name leases can advance both NTFS directory clocks, even on rollback.
func directoryEvidence(path string) (doc, error) {
	id, err := ownerID(path)
	if err != nil {
		return nil, err
	}
	return doc{"path": path, "identity": []any{id["device"], json.Number(str(id["file_id"]))}}, nil
}

var errOccupied = errors.New("nonempty independent frontend directory")

type directoryListing func(string, int) ([]string, error)

// Each role admits only its own immediate storage directories.
func storageNamespace(kind records.SourceKind, name string) bool {
	switch kind {
	case records.Cindy:
		return name == "codex-accounts"
	case records.Paseo:
		return name == "agents" || name == "creations" || name == "schedules" || name == "agent-timelines" || name == "agent-requests"
	case records.T3:
		return name == "userdata"
	case records.T3Browser, records.PaseoBrowser:
		return name == "IndexedDB" || name == "Local Storage" || name == "Session Storage"
	}
	return false
}

const (
	maxProfileFiles      = 64
	maxProfileDatabase   = 4 << 20
	projectHistoryLayout = "t3_project_baselines"
	cindyProjects        = "cindy_project_catalogs"
	workspaceReceipts    = "paseo_workspace_receipts"
	workspaceDaemon      = "paseo_workspace_daemon"
	sessionBootstrap     = "chromium_session_bootstrap"
)

// All children must be distinct direct descendants. A populated namespace
// comes first. Cindy's migration manifest instead belongs to the root.
func storageLeaf(path string, dirs []any, siblings records.SourceKind) string {
	if path == "" || hostfs.Local(path) != path || len(dirs) < 2 || len(dirs) > 7 {
		return ""
	}
	root, _ := dirs[0].(doc)
	parent, _ := dirs[1].(doc)
	if root["path"] != path || parent["path"] != filepath.Dir(path) {
		return ""
	}
	children := dirs[2:]
	if siblings == "" && len(children) > 1 || siblings != "" && len(children) < 2 && siblings != records.Cindy {
		return ""
	}
	seen := map[string]bool{}
	leaf := path
	for i, raw := range children {
		dir, _ := raw.(doc)
		name := str(dir["path"])
		if name == "" || hostfs.Local(name) != name || filepath.Dir(name) != path || seen[name] {
			return ""
		}
		if siblings != "" && !storageNamespace(siblings, filepath.Base(name)) {
			return ""
		}
		seen[name] = true
		if i == 0 && siblings != records.Cindy {
			leaf = name
		}
	}
	return leaf
}

// The stored approval constrains readers before any file is opened.
// The writer separately reconstructs the product evidence under lease.
func validDirectoryProof(path string, entry doc) bool {
	dirs, _ := entry["approved_directory_metadata"].([]any)
	if entry["consumer_v3"] != nil {
		return validConsumer(path, entry)
	}
	if v, ok := entry["profile_v2"]; ok {
		files, _ := entry["metadata_files"].(doc)
		return len(entry) == 3 && profileLayout(str(v)).valid(path, dirs, files)
	}
	siblings := records.SourceKind(str(entry["siblings_v1"]))
	fields := 2
	if _, ok := entry["siblings_v1"]; ok {
		if siblings == "" || len(dirs) < 3 {
			return false
		}
		fields++
	}
	leaf := storageLeaf(path, dirs, siblings)
	if leaf == "" {
		return false
	}
	layout, _ := entry["layout_v1"].(string)
	if _, exists := entry["layout_v1"]; exists {
		if layout == "" {
			return false
		}
		fields++
	}
	if len(entry) != fields {
		return false
	}
	if entry["empty_namespace"] == true {
		return layout == "" && leaf != path
	}
	if _, ok := entry["shared_tools"].(doc); ok {
		return layout == "" && len(dirs) == 2
	}
	files, _ := entry["metadata_files"].(doc)
	return (storageProof{layout, files}).valid(path, leaf)
}

// The layout controls both the authorized names and the maximum bytes that
// may be read under lease. A digest alone never authorizes another file.
type storageProof struct {
	layout string
	files  doc
}

func (p storageProof) valid(root, leaf string) bool {
	n := len(p.files)
	if n == 0 {
		return false
	}
	has := func(name string) bool { return p.files[filepath.Join(leaf, name)] != nil }
	switch p.layout {
	case "":
		if leaf == root {
			if n != 1 || !has("cindy.db"+migrationSuffix) {
				return false
			}
		} else if filepath.Base(leaf) != "userdata" || !has("server-owner.sqlite") || n != 1 && (n != 2 || !has("server-owner.sqlite-journal")) {
			return false
		}
	case cindyProjects:
		if leaf != root || n > 10 {
			return false
		}
	case projectHistoryLayout:
		if leaf == root || filepath.Base(leaf) != "userdata" || !has("statev2.sqlite") || n > 1 && !has("server-owner.sqlite") {
			return false
		}
	case workspaceReceipts, workspaceDaemon:
		if p.layout == workspaceDaemon {
			if p.files[filepath.Join(root, "server-id")] == nil {
				return false
			}
			n--
		}
		if leaf == root || filepath.Base(leaf) != "creations" || n < 2 || n%2 != 0 || n > maxProfileFiles {
			return false
		}
	case sessionBootstrap:
		if leaf == root || filepath.Base(leaf) != "Session Storage" || n < 3 || n > 6 || !has("CURRENT") {
			return false
		}
	default:
		return false
	}
	for path, raw := range p.files {
		f, _ := raw.(doc)
		parent := leaf
		if p.layout == workspaceDaemon && filepath.Base(path) == "server-id" {
			parent = root
		}
		if hostfs.Local(path) != path || filepath.Dir(path) != parent || p.limit(filepath.Base(path)) < 0 ||
			str(f["file_id"]) == "" || f["device"] == nil || !digestName.MatchString(str(f["sha256"])) {
			return false
		}
	}
	return true
}

func (p storageProof) limit(name string) int {
	switch p.layout {
	case "", cindyProjects:
		if name == "cindy.db"+migrationSuffix {
			return 1 << 20
		}
		if p.layout == cindyProjects {
			if cindyStoreName.MatchString(name) {
				return maxProfileDatabase
			}
			return -1
		}
		fallthrough
	case projectHistoryLayout:
		switch name {
		case "server-owner.sqlite":
			return 0
		case "server-owner.sqlite-journal":
			return 512
		case "statev2.sqlite":
			if p.layout == projectHistoryLayout {
				return maxProfileDatabase
			}
		}
	case workspaceReceipts, workspaceDaemon:
		if name == "server-id" && p.layout == workspaceDaemon {
			return 17
		}
		if _, ext, ok := creationName(name); ok {
			if ext == "claim" {
				return 64
			}
			return 1 << 20
		}
	case sessionBootstrap:
		if chromium.SessionStorageMember(name) {
			return 16 << 10
		}
	}
	return -1
}

// A complete storage namespace can only be admitted by proving the role
// of every member. Keep that role and the file identities in the approval.
func qualifyStorage(src records.FrontendSource, child, home, roaming string, entries []string) (*storageProof, error) {
	var err error
	files := doc{}
	proof := &storageProof{}
	switch {
	case src.Kind == records.T3 && !src.Configured && roaming != "" && child == filepath.Join(home, ".t3", "userdata"):
		path := filepath.Join(child, "statev2.sqlite")
		projects := slices.Contains(entries, path)
		if !projects || len(entries) > 1 {
			files, err = idleOwner(child)
		}
		if err == nil && projects && len(entries) == len(files)+1 {
			files[path], err = closedDatabase(path, t3schema.ProjectHistory)
			proof.layout = projectHistoryLayout
		}
	case src.Kind == records.Paseo && filepath.Base(child) == "creations":
		err = scanCreations(entries, nil, files)
		proof.layout = workspaceReceipts
	case src.Kind == records.PaseoBrowser || src.Kind == records.T3Browser:
		return sessionEvidence(child, entries)
	default:
		return nil, errOccupied
	}
	if err != nil || len(files) != len(entries) {
		return nil, errOccupied
	}
	for _, file := range entries {
		if files[file] == nil {
			return nil, errOccupied
		}
	}
	proof.files = files
	return proof, nil
}

func sessionEvidence(dir string, entries []string) (*storageProof, error) {
	if len(entries) > 6 || filepath.Base(dir) != "Session Storage" {
		return nil, errOccupied
	}
	p := &storageProof{sessionBootstrap, doc{}}
	image := map[string][]byte{}
	for _, file := range entries {
		name := filepath.Base(file)
		limit := p.limit(name)
		if limit < 0 || filepath.Dir(file) != dir {
			return nil, errOccupied
		}
		meta, b, e := fileImage(file, int64(limit))
		if e != nil {
			return nil, errOccupied
		}
		image[name], p.files[file] = b, meta
	}
	if !chromium.SessionStorageBootstrap(dir, image) {
		return nil, errOccupied
	}
	return p, nil
}

func requiresGuardedListing(entry doc) bool {
	return entry["metadata_files"] != nil || entry["empty_namespace"] == true
}

func qualifyDirectory(src records.FrontendSource, home, roaming string, list directoryListing) (doc, error) {
	path := src.Path
	if src.Kind == records.ConflictingRoots {
		return nil, errOccupied
	}
	root, err := directoryEvidence(path)
	if err != nil {
		return nil, err
	}
	parent, err := directoryEvidence(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	clocks := []any{root, parent}
	children, err := list(path, 4096)
	if err != nil {
		return nil, err
	}
	shared := src.Kind == records.Cindy && !src.Configured && roaming != "" && path == filepath.Join(roaming, "Cindy")
	if len(children) == 0 || shared {
		tools := doc{}
		for _, child := range children {
			switch filepath.Base(child) {
			case "shared-skill-mutation-locks", "shared-system-skills", "shared-worktree-recycle-journals":
				id, err := ownerID(child)
				if err != nil {
					return nil, err
				}
				tools[filepath.Base(child)] = id
			default:
				return nil, errOccupied
			}
		}
		return doc{"approved_directory_metadata": clocks, "shared_tools": tools}, nil
	}
	if layout := businessLayout(src, home, roaming, children); layout != "" {
		p := businessProfile{root: path, layout: layout, dirs: clocks, files: doc{}, listing: map[string][]string{}, remaining: 256 << 20}
		return p.qualify(list, children)
	}
	if len(children) > 10 {
		return nil, errOccupied
	}
	var proof *storageProof
	var empty []any
	// At most one nonempty namespace has a qualified metadata reader.
	// Every other child must independently prove empty membership.
	slices.Sort(children)
	server := filepath.Join(path, "server-id")
	hasServer := src.Kind == records.Paseo && slices.Contains(children, server)
	if src.Kind == records.Cindy && !src.Configured && roaming != "" && path == filepath.Join(roaming, "CindyGlobal") {
		proof, err = cindyProfile(path, children)
		if err != nil {
			return nil, errOccupied
		}
	}
	for _, child := range children {
		if hasServer && child == server {
			continue
		}
		if proof != nil && proof.files[child] != nil {
			continue
		}
		if !storageNamespace(src.Kind, filepath.Base(child)) {
			return nil, errOccupied
		}
		sub, e := directoryEvidence(child)
		if e != nil {
			return nil, errOccupied
		}
		entries, e := list(child, maxProfileFiles)
		if e != nil {
			return nil, errOccupied
		}
		if len(entries) == 0 {
			empty = append(empty, sub)
		} else {
			if proof != nil {
				return nil, errOccupied
			}
			proof, e = qualifyStorage(src, child, home, roaming, entries)
			if e != nil {
				return nil, e
			}
			clocks = append(clocks, sub)
		}
		again, e := list(child, maxProfileFiles)
		if e != nil || !same(entries, again) {
			return nil, changed
		}
	}
	if hasServer {
		if proof == nil || proof.layout != workspaceReceipts {
			return nil, errOccupied
		}
		meta, raw, e := fileImage(server, 17)
		if e != nil || !paseoServerID.Match(raw) {
			return nil, errOccupied
		}
		proof.layout = workspaceDaemon
		proof.files[server] = meta
	}
	evidence := doc{}
	if proof == nil {
		evidence["empty_namespace"] = true
	} else {
		evidence["metadata_files"] = proof.files
		if proof.layout != "" {
			evidence["layout_v1"] = proof.layout
		}
	}
	if len(children) > 1 && len(empty) > 0 {
		evidence["siblings_v1"] = string(src.Kind)
	}
	clocks = append(clocks, empty...)
	after, err := list(path, 4096)
	slices.Sort(after)
	if err != nil || !same(children, after) {
		return nil, changed
	}
	evidence["approved_directory_metadata"] = clocks
	if !validDirectoryProof(path, evidence) {
		return nil, unproven
	}
	return evidence, nil
}

// A partial review is useful to inventory, never to a writer.
type frontendReview struct {
	sources   []records.FrontendSource
	absent    []string
	guardable doc
	blocks    frontendObstacles
}

// A refusal retains the original review. Rediscovery when formatting the
// result could silently substitute another configured or vacant location.
func (r *frontendReview) Error() string { return r.blocks.Error() }
func (r *frontendReview) Unwrap() error { return r.blocks }

func (r frontendReview) scopeDigest() string {
	fields := doc{"sources": r.sources, "absent": r.absent, "guardable": r.guardable}
	risks := map[string]string{}
	for _, b := range r.blocks {
		if b.reason != "" {
			risks[b.source.Path] = b.reason
		}
	}
	if len(risks) > 0 {
		fields["risks"] = risks
	}
	return hash(fields)
}

func desktopProtection(o options, home, target string, list directoryListing, ids ...string) ([]string, doc, error) {
	return independentProtection(o, home, target, frontendApproval{listing: list}, ids...)
}

func independentProtection(o options, home, target string, front frontendApproval, ids ...string) ([]string, doc, error) {
	r, err := reviewIndependent(o, home, target, front, ids...)
	if err != nil {
		return nil, nil, err
	}
	if len(r.blocks) != 0 {
		return nil, nil, &r
	}
	return r.absent, r.guardable, nil
}

// Resolve final handle names before comparing either ancestry. A nested
// native store would otherwise disappear below a cache or tools boundary.
func separateRoots(target, path string) bool {
	a, e := legacy.PhysicalPath(target)
	if e != nil {
		return false
	}
	b, e := legacy.PhysicalPath(path)
	if e != nil {
		return false
	}
	a, b = legacy.PathSpelling(a), legacy.PathSpelling(b)
	return a != "" && b != "" && a != b && !strings.HasPrefix(a, b+string(filepath.Separator)) && !strings.HasPrefix(b, a+string(filepath.Separator))
}

func reviewFrontends(o options, home, target string, list directoryListing, ids ...string) (frontendReview, error) {
	return reviewIndependent(o, home, target, frontendApproval{listing: list}, ids...)
}

func reviewIndependent(o options, home, target string, front frontendApproval, ids ...string) (frontendReview, error) {
	var r frontendReview
	list := front.listing
	if list == nil {
		list = names
	}
	sources, err := records.DiscoverFrontendSources(o, home, "", "")
	if err != nil {
		return r, err
	}
	if len(sources) == 0 {
		return r, unproven
	}
	appdata := os.Getenv("APPDATA")
	r.sources = sources
	r.absent = []string{}
	for _, source := range sources {
		path := source.Path
		// Only the exact, participating profile has its own joint lease.
		// Keep alias and nested consumer conflicts in the discovery set.
		if front.cindyJoint() && source.Kind == records.Cindy && path == front.profile && !source.Configured {
			continue
		}
		_, err := observed(path, "dir")
		if errors.Is(err, os.ErrNotExist) {
			r.absent = append(r.absent, path)
			continue
		}
		var evidence doc
		if err == nil && target != "" && (!separateRoots(target, path) || front.cindyJoint() && !separateRoots(front.profile, path)) {
			r.blocks = append(r.blocks, frontendObstacle{source: source, reason: "native_profile_overlap_or_alias"})
			continue
		}
		if err == nil {
			var entries []string
			entries, err = list(path, 4096)
			if err == nil {
				if layout := businessLayout(source, home, appdata, entries); layout != "" && target != "" {
					evidence, err = consumerProof(source, target, ids, list, layout, entries)
				} else {
					evidence, err = qualifyDirectory(source, home, appdata, list)
				}
			}
		}
		if err == nil {
			if r.guardable == nil {
				r.guardable = doc{}
			}
			r.guardable[path] = evidence
			continue
		}
		block := frontendObstacle{source: source, occupied: errors.Is(err, errOccupied)}
		var risk profileRisk
		if errors.As(err, &risk) {
			block.reason = string(risk)
		}
		r.blocks = append(r.blocks, block)
	}
	return r, nil
}
