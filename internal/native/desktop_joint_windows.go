package native

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

// Desktop is selected through the existing native UUID and explicit home.
// The application stores its private catalogs in the sqlite child directory.
func desktopCandidate(o options) bool {
	root := hostfs.Local(val(o, "codex_home"))
	if root == "" {
		return false
	}
	for _, name := range desktopSources() {
		if hostfs.NewProbe().Entry(filepath.Join(root, name)).Status != "missing" {
			return true
		}
	}
	dir := filepath.Join(root, "sqlite")
	if hostfs.NewProbe().Entry(dir).Status == "missing" {
		return false
	}
	entries, err := names(dir, 4096)
	return err != nil || len(entries) > 0
}

type desktopImage struct {
	proof         doc
	before, after map[string][]byte
}

func desktopSQLPaths(dir string) ([]string, error) {
	entries, err := names(dir, 4096)
	if err != nil {
		return nil, err
	}
	present := setFrom(entries)
	for _, path := range entries {
		n := filepath.Base(path)
		base := strings.TrimSuffix(strings.TrimSuffix(n, "-wal"), "-shm")
		if !(knownCatalog(base) || protectedDesktopTable(base) != "") || (n != base && n != base+"-shm" && n != base+"-wal") || n != strings.ToLower(n) {
			return nil, fmt.Errorf("unqualified Desktop catalog or sidecar: %s", n)
		}
		if !present[filepath.Join(dir, base)] {
			return nil, errors.New("orphan Desktop sidecar")
		}
	}
	return entries, nil
}

func desktopSnapshot(root string) (doc, map[string][]byte, []any, error) {
	dir := filepath.Join(root, "sqlite")
	paths := []string{}
	data := map[string][]byte{}
	entries := doc{}
	home, err := directoryEvidence(root)
	if err != nil {
		return nil, nil, nil, err
	}
	dirs := []any{home}
	dbdir, err := directoryEvidence(dir)
	if err == nil {
		dirs = append(dirs, dbdir)
		paths, err = desktopSQLPaths(dir)
		if err != nil {
			return nil, nil, nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil, err
	}
	for _, n := range desktopSources() {
		path := filepath.Join(root, n)
		if _, err := observed(path, "file"); !errors.Is(err, os.ErrNotExist) {
			if !slices.Contains(desktopStates, n) && !slices.Contains(desktopSettings, n) {
				return nil, nil, nil, errors.New("Desktop global SQLite state requires a closed, checkpointed database")
			}
			paths = append(paths, path)
		}
	}
	budget := int64(512 << 20)
	for _, path := range paths {
		limit := budget
		if filepath.Dir(path) == root {
			limit = min(limit, 16<<20)
		}
		state, raw, err := fileImage(path, limit)
		if err != nil {
			return nil, nil, nil, err
		}
		entries[path] = state
		data[path] = raw
		budget -= int64(len(raw))
	}
	return entries, data, dirs, nil
}

func desktopPrepare(root string, ids []string) (desktopImage, error) {
	var image desktopImage
	if len(ids) == 0 || len(ids) > 256 {
		return image, unproven
	}
	selected := map[string]bool{}
	for _, id := range ids {
		if !rolloutUUID.MatchString(id) || selected[id] {
			return image, unproven
		}
		selected[id] = true
	}
	sources, data, dirs, err := desktopSnapshot(root)
	if err != nil {
		return image, err
	}
	desktop, err := readDesktop(root)
	if err != nil {
		return image, err
	}
	image.before = data
	image.after = map[string][]byte{}
	end := doc{}
	for path, b := range data {
		image.after[path] = b
		end[path] = shallow(sources[path].(doc))
	}
	owners, err := desktopCreators(root, ids)
	if err != nil {
		return image, err
	}
	if _, err = desktop.checkBindings(root, ids, owners); err != nil {
		return image, err
	}
	rows, refs := 0, 0
	details := doc{}
	for _, path := range keys(data) {
		var raw []byte
		switch {
		case protectedDesktopTable(filepath.Base(path)) != "" || knownCatalog(path) || slices.Contains(desktopSettings, filepath.Base(path)):
			var counts map[string]int
			raw, counts, err = desktopDBImage(path, data, ids, owners)
			if err != nil {
				return image, fmt.Errorf("%s: %w", filepath.Base(path), err)
			}
			if len(counts) == 0 {
				continue
			}
			for kind, n := range counts {
				if kind == "references" {
					refs += n
				} else {
					rows += n
				}
			}
			details[path] = counts
			for _, suffix := range []string{"-wal", "-shm"} {
				delete(image.after, path+suffix)
				delete(end, path+suffix)
			}
		case filepath.Dir(path) == root:
			var count int
			raw, count, err = ownerJSONImage(data[path], selected, owners)
			if err != nil {
				return image, fmt.Errorf("%s: %w", filepath.Base(path), err)
			}
			if count == 0 {
				continue
			}
			refs += count
			details[path] = doc{"references": count}
		default:
			continue
		}
		image.after[path] = raw
		end[path].(doc)["sha256"] = sha(raw)
	}
	// A checked independent state database is a protection dependency even when
	// Desktop has no references to remove for an index-only Guardian.
	if rows+refs == 0 && data[filepath.Join(root, "sqlite", "state_5.sqlite")] == nil {
		return image, errors.New("no selected local Desktop references")
	}
	again, _, current, err := desktopSnapshot(root)
	if err != nil || !reflect.DeepEqual(sources, again) || !reflect.DeepEqual(dirs, current) {
		return image, changed
	}
	profile := root
	if len(dirs) == 2 {
		profile = filepath.Join(root, "sqlite")
	}
	action := doc{"kind": "remove_desktop_state", "action_id": "desktop:" + hash([]any{root, ids, sources, end}),
		"impact": doc{"desktop_rows": rows, "desktop_global_state_reference_count": refs, "files": details, "affected_thread_ids": ids}}
	image.proof = doc{"profile": profile, "native_root": root, "record_ids": ids, "native_ids": ids, "approved_directory_metadata": dirs,
		"before": sources, "after": end, "actions": []doc{action}}
	return image, nil
}

func DesktopJointPlan(o options) (doc, error) {
	root, err := legacy.PhysicalPath(val(o, "codex_home"))
	if err != nil {
		return nil, err
	}
	ids := slices.Clone(o["record_id"])
	slices.Sort(ids)
	image, err := desktopPrepare(root, ids)
	return image.proof, err
}

func desktopMatch(f doc, stage string) (doc, error) {
	entries, _, dirs, err := desktopSnapshot(str(f["native_root"]))
	if err != nil || canonical(entries) != canonical(f[stage]) || canonical(dirs) != canonical(f["approved_directory_metadata"]) {
		return nil, changed
	}
	return entries, nil
}

func desktopVerify(f doc) error {
	if _, err := desktopMatch(f, "after"); err != nil {
		return errors.New("the Desktop after-image or a retained identity changed")
	}
	_, err := readDesktop(str(f["native_root"]))
	return err
}

func (im desktopImage) lock(tx *hostfs.FileTransaction, held map[string]*os.File) error {
	root := str(im.proof["native_root"])
	dir := filepath.Join(root, "sqlite")
	missing := []string{filepath.Join(root, ".orca-managed-home")}
	for _, n := range desktopSources() {
		p := filepath.Join(root, n)
		if _, ok := im.before[p]; !ok {
			missing = append(missing, p)
		}
	}
	if im.proof["profile"] == root {
		missing = append(missing, dir)
	}
	for _, p := range missing {
		if err := tx.Reserve(p); err != nil {
			return fmt.Errorf("cannot reserve absent Desktop source %s: %w", filepath.Base(p), err)
		}
	}
	fresh, err := desktopMatch(im.proof, "before")
	if err != nil {
		return err
	}
	for _, path := range keys(im.before) {
		access := uint32(windows.GENERIC_READ)
		if raw, keep := im.after[path]; !keep || !bytes.Equal(raw, im.before[path]) {
			access |= windows.GENERIC_WRITE
		}
		f, err := tx.Open(path, access, windows.OPEN_EXISTING, nil)
		if err != nil {
			return fmt.Errorf("cannot lease Desktop source %s: %w", filepath.Base(path), err)
		}
		held[path] = f
		id, ok := hostfs.OpenIdentity(f)
		want := fresh[path].(doc)
		if !ok || id.Links != 1 || id.File != want["file_id"] || id.Device != want["device"] || hostfs.CheckStreams(f, false) != nil {
			return changed
		}
		if err = aggregateReadHeld(f, im.before[path]); err != nil {
			return err
		}
	}
	return nil
}

func (im desktopImage) stage(tx *hostfs.FileTransaction, held map[string]*os.File) error {
	for _, path := range keys(held) {
		f := held[path]
		raw, keep := im.after[path]
		if keep && sha(raw) != sha(im.before[path]) {
			if err := aggregateWriteHeld(f, raw); err != nil {
				return err
			}
		}
		if err := f.Close(); err != nil {
			return err
		}
		delete(held, path)
		if !keep {
			if err := tx.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func DesktopJointFront(verb string, parent doc, runNative func() error) (doc, error) {
	return desktopJointFront(verb, parent, runNative, func() error { f, _ := parent["frontend"].(doc); return targetClosure(str(f["native_root"]), 0) })
}

func desktopJointFront(verb string, parent doc, runNative, checkClosed func() error) (doc, error) {
	f, ok := parent["frontend"].(doc)
	if !ok {
		return nil, unproven
	}
	root := str(f["native_root"])
	dirs, _ := f["approved_directory_metadata"].([]any)
	if approved, ok := parent["approved_directory_metadata"].([]any); ok {
		dirs = approved
	}
	verify := func() error { return desktopVerify(f) }
	apply := verb == "apply" && runNative != nil
	if !apply {
		var before []func() error
		if verb == "verify_before" {
			before = append(before, func() error {
				if e := checkClosed(); e != nil {
					return e
				}
				_, e := desktopMatch(f, "before")
				return e
			})
		}
		fact, err := legacy.CompanionStep(parent, 1, dirs, false, verify, nil, nil, before...)
		if err == nil && verb == "status" && fact["goal_status"] == "ready" {
			if _, err = desktopMatch(f, "before"); err != nil {
				fact["goal_status"] = "blocked"
				return fact, errors.New("the approved Desktop inputs or directory identities changed")
			}
		}
		return fact, err
	}
	var image desktopImage
	held := map[string]*os.File{}
	var release func()
	defer func() {
		for _, file := range held {
			file.Close()
		}
		if release != nil {
			release()
		}
	}()
	prepare := func() error {
		ids, err := jointIDs(f["native_ids"])
		if err != nil {
			return err
		}
		if err = checkClosed(); err != nil {
			return err
		}
		release, err = hostfs.FenceDirectory(root)
		if err != nil {
			return err
		}
		image, err = desktopPrepare(root, ids)
		if err != nil {
			return err
		}
		if canonical(image.proof) != canonical(f) {
			return changed
		}
		return nil
	}
	native := func(tx *hostfs.FileTransaction) error {
		if err := image.lock(tx, held); err != nil {
			return err
		}
		if err := runNative(); err != nil {
			return err
		}
		return checkClosed()
	}
	var acquire func(*hostfs.FileTransaction) error
	if f["profile"] == root {
		acquire = func(tx *hostfs.FileTransaction) error {
			if err := prepare(); err != nil {
				return err
			}
			return native(tx)
		}
	}
	stage := func(tx *hostfs.FileTransaction, start func() error) error {
		if acquire == nil {
			if err := prepare(); err != nil {
				return err
			}
			if err := start(); err != nil {
				return err
			}
			if err := tx.FreezeNames(filepath.Join(root, "sqlite")); err != nil {
				return err
			}
			if err := native(tx); err != nil {
				return err
			}
		} else if err := start(); err != nil {
			return err
		}
		return image.stage(tx, held)
	}
	return legacy.CompanionStep(parent, 1, dirs, true, verify, acquire, stage)
}
