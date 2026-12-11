package maintenance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

func (o *operation) bundleClosed() error {
	unknown := errors.New("bundle_writer_census_unverified")
	running := errors.New("bundle_writer_running")
	indicators := []string{"/cindy/", "/cindyglobal/", "/cindydev/", "/xdt-maker/"}
	for _, path := range append([]string{o.root}, stringValues(mapValue(mapValue(o.evidence["bundle_evidence"])["survey"])["roots"])...) {
		indicators = append(indicators, strings.ToLower(filepath.ToSlash(path)))
	}
	return inspectProcesses(unknown, func(pid uint32, name string) error {
		switch name {
		case "cindy.exe", "cindyglobal.exe", "cindydev.exe", "xdt-maker.exe":
			return running
		case "electron.exe", "node.exe", "bun.exe", "deno.exe", "codex.exe", "claude.exe", "pi.exe":
			match, err := runtimeMatches(pid, name, indicators)
			if err != nil {
				return unknown
			}
			if match {
				return running
			}
		}
		return nil
	})
}

func (o *operation) executeBundleGroup(closed func() error) (object, error) {
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		return nil, errors.New("bundle_transaction_unavailable")
	}
	defer tx.Close()
	return legacy.ExecuteMaintenanceGroup(o.root, o.doc, tx, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return o.publishBundles(tx, mark, closed)
	})
}

func (o *operation) publishBundles(tx *hostfs.FileTransaction, mark legacy.Checkpoint, closed func() error) (legacy.BatchResult, error) {
	held := newLeases()
	held.queue = tx
	defer held.close()
	started, modified := false, false
	fail := func(err error) (legacy.BatchResult, error) {
		goal := "blocked"
		if started {
			goal = "unknown"
		}
		return o.outcome(nil, nil, goal, opError(err), modified), nil
	}
	if err := o.validateBundlePlan(); err != nil {
		return fail(err)
	}
	b := mapValue(o.evidence["bundle_evidence"])
	ns := mapValue(b["go_namespace"])
	if b["go_write_boundary"] != "" || len(o.files) == 0 || len(stringValues(ns["membership"])) == 0 {
		return fail(errors.New("bundle_plan_evidence_invalid"))
	}
	if err := closed(); err != nil {
		return fail(err)
	}
	before, measured := freeBytes(o.root)
	anchors := mapValue(ns["anchors"])
	// Open a parent before its top-level directory, and enlist the *directory*
	// before any child handle. A successful rename can already change clocks.
	for _, path := range stringValues(ns["membership"]) {
		if err := held.bundleParent(filepath.Dir(path), anchors); err != nil {
			return fail(err)
		}
		dir, err := held.bundleDirectory(path, anchors[path])
		if err != nil {
			return fail(err)
		}
		if !started {
			if err := mark(o.action, "mutation_started", false); err != nil {
				dir.Close()
				return fail(err)
			}
			started = true
		}
		err = tx.FreezeNames(path)
		dir.Close()
		if err != nil {
			return fail(errors.New("bundle_membership_lease_failed"))
		}
		modified = true
	}
	if err := held.pinBundleInputs(o, ns, b); err != nil {
		return fail(err)
	}
	// Ordinary readers see the original tree through staging. Rebuild the
	// entire selection after exclusion, then remove only checked handles.
	if err := o.validateBundlePlan(); err != nil {
		return fail(err)
	}
	for _, proof := range o.files {
		path, err := checked(o.root, value(proof["path"]))
		if err != nil {
			return fail(err)
		}
		if err = held.stageFile(path, proof); err != nil {
			return fail(err)
		}
	}
	for _, change := range o.changes {
		dirs := maps(mapValue(change["evidence"])["directories"])
		for i := len(dirs) - 1; i >= 0; i-- {
			path, err := checked(o.root, value(dirs[i]["path"]))
			if err != nil {
				return fail(err)
			}
			dir, err := held.bundleDirectory(path, dirs[i]["identity"])
			if err != nil {
				return fail(err)
			}
			err = tx.RemoveDirectory(path)
			dir.Close()
			if err != nil {
				return fail(errors.New("bundle_staged_directory_changed"))
			}
		}
	}
	if err := o.checkDependencies(); err != nil {
		return fail(err)
	}
	if err := closed(); err != nil {
		return fail(err)
	}
	if err := mark(o.action, "mutation_observed", true); err != nil {
		return fail(err)
	}
	if err := held.close(); err != nil {
		return fail(err)
	}
	remaining, err := o.remaining()
	if err != nil {
		return fail(err)
	}
	if len(remaining) != 0 {
		return fail(errors.New("maintenance_frozen_artifacts_reappeared"))
	}
	if err := mark(o.action, "verified", true); err != nil {
		return fail(err)
	}
	var delta any
	if after, ok := freeBytes(o.root); measured && ok {
		delta = after - before
	}
	return o.outcome(remaining, delta, "complete", "", true), nil
}

func (l *leases) bundleParent(path string, anchors object) error {
	if l.parents[path] == nil {
		release, err := hostfs.FenceDirectory(path)
		if err != nil {
			return err
		}
		l.parents[path] = release
	}
	st, id, err := plain(path)
	if err != nil || !st.IsDir() || !eq(jsonID(id), anchors[path]) {
		return errors.New("bundle_guard_directory_changed")
	}
	return nil
}

func (l *leases) bundleDirectory(path string, expected any) (*os.File, error) {
	dir, err := l.queue.OpenDirectory(path)
	if err != nil {
		return nil, err
	}
	id, ok := hostfs.OpenIdentity(dir)
	st, err := dir.Stat()
	if err != nil || !ok || !st.IsDir() || !eq(jsonID(id), expected) || hostfs.CheckStreams(dir, true) != nil {
		dir.Close()
		return nil, errors.New("bundle_held_directory_changed")
	}
	return dir, nil
}

func (l *leases) pinBundleInputs(o *operation, ns, b object) error {
	anchors := mapValue(ns["anchors"])
	for _, path := range stringValues(ns["absent"]) {
		if err := l.bundleParent(filepath.Dir(path), anchors); err != nil {
			return err
		}
		if err := l.queue.Reserve(path); err != nil {
			return errors.New("bundle_absent_slot_changed")
		}
	}
	survey := mapValue(b["survey"])
	for _, kind := range []string{"pointers", "manifests"} {
		for path, v := range mapValue(survey[kind]) {
			if err := l.bundleParent(filepath.Dir(path), anchors); err != nil {
				return err
			}
			if err := l.holdBundleFile(path, mapValue(v), kind == "pointers"); err != nil {
				return err
			}
		}
	}
	files := append([]object{}, o.deps...)
	for _, tree := range mapValue(b["go_retained_trees"]) {
		files = append(files, maps(mapValue(tree)["files"])...)
	}
	for _, proof := range files {
		path, err := checked(o.root, value(proof["path"]))
		if err != nil {
			return err
		}
		if err := l.holdBundleFile(path, proof, false); err != nil {
			return err
		}
	}
	return nil
}

// Read sharing permits re-scanning the committed view. Hold a selector by its
// reparse point, independently of the target directory and the manifest.
func (l *leases) holdBundleFile(path string, proof object, pointer bool) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	l.handles[path] = f
	if pointer {
		current, _, err := readBundleLink(h)
		if err != nil || !eq(current, proof) {
			return errors.New("bundle_reference_changed")
		}
		return nil
	}
	return heldProof(f, proof)
}
