package native

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Independent sources stay reserved until the frontend commit. For an
// embedded home, the second release drops its path fence just before the
// containing profile is sealed. Name reservations stay in the shared TxF.
func guardJointTransaction(z *writeProof, tx *hostfs.FileTransaction) (func(), func(), error) {
	if err := z.validateSource(nil); err != nil {
		return nil, nil, err
	}
	paths := append([]string{}, z.protected...)
	// Reserve only background dispatch and selected fallback/repair names.
	for base, raw := range z.vacant {
		entry, _ := raw.(doc)
		switch profileLayout(str(entry["consumer_v3"])) {
		case paseoReplica, t3Replica:
			for _, name := range browserDispatchNames {
				paths = append(paths, filepath.Join(base, name))
			}
			continue
		case cindyLocal:
		default:
			continue
		}
		files, _ := entry["metadata_files"].(doc)
		dirs, _ := entry["approved_directory_metadata"].([]any)
		for _, v := range dirs {
			d, _ := v.(doc)
			dir := str(d["path"])
			if filepath.Base(filepath.Dir(dir)) != "codex-accounts" {
				continue
			}
			dir = filepath.Join(dir, "thread-index", "locations")
			for _, root := range z.selected {
				for _, id := range z.affected(root) {
					path := filepath.Join(dir, id+".json")
					if files[path] == nil {
						paths = append(paths, path)
					}
				}
			}
		}
	}
	var releaseHome func()
	if tx != nil {
		relative, err := filepath.Rel(z.frontend.profile, z.root)
		if !z.frontend.cindyJoint() || relative == "." {
			return nil, nil, unproven
		}
		if err == nil && filepath.IsLocal(relative) {
			releaseHome, err = hostfs.FenceDirectory(z.root)
			if err != nil {
				return nil, nil, err
			}
		} else if !separateRoots(z.frontend.profile, z.root) {
			return nil, nil, unproven
		}
	}
	// The Desktop transaction already holds the JSON, catalog and ownership names.
	if z.frontend.client != "native" {
		for _, name := range append(desktopSources(), ".orca-managed-home", "sqlite") {
			if name == ".orca-managed-home" && z.frontend.ownsOrcaMarker(z.root) {
				continue
			}
			path := filepath.Join(z.root, name)
			if releaseHome == nil {
				paths = append(paths, path)
			} else if err := tx.Reserve(path); err != nil {
				// A separate TxF resource below the profile would prevent
				// its final membership lease even after native completion.
				releaseHome()
				return nil, nil, err
			}
		}
	}
	release, err := reserveFrontendSources(paths, z.vacant, &z.frontend, tx)
	if err == nil && len(z.vacant) != 0 {
		if err = z.validateSource(nil); err != nil {
			release()
			release = nil
		}
	}
	return release, releaseHome, err
}

func reserveJointSources(paths []string) (func(), error) {
	return reserveFrontendSources(paths, nil, nil, nil)
}

func reserveFrontendSources(paths []string, vacant doc, front *frontendApproval, shared *hostfs.FileTransaction) (func(), error) {
	// Sibling directory leases on the same NTFS parent must enlist in
	// the same transaction. Only the frontend can commit a shared TxF.
	tx := shared
	var err error
	if tx == nil {
		tx, err = hostfs.StartFileTransaction()
		if err != nil {
			return nil, err
		}
	}
	held := map[string]func(){}
	var readers []*os.File
	release := func() {
		if front != nil {
			front.listing = nil
		}
		for _, f := range readers {
			f.Close()
		}
		if shared == nil {
			tx.Close()
		}
		for _, close := range held {
			close()
		}
	}
	reserved := map[string]bool{}
	reserve := func(path string) error {
		for {
			parent := filepath.Dir(path)
			if parent == path {
				return unproven
			}
			if _, e := os.Lstat(parent); errors.Is(e, os.ErrNotExist) {
				path = parent
				continue
			} else if e != nil {
				return e
			}
			if held[parent] == nil {
				close, e := hostfs.FenceDirectory(parent)
				if e != nil {
					return e
				}
				held[parent] = close
			}
			key := legacy.PathSpelling(path)
			if reserved[key] {
				return nil
			}
			reserved[key] = true
			return tx.Reserve(path)
		}
	}
	for _, path := range paths {
		if err = reserve(path); err != nil {
			release()
			return nil, err
		}
	}
	leased := map[string]doc{}
	for _, path := range keys(vacant) {
		parent := filepath.Dir(path)
		if held[parent] == nil {
			close, e := hostfs.FenceDirectory(parent)
			if e != nil {
				release()
				return nil, e
			}
			held[parent] = close
		}
		entry, _ := vacant[path].(doc)
		dirs, _ := entry["approved_directory_metadata"].([]any)
		if !validDirectoryProof(path, entry) {
			release()
			return nil, unproven
		}
		for _, dir := range append([]any{doc{"path": path}}, dirs[2:]...) {
			item, _ := dir.(doc)
			name := str(item["path"])
			if entry["consumer_v3"] != nil {
				if held[name] == nil {
					close, e := hostfs.FenceDirectory(name)
					if e != nil {
						release()
						return nil, e
					}
					held[name] = close
				}
				continue
			}
			if err = tx.FreezeNames(name); err != nil {
				release()
				return nil, err
			}
			if requiresGuardedListing(entry) {
				// Check streams before any descendant is enlisted in this TxF.
				dir, e := tx.OpenDirectoryListing(name)
				if e != nil {
					release()
					return nil, e
				}
				id, ok := hostfs.OpenIdentity(dir)
				e = hostfs.CheckStreams(dir, true)
				dir.Close()
				if e != nil || !ok {
					release()
					return nil, changed
				}
				leased[name] = doc{"device": id.Device, "file_id": id.File}
			}
		}
		files, _ := entry["metadata_files"].(doc)
		layout, _ := entry["layout_v1"].(string)
		proof := storageProof{layout, files}
		business := profileLayout(str(entry["profile_v2"]))
		if entry["consumer_v3"] != nil {
			business = profileLayout(str(entry["consumer_v3"]))
		}
		for _, file := range keys(files) {
			limit := proof.limit(filepath.Base(file))
			if business != "" {
				limit = business.member(path, file)
			}
			if limit < 0 && limit != opaqueMember {
				release()
				return nil, unproven
			}
			f, e := tx.ProtectReader(file)
			if e != nil {
				release()
				return nil, e
			}
			readers = append(readers, f)
			id, ok := hostfs.OpenIdentity(f)
			want, _ := files[file].(doc)
			if !ok || id.Links != 1 || id.File != want["file_id"] || canonical(id.Device) != canonical(want["device"]) || hostfs.CheckStreams(f, false) != nil {
				release()
				return nil, changed
			}
			if limit == opaqueMember {
				s, err := f.Stat()
				if err != nil || canonical(s.Size()) != canonical(want["size"]) || canonical(s.ModTime().UnixNano()) != canonical(want["mtime"]) {
					release()
					return nil, changed
				}
				continue
			}
			digest, e := memberDigest(f, limit)
			if e != nil || digest != want["sha256"] {
				release()
				return nil, changed
			}
		}
	}
	if len(leased) > 0 {
		// Nested TxF moves can make ordinary parent enumeration unavailable.
		// Reopen enrolled directories within this transaction only. All recovery
		// queries after release fall back to fresh on-disk enumeration.
		front.listing = func(path string, limit int) ([]string, error) {
			if leased[path] == nil {
				return names(path, limit)
			}
			dir, err := tx.OpenDirectoryListing(path)
			if err != nil {
				return nil, err
			}
			defer dir.Close()
			id, ok := hostfs.OpenIdentity(dir)
			want, err := ownerID(path)
			if !ok || err != nil || !same(leased[path], want) || id.File != want["file_id"] || id.Device != want["device"] {
				return nil, changed
			}
			items, e := dir.Readdirnames(limit + 1)
			if e != nil && !errors.Is(e, io.EOF) || len(items) > limit {
				return nil, unproven
			}
			for i, item := range items {
				items[i] = filepath.Join(path, item)
			}
			slices.Sort(items)
			return items, nil
		}
	}
	return release, nil
}
