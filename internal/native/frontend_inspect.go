package native

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

// This read-only projection has no path to an approval or a writer lease.
// Return only IDs from the explicit inventory, never unselected identifiers.
type referenceProbe struct {
	selected   map[string]bool
	hits       map[string]map[string]bool
	counts     map[string]int
	nativeHome hostfs.IdentityInfo
	cindyIndex cindyHistory
	inspected  inspectedMembers
}

// Only group digests leave the inspection. Reuse evidence already collected
// by each reader, including members below otherwise unchanged directories.
type inspectedMembers map[string]map[string]string

func (m inspectedMembers) track(group, path, stamp string) {
	if m == nil {
		return
	}
	if m[group] == nil {
		m[group] = map[string]string{}
	}
	m[group][path] = stamp
}

func (p *referenceProbe) match(field, value string) {
	for _, id := range desktopUUID.FindAllString(strings.ToLower(value), -1) {
		if p.selected[id] {
			if p.hits[id] == nil {
				p.hits[id] = map[string]bool{}
			}
			p.hits[id][field] = true
		}
	}
}

// Other platforms retain the existing conservative census.
var targetClosure = func(root string, owned int) error { return desktopClosureExcept(owned) }
var cindyTargetClosure = func(root string, owned int) error { return desktopClosureExcept(owned) }

func inspectProtection(o options, targets []doc, root string) doc {
	report := doc{"status": "unavailable", "selected_count": len(targets), "authorizes_delete": false, "writer_exclusion": false, "client_closure_proven": false}
	if targetClosure(root, 0) != nil {
		report["client_check"] = "running_or_unverified"
	} else {
		report["client_check"] = "no_blocking_image_observed"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return report
	}
	selected := map[string]bool{}
	for _, t := range targets {
		id := str(t["native_thread_id"])
		if !IsThreadID(id) {
			report["reason"] = "non_uuid_target"
			return report
		}
		selected[id] = true
	}
	if len(selected) == 0 || len(selected) > 4096 {
		report["reason"] = "selection_outside_inspection_budget"
		return report
	}
	nativeHome, err := hostfs.DirectoryIdentity(root)
	if err != nil {
		report["reason"] = "native_root_unverified"
		return report
	}
	review, err := reviewFrontends(frontOptions(o), home, root, nil, keys(selected)...)
	if err != nil {
		report["reason"] = "source_discovery_incomplete"
		return report
	}
	sources := []doc{}
	report["frontend_scope_sha256"] = review.scopeDigest()
	report["absent_count"] = len(review.absent)
	report["guardable_count"] = len(review.guardable)
	// Keep qualified sources visible without claiming an exhaustive
	// historical reference search or widening the deletion scope.
	retained := []doc{}
	for _, source := range review.sources {
		entry, _ := review.guardable[source.Path].(doc)
		if entry == nil {
			continue
		}
		item := doc{"scope": source.Path, "source_kind": string(source.Kind), "blocks_delete": false, "deletion_authorized": false}
		for _, field := range []string{"consumer_v3", "profile_v2", "layout_v1"} {
			if entry[field] != nil {
				item["evidence"] = field
				item["role"] = entry[field]
			}
		}
		retained = append(retained, item)
	}
	report["retained_sources"] = retained
	for _, block := range review.blocks {
		item := block.report()
		item["blocks_delete"] = true
		item["coverage"] = "unavailable"
		item["reference_status"] = "unknown"
		if block.occupied {
			p := referenceProbe{selected: selected, hits: map[string]map[string]bool{}, counts: map[string]int{}, nativeHome: nativeHome}
			p.inspect(block.source, item)
		}
		sources = append(sources, item)
	}
	report["sources"] = sources
	if end, e := hostfs.DirectoryIdentity(root); e != nil || !end.SameObject(nativeHome) {
		report["reason"] = "native_root_changed"
		return report
	}
	report["status"] = "snapshot_only"
	if len(sources) > 0 {
		report["status"] = "blocked"
	}
	return report
}

func (p *referenceProbe) inspect(source records.FrontendSource, d doc) {
	p.inspected = inspectedMembers{}
	path := source.Path
	d["reference_status"] = "unknown"
	if source.Kind == records.ConflictingRoots {
		d["inspection_issue"] = "conflicting_source_roots"
		return
	}
	entries, e := names(path, 4096)
	if e != nil {
		d["inspection_issue"] = "root_enumeration_failed"
		return
	}
	before, physicalErr := profileMembers(path, entries)
	if physicalErr == nil && d["source_identity"] != nil && !same(d["source_identity"], doc{"device": before[path].Device, "file_id": before[path].Inode}) {
		d["inspection_issue"] = "source_identity_changed"
		return
	}
	for _, entry := range entries {
		name := strings.ToLower(filepath.Base(entry))
		switch name {
		case "agents", "creations", "agent-requests", "schedules", "agent-timelines", "userdata", "codex-accounts", "indexeddb", "local storage", "session storage", "webstorage":
			continue
		}
		p.counts["other_root_entries"]++
		for _, tag := range []string{"backup", "import", "restore", "recover", "timeline", "session", "agent", "sqlite", "storage"} {
			if strings.Contains(name, tag) {
				p.counts["other_"+tag+"_entries"]++
			}
		}
	}
	var err error
	switch source.Kind {
	case records.Paseo:
		p.members("root_", entries,
			"agents|creations|agent-timelines|agent-requests|schedules|projects|workspaces|runtime|plugins|"+
				"plugin-settings|uploads|terminal-worker|terminal-worker.log|daemon.log|server-id|"+
				"daemon-keypair.json|config.json|config.json.bak|push-tokens.json|local-credential|paseo.pid|"+
				"paseo.db|paseo.db-wal|paseo.db-shm|models|finish-subscriptions.json|desktop-attachments")
		d["domain"] = "paseo_registry_and_creations"
		d["unchecked"] = "Timeline and queue payloads, schedule and legacy request contents and other recovery stores"
		err = p.paseo(path)
	case records.T3:
		p.members("root_", entries,
			"userdata|dev|caches|workflows|worktrees|runtime|tools|source|usage-host-id|bin|logs|updates")
		d["domain"] = "t3_provider_metadata"
		d["unchecked"] = "Imported file contents, message bodies, backups and unrecognized restoration data"
		err = p.t3(path)
	case records.Cindy:
		p.members("root_", entries,
			"codex-accounts|owners|codex-home|logs|backups|history|worktrees|automation|shared-system-skills|"+
				"shared-skill-mutation-locks|shared-worktree-recycle-journals")
		d["domain"] = "cindy_sdk_switches_and_locations"
		d["unchecked"] = "Account registry bindings, other native homes, device ownership and unrecognized restore paths"
		err = p.cindy(path)
	case records.PaseoBrowser, records.T3Browser:
		p.members("root_", entries,
			"IndexedDB|Local Storage|Session Storage|WebStorage|Cache|Code Cache|GPUCache|DawnGraphiteCache|"+
				"DawnWebGPUCache|DIPS|DIPS-wal|DIPS-shm|Network|Preferences|Local State|Shared Dictionary|"+
				"Service Worker|blob_storage|Partitions|extensions|logs|window-state.json|File System|"+
				"v1-local-storage-imported|gpu-cache-electron-version")
		origin := "t3code_app_0"
		if source.Kind == records.PaseoBrowser {
			origin = "paseo_app_0"
		}
		d["domain"] = origin + "_indexeddb_keys"
		d["unchecked"] = "Opaque strings and objects, unrecognized fields, external content and other stores"
		err = p.indexReferences(path, origin, d)
	default:
		return
	}
	after, e := names(path, 4096)
	if e != nil || !same(entries, after) {
		d["root_members_issue"] = "listing_changed_or_unavailable"
		err = changed
	} else {
		current, e := profileMembers(path, after)
		if physicalErr != nil || e != nil {
			d["root_members_issue"] = "identity_or_alias_unverified"
			err = changed
		} else if !same(current, before) {
			d["root_members_issue"] = "changed"
			earlier, later := memberFingerprints(source, before), memberFingerprints(source, current)
			groups := []string{}
			for _, group := range keys(earlier) {
				if earlier[group] != later[group] {
					groups = append(groups, group)
				}
			}
			d["changed_member_groups"] = groups
			err = changed
		} else {
			d["root_members_stable"] = true
			stamps := memberFingerprints(source, current)
			for group, proofs := range p.inspected {
				stamps[group] = hash(proofs)
			}
			d["member_fingerprints"] = stamps
		}
	}
	if len(p.hits) > 0 {
		fields := doc{}
		for id, found := range p.hits {
			fields[id] = keys(found)
		}
		d["matched_fields"] = fields
		d["reference_status"] = "candidate_found"
		d["matched_ids"] = keys(p.hits)
	}
	if err != nil {
		d["incomplete_counts"] = p.counts
		d["inspection_issue"] = "snapshot_or_schema_unverified"
		if errors.Is(err, errNodeRequired) {
			d["inspection_issue"] = "explicit_LARJ_NODE_required"
		}
		return
	}
	d["coverage"] = "partial"
	d["counts"] = p.counts
	d["matched_ids"] = keys(p.hits)
	if len(p.hits) == 0 {
		d["reference_status"] = "no_match_in_checked_fields"
	}
}

var errNodeRequired = errors.New("Node path required for private IndexedDB inspection")

// Public product names only. Do not copy an unrecognized filename, account
// namespace or extension into the report. A name is a lead, not a lease.
func (p *referenceProbe) members(prefix string, paths []string, public string) {
	known := strings.Split(public, "|")
	for _, path := range paths {
		name := filepath.Base(path)
		if !slices.Contains(known, name) {
			name = "unclassified"
		}
		p.counts[prefix+name]++
	}
}

// Chromium can leave the database and shard directories behind after
// eliminating a blob. Never open an external payload to infer ownership.
type blobInventory struct {
	entries    map[string]fileID
	top, files int
}

func inspectBlobs(root string) (blobInventory, error) {
	b := blobInventory{entries: map[string]fileID{}}
	var walk func(string, int) error
	walk = func(path string, depth int) error {
		if depth > 3 || len(b.entries) >= 4096 {
			return unproven
		}
		info, err := observed(path, "")
		if err != nil {
			return err
		}
		id, ok := hostfs.Identity(path, info)
		if !ok {
			return unproven
		}
		b.entries[path] = fileID{id.Device, id.File, info.Size(), info.ModTime().UnixNano()}
		if !info.IsDir() {
			if depth == 0 || !info.Mode().IsRegular() || id.Links != 1 {
				return unproven
			}
			b.files++
			return nil
		}
		children, err := names(path, 4096-len(b.entries))
		if err != nil {
			return err
		}
		if depth == 0 {
			b.top = len(children)
		}
		for _, child := range children {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(root, 0)
	return b, err
}

func (p *referenceProbe) indexReferences(path, origin string, d doc) (ret error) {
	node := os.Getenv("LARJ_NODE")
	if !filepath.IsAbs(node) || !strings.EqualFold(filepath.Base(node), "node.exe") {
		return errNodeRequired
	}
	if rel, err := filepath.Rel(path, os.TempDir()); err == nil && filepath.IsLocal(rel) {
		return unproven
	}
	dir := filepath.Join(path, "IndexedDB")
	before, err := names(dir, 128)
	if err != nil {
		return err
	}
	source := filepath.Join(dir, origin+".indexeddb.leveldb")
	var blobRoot string
	var blobs blobInventory
	for _, entry := range before {
		if entry == source {
			continue
		}
		if entry != filepath.Join(dir, origin+".indexeddb.blob") {
			return unproven
		}
		blobRoot = entry
		blobs, err = inspectBlobs(entry)
		if err != nil {
			return err
		}
		p.counts["blob_directory_entries"] = blobs.top
	}
	reader, err := chromium.OpenReferences(chromium.Endpoints{Node: node, Temporary: os.TempDir()}, path, keys(p.selected))
	if err != nil {
		return err
	}
	defer func() { ret = errors.Join(ret, reader.Close()) }()
	result, err := reader.IndexedDB(source)
	if err != nil {
		return err
	}
	after, err := names(dir, 128)
	if err != nil || !same(before, after) {
		return changed
	}
	if blobRoot != "" {
		current, err := inspectBlobs(blobRoot)
		if err != nil || !same(current, blobs) {
			return changed
		}
	}
	p.inspected.track("indexeddb", source, result.SourceDigest)
	p.webStorage(path, reader)
	p.counts["external_blob_files"] = blobs.files
	for key, n := range result.Counts {
		if n < 0 || n > result.Records {
			return unproven
		}
		p.counts["idb_"+key] = n
	}
	p.counts["data_records"] = result.Records
	p.counts["blob_entries"] = result.Blobs
	p.counts["binary_keys"] = result.Binary
	p.counts["projected_values"] = result.Projected
	p.counts["opaque_values"] = result.Records - result.Projected
	p.counts["opaque_strings"] = result.OpaqueStrings
	p.counts["nonempty_trailers"] = result.Trailers
	p.counts["unsupported_values"] = result.Records - result.Projected - result.OpaqueStrings
	p.counts["compressed_values"] = result.Compressed
	p.counts["reference_fields"] = result.Fields
	d["recovery_metadata_verified"] = result.RecoveryVerified
	for _, id := range result.Matches {
		p.match("indexeddb", id)
	}
	return nil
}

func (p *referenceProbe) webStorage(path string, reader *chromium.ReferenceReader) {
	for _, area := range []string{"Local Storage", "Session Storage", "WebStorage"} {
		root := filepath.Join(path, area)
		if _, err := observed(root, "dir"); errors.Is(err, os.ErrNotExist) {
			continue
		}
		prefix := strings.ReplaceAll(strings.ToLower(area), " ", "_") + "_"
		before, err := names(root, 4096)
		if err != nil {
			p.counts[prefix+"unverified"]++
			continue
		}
		p.counts[prefix+"members"] = len(before)
		if area == "WebStorage" {
			// Bucket databases have separate recovery state. Never infer their
			// contents from the Local Storage LevelDB.
			issue := p.quota(root, before)
			after, e := names(root, 4096)
			if issue != nil || e != nil || !same(before, after) {
				p.counts[prefix+"unverified"]++
			}
			continue
		}
		src := root
		if area == "Local Storage" {
			src = filepath.Join(root, "leveldb")
			if len(before) != 1 || before[0] != src {
				p.counts[prefix+"unverified"]++
				continue
			}
		}
		r, err := reader.WebStorage(src, area == "Session Storage")
		after, e := names(root, 4096)
		if err != nil || e != nil || !same(before, after) {
			p.counts[prefix+"unverified"]++
			continue
		}
		p.inspected.track(strings.TrimSuffix(prefix, "_"), src, r.SourceDigest)
		for k, v := range r.Counts {
			p.counts[prefix+k] = v
		}
		for _, id := range r.Matches {
			p.match(prefix+"ui", id)
		}
	}
}

// These labels describe observed names only. Hash physical metadata for
// comparison without disclosing account paths or opening opaque files.
func memberFingerprints(source records.FrontendSource, members map[string]fileID) map[string]string {
	groups := map[string]map[string]fileID{}
	for path, member := range members {
		group := "other"
		name := strings.ToLower(filepath.Base(path))
		if path == source.Path {
			group = "root"
		} else if source.Kind == records.Cindy || source.Kind == records.Paseo {
			base, role := sqliteMemberRole(name)
			if source.Kind == records.Cindy && cindyStoreName.MatchString(base) || source.Kind == records.Paseo && base == "paseo.db" {
				group = role
			}
		}
		if groups[group] == nil {
			groups[group] = map[string]fileID{}
		}
		groups[group][path] = member
	}
	stamps := map[string]string{}
	for group, values := range groups {
		stamps[group] = hash(values)
	}
	return stamps
}

// Check direct membership across the whole probe. A stable name can point
// to a different object. This does not cover the contents of opaque trees.
func profileMembers(root string, entries []string) (map[string]fileID, error) {
	members := map[string]fileID{}
	for _, path := range append([]string{root}, entries...) {
		info, err := observed(path, "")
		if err != nil {
			return nil, err
		}
		id, ok := hostfs.Identity(path, info)
		if !ok || !info.IsDir() && (!info.Mode().IsRegular() || id.Links != 1) {
			return nil, unproven
		}
		members[path] = fileID{id.Device, id.File, info.Size(), info.ModTime().UnixNano()}
	}
	return members, nil
}
