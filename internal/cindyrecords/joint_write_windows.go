package cindyrecords

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"golang.org/x/sys/windows"
)

func cindyParams(p doc) options {
	o := options{}
	for k, v := range cindyObj(p["selection"]) {
		values, _ := v.([]any)
		for _, item := range values {
			o[k] = append(o[k], str(item))
		}
	}
	return o
}

func holdCindyEvidence(tx *hostfs.FileTransaction, path string, want doc, access uint32) (*os.File, error) {
	file, e := tx.Open(path, access, windows.OPEN_EXISTING, nil)
	if e != nil {
		return nil, e
	}
	id, ok := hostfs.OpenIdentity(file)
	limit := subscriptionRegistryLimit
	if want["migration"] == true || want["database"] == true {
		limit = 128 << 20
	}
	data, e := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if e != nil || len(data) > limit || !ok || id.Links != 1 || !sameCindy(want["identity"], []any{id.Device, json.Number(id.File)}) || want["sha256"] != sum(data) || hostfs.CheckStreams(file, false) != nil {
		file.Close()
		return nil, bad("cindy_joint_held_evidence_changed")
	}
	return file, nil
}

// All selected IDs use the same owner's location directory. A missing
// ancestor is reserved once, before the native writer can start.
type cindyLocationGuards struct {
	locations doc
	release   func()
	watch     *cindyNameWatch
}

func (g *cindyLocationGuards) close() {
	if g.watch != nil {
		g.watch.close()
		g.watch = nil
	}
	if g.release != nil {
		g.release()
		g.release = nil
	}
}

func (g *cindyLocationGuards) checkPending() error {
	reader := cindyLocationReader{}
	for id, raw := range g.locations {
		loc := cindyObj(raw)
		if loc["guard"] == loc["path"] {
			if err := reader.checkPending(filepath.Dir(str(loc["path"])), id); err != nil {
				return err
			}
		}
	}
	return nil
}

func stageCindyLocations(tx *hostfs.FileTransaction, locations doc, embedded bool) (*cindyLocationGuards, error) {
	g := &cindyLocationGuards{locations: locations}
	reserved := map[string]bool{}
	var parent string
	var err error
	for _, raw := range locations {
		location := cindyObj(raw)
		path, guard := str(location["path"]), str(location["guard"])
		dir := filepath.Dir(guard)
		if parent == "" {
			parent = dir
			if embedded {
				g.release, err = hostfs.FenceDirectory(dir)
				if err != nil {
					return nil, err
				}
				if guard == path {
					g.watch, err = watchCindyNames(dir)
					if err != nil {
						g.close()
						return nil, err
					}
				}
			}
			// Repeat the pending-name scan after acquiring the fence/watch
			// or the external home's exclusive profile lease.
			if err = g.checkPending(); err != nil {
				g.close()
				return nil, err
			}
		}
		id, err := cindyID(dir, "dir")
		if dir != parent || err != nil || !sameCindy(location["parent_identity"], id) {
			g.close()
			return nil, bad("cindy_thread_location_directory_changed")
		}
		if guard == path {
			if err = tx.Reserve(path + ".lock"); err != nil {
				g.close()
				return nil, err
			}
		}
		if location["absent"] == true {
			if !reserved[guard] {
				err = tx.Reserve(guard)
				reserved[guard] = true
			}
		} else {
			var held *os.File
			held, err = holdCindyEvidence(tx, path, location, windows.GENERIC_READ|windows.DELETE)
			if err == nil {
				err = errors.Join(agy.DiscardRecoveryHandle(held), held.Close())
			}
		}
		if err != nil {
			g.close()
			return nil, err
		}
	}
	return g, nil
}

func cindyTransaction(o options, f doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint, checkClosed func() error, runNative native.JointCommit) (legacy.BatchResult, error) {
	result := legacy.BatchResult{Goal: "unknown"}
	if e := checkClosed(); e != nil {
		return result, e
	}
	if e := checkCindyWriteApproval(o, f); e != nil {
		return result, e
	}
	fresh, img, e := refreshCindy(o, f)
	if e != nil {
		return result, e
	}
	if !sameCindy(fresh, f) {
		return result, bad("cindy_joint_approval_changed")
	}
	root := str(f["profile"])
	release, e := hostfs.FenceDirectory(filepath.Dir(root))
	if e != nil {
		return result, e
	}
	defer release()
	dir, e := tx.OpenDirectory(root)
	if e != nil {
		return result, e
	}
	defer dir.Close()
	id, ok := hostfs.OpenIdentity(dir)
	dirs, _ := f["approved_directory_metadata"].([]any)
	if !ok || len(dirs) < 2 || !sameCindy(cindyObj(dirs[1])["identity"], []any{id.Device, json.Number(id.File)}) || hostfs.CheckStreams(dir, true) != nil {
		return result, bad("cindy_joint_profile_identity_changed")
	}
	actions := f["actions"].([]any)
	aid := str(cindyObj(actions[0])["action_id"])
	if e = mark(aid, "mutation_started", false); e != nil {
		return result, e
	}
	stale := f["native_absence"] != nil
	embedded := !stale && embeddedCindyHome(namespace{root: root, home: str(f["native_root"])})
	if !embedded {
		if e = tx.FreezeNames(root); e != nil {
			return result, e
		}
	}
	if e = dir.Close(); e != nil {
		return result, e
	}
	if stale {
		monitor, err := watchCindyDirectory(str(f["native_root"]), true)
		if err != nil {
			return result, err
		}
		defer monitor.close()
		tx.CheckBeforeCommit = func() error {
			if err := checkClosed(); err != nil {
				return err
			}
			if err := checkMissingLocations(f); err != nil {
				return err
			}
			return monitor.check()
		}
		if err = tx.CheckBeforeCommit(); err != nil {
			return result, err
		}
	}
	var watch *cindyNameWatch
	var releaseRegistry func()
	if embedded {
		watch, e = watchCindyNames(root)
		if e != nil {
			return result, e
		}
		defer watch.close()
		tx.CheckBeforeCommit = watch.check
		releaseRegistry, e = guardCindyRegistry(tx, root, cindyObj(f["accounts"]))
		if e != nil {
			return result, e
		}
		defer func() {
			if releaseRegistry != nil {
				releaseRegistry()
			}
		}()
	}
	// Re-enumerate under the lease and pin independent account and backup
	// files. The image check below covers both the selected and retained rows.
	n, e := checkedCindyEnvironment(o, f, false)
	if e != nil {
		return result, e
	}
	if path := historicalCindyGuard(o, f); path != "" {
		if e := tx.Reserve(path); e != nil {
			return result, bad("cindy_joint_fresh_location_approval_required")
		}
	}
	locationGuards, e := stageCindyLocations(tx, cindyObj(f["thread_locations"]), embedded)
	if e != nil {
		return result, e
	}
	defer locationGuards.close()
	protect := cindyCopy(cindyObj(f["recovery"]))
	if last(o, "cindy_orphans") == "true" {
		// There is no live session to transform. Hold the unchanged database
		// and exclude all SQLite companions during the native operation.
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if e = tx.Reserve(n.db + suffix); e != nil {
				return result, e
			}
		}
		protect[n.db] = doc{"database": true, "identity": f["database_identity"], "sha256": f["original_sha256"]}
	}
	if e = stageMigrationCopies(tx, protect, img); e != nil {
		return result, e
	}
	registry := cindyObj(f["accounts"])
	if path := str(registry["path"]); path != "" && registry["absent"] != true {
		protect[path] = registry
	}
	var pins []*os.File
	unpin := func() error {
		var err error
		for _, held := range pins {
			err = errors.Join(err, held.Close())
		}
		pins = nil
		return err
	}
	defer unpin()
	pin := func() error {
		for path, want := range protect {
			held, err := holdCindyEvidence(tx, path, cindyObj(want), windows.GENERIC_READ)
			if err != nil {
				return err
			}
			pins = append(pins, held)
		}
		return nil
	}
	if e = pin(); e != nil {
		return result, e
	}
	if last(o, "cindy_orphans") != "true" {
		file := f["database_identity"].([]any)
		physical := doc{"device": file[0], "inode": file[1]}
		if e = native.StageCindySQLiteImage(tx, n.db, physical, img.old, img.new); e != nil {
			return result, e
		}
	}
	if e = checkClosed(); e != nil {
		return result, e
	}
	if e = errors.Join(watch.check(), locationGuards.watch.check()); e != nil {
		return result, e
	}
	if embedded {
		// The native writer needs to create WALs below this profile. Once
		// verified, replace the name watch with an exclusive membership
		// lease before staging the completion event. NTFS requires closing
		// ordinary child handles for the rename, so re-pin every witness.
		sealed := false
		seal := func() error {
			if sealed || releaseRegistry == nil {
				return bad("cindy_joint_repeated_lease")
			}
			if err := unpin(); err != nil {
				return err
			}
			releaseRegistry()
			releaseRegistry = nil
			if err := locationGuards.watch.check(); err != nil {
				return err
			}
			locationGuards.close()
			if err := tx.FreezeNamesAfterWriter(root, watch.check); err != nil {
				return err
			}
			current, err := cindyID(root, "dir")
			if err != nil || !sameCindy(current, cindyObj(dirs[1])["identity"]) {
				return bad("cindy_joint_profile_identity_changed")
			}
			// The per-ID locks remain reserved across lease handover. A
			// temporary left before the exclusive lease must still block.
			if err = locationGuards.checkPending(); err != nil {
				return err
			}
			if err = pin(); err != nil {
				return err
			}
			sealed = true
			return watch.check()
		}
		if e = runNative(tx, seal); e != nil {
			return result, e
		}
		if !sealed {
			return result, bad("cindy_joint_profile_lease_required")
		}
	} else if stale {
		if runNative != nil {
			return result, bad("cindy_orphan_location_scope_required")
		}
	} else if explicitCodex(o) {
		// Independent frontend leases can share our profile's parent.
		// Membership here is already sealed before native dispatch.
		if e = runNative(tx, checkClosed); e != nil {
			return result, e
		}
	} else if e = runNative(nil, nil); e != nil {
		return result, e
	}
	if e = checkClosed(); e != nil {
		return result, e
	}
	// The database bytes and this event become visible in one TxF commit.
	if e = watch.check(); e != nil {
		return result, e
	}
	if e = mark(aid, "mutation_observed", true); e != nil {
		return result, e
	}
	result.Modified = true
	if e = watch.check(); e != nil {
		return result, e
	}
	if e = unpin(); e != nil {
		return result, e
	}
	if e = cindyAfter(o, f); e != nil {
		return result, e
	}
	if e = mark(aid, "verified", false); e != nil {
		return result, e
	}
	result.Goal, result.ScanComplete = "complete", true
	for _, raw := range actions {
		result.Verified = append(result.Verified, str(cindyObj(raw)["action_id"]))
	}
	return result, nil
}

func CindyJointFront(verb string, p map[string]any, runNative native.JointCommit) (map[string]any, error) {
	return cindyJointFront(verb, p, runNative, cindyClosed)
}

func cindyJointFront(verb string, p doc, runNative native.JointCommit, checkClosed func() error) (doc, error) {
	standalone := p["writer"] == locationWriter
	if verb != "apply" && verb != "verify" && verb != "status" || verb == "apply" && (runNative == nil) != standalone {
		return nil, bad("cindy_joint_invalid_verb")
	}
	f := cindyObj(p["frontend"])
	o := cindyParams(p)
	root := str(f["profile"])
	var ch doc
	var e error
	if standalone {
		ch, e = legacy.ChildDocument(p, soleCindy(p["child_batches"]))
		if e == nil {
			ch["writer"], ch["parent_sha256"] = "cindy_joint_database", p["plan_sha256"]
			ch["plan_sha256"], e = legacy.PlanHash(ch)
		}
	} else {
		ch, e = legacy.JointFrontendChild(p, "cindy", "cindy_joint_database")
	}
	if e != nil {
		return nil, e
	}
	cid, h := str(ch["operation_id"]), str(ch["plan_sha256"])
	dirs := f["approved_directory_metadata"].([]any)
	clocks, _ := ch["independent_lease_clocks"].([]any)
	aid := str(cindyObj(ch["actions"].([]any)[0])["action_id"])
	j, e := legacy.LookupBatch(root, cid)
	missing := errors.Is(e, os.ErrNotExist)
	m, s := false, false
	interrupted := func(err error) (doc, error) {
		changed, started, _ := legacy.InterruptedFacts(root, cid, h)
		mc, sc := legacy.ContendedBatchFacts(root, cid, h)
		return doc{"goal_status": "unknown", "modified": m || changed || mc, "mutation_started": s || started || sc}, err
	}
	fail := func(e error) (doc, error) {
		goal := "blocked"
		if m || s || j.Locked {
			goal = "unknown"
		}
		result := doc{"goal_status": goal, "modified": m, "mutation_started": s}
		if j.BoundTo(h) && j.PreviouslyCompleted() {
			result["previously_completed"] = true
		}
		return result, e
	}
	if !missing {
		if e != nil {
			return interrupted(e)
		}
		if !j.BoundTo(h) {
			return interrupted(bad("cindy_joint_child_approval_changed"))
		}
		m, s = j.MutationFacts()
		if j.Locked && j.State["phase"] == "executing" && j.DirectoryClockChanged(aid, append(dirs[:len(dirs):len(dirs)], clocks...)) {
			m = true
		}
		if j.CommitRecorded(aid) {
			if e = cindyAfter(o, f); e != nil {
				return fail(e)
			}
			return doc{"goal_status": "complete", "modified": true, "mutation_started": true}, nil
		}
		if (m || s || j.Locked) && verb != "verify" {
			return fail(bad("cindy_joint_unconfirmed_transaction"))
		}
	}
	if verb != "apply" {
		fresh, _, e := refreshCindy(o, f)
		if e != nil {
			return fail(e)
		}
		if !sameCindy(fresh, f) {
			return fail(bad("cindy_joint_approval_changed"))
		}
		if m || s || j.Locked {
			return fail(bad("cindy_joint_unconfirmed_transaction"))
		}
		return doc{"goal_status": "ready", "modified": false, "mutation_started": false}, nil
	}
	if e = checkCindyWriteApproval(o, f); e != nil {
		return fail(e)
	}
	// Establish the reviewed profile identity before creating a child journal.
	if _, e = checkedCindyEnvironment(o, f, false); e != nil {
		return fail(e)
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return fail(e)
	}
	defer tx.Close()
	r, e := legacy.ExecuteOfflineGroup(root, ch, tx, dirs, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return cindyTransaction(o, f, tx, mark, checkClosed, runNative)
	})
	if e != nil {
		return interrupted(e)
	}
	return r, nil
}
