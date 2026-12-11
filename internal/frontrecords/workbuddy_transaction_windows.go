package frontrecords

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
	"golang.org/x/sys/windows"
)

func buddyBefore(p doc, s *buddyScope) (*buddyDraft, error) {
	d, err := buddyDraftFor(s, false)
	if err != nil {
		return nil, err
	}
	if !sameJSON(d.proof(), p["proof"]) || !sameJSON(d.approvedDirectories(), p["approved_directory_metadata"]) {
		return nil, errors.New("workbuddy_approved_sources_changed")
	}
	return d, nil
}

// A completed journal permits later legitimate writes. Before that checkpoint
// the exact image, all surviving files and the retained rows must still match.
func buddyAfter(p doc, s *buddyScope, completed bool) error {
	d, err := buddyDraftFor(s, true)
	if err != nil {
		return err
	}
	proof := obj(p["proof"])
	if !sameJSON(proof["launcher"], d.launcher) {
		return errors.New("workbuddy_startup_sources_changed")
	}
	objects, changes := obj(proof["objects"]), obj(proof["changes"])
	for _, root := range s.roots {
		for _, path := range []string{root, filepath.Join(root, "workbuddy.db")} {
			before, now := obj(objects[path]), obj(d.objects[path])
			if before["volume"] != now["volume"] || before["file_id"] != now["file_id"] || before["created"] != now["created"] {
				return errors.New("workbuddy_original_store_replaced")
			}
		}
		if !completed && obj(obj(proof["images"])[root])["retained_rows_sha256"] != obj(d.images[root])["retained_rows_sha256"] {
			return errors.New("workbuddy_retained_rows_changed")
		}
	}
	if completed {
		return nil
	}
	expected := maps.Clone(objects)
	for path, raw := range changes {
		change := obj(raw)
		if change["remove"] == true {
			delete(expected, path)
			continue
		}
		item := maps.Clone(obj(objects[path]))
		got := obj(d.objects[path])
		delete(item, "written")
		delete(item, "changed")
		delete(got, "written")
		delete(got, "changed")
		item["bytes"], item["sha256"] = change["bytes"], change["sha256"]
		expected[path] = item
	}
	if !sameJSON(expected, d.objects) {
		return errors.New("workbuddy_after_image_or_kept_file_changed")
	}
	return nil
}

func buddyClosed(roots []string) error {
	for _, root := range roots {
		if err := maintenance.CheckWorkBuddyClosed(root); err != nil {
			return err
		}
	}
	return nil
}

func buddyLease(tx *hostfs.FileTransaction, path string, expected doc) error {
	f, err := tx.OpenDirectory(path)
	if err != nil {
		return err
	}
	defer f.Close()
	id, ok := hostfs.OpenIdentity(f)
	approved := offlineDirectoryID(expected)
	if !ok || len(approved) < 2 || fmt.Sprint(id.Device) != text(expected["volume"]) || id.File != fmt.Sprint(approved[1]) {
		return errors.New("workbuddy_directory_identity_changed")
	}
	return tx.FreezeNames(path)
}

func buddyRemove(tx *hostfs.FileTransaction, path string, want doc) error {
	f, err := tx.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
	if err != nil {
		return err
	}
	got, _, err := offlineHeld(f, false, false, 512<<20)
	closed := f.Close()
	if err != nil || closed != nil || !sameJSON(got, want) {
		return errors.New("workbuddy_artifact_identity_changed")
	}
	return tx.Remove(path)
}

func buddyWrite(p doc, s *buddyScope, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	defer tx.Close()
	r := legacy.BatchResult{Goal: "blocked"}
	if err := buddyClosed(s.roots); err != nil {
		return r, err
	}
	d, err := buddyBefore(p, s)
	if err != nil {
		return r, err
	}
	receipt, body, err := offlineMarker(p)
	if err != nil {
		return r, err
	}
	for _, path := range append(sorted(d.parents), filepath.Dir(receipt)) {
		release, err := hostfs.FenceDirectory(path)
		if err != nil {
			return r, err
		}
		defer release()
	}
	for _, path := range sorted(d.parents) {
		current, _, err := offlineStat(path, true, true, 0)
		if err != nil || !sameJSON(current, d.objects[path]) {
			return r, errors.New("workbuddy_restore_source_parent_changed")
		}
	}
	// Reject open database writers before a namespace lease can touch a
	// directory clock. Reacquire the original objects inside the transaction.
	for _, root := range s.roots {
		f, err := offlineHandle(filepath.Join(root, "workbuddy.db"), windows.GENERIC_READ, 0, false)
		if err != nil {
			return r, errors.New("workbuddy_database_busy")
		}
		if err = f.Close(); err != nil {
			return r, err
		}
	}
	aid := buddyActionID(p)
	if err = mark(aid, "mutation_started", false); err != nil {
		return r, err
	}
	for _, path := range d.launcher["absent_paths"].([]string) {
		if err = tx.ReserveDirectory(path); err != nil {
			return r, fmt.Errorf("workbuddy_fallback_namespace_lease: %w", err)
		}
	}
	// Parent first, then every observed child directory. An open handle to
	// projects/<slug> must not be able to introduce a new recovery transcript.
	for _, path := range sorted(d.directories) {
		if err = buddyLease(tx, path, obj(d.objects[path])); err != nil {
			return r, fmt.Errorf("workbuddy_directory_lease: %w", err)
		}
	}
	for _, path := range sorted(d.directories) {
		digest, e := buddyNames(path, tx.DirectoryReader)
		if e != nil {
			return r, fmt.Errorf("workbuddy_held_membership: %w", e)
		}
		if digest != d.membership[path] {
			return r, errors.New("workbuddy_held_membership_changed")
		}
	}
	var keep []*os.File
	defer func() {
		for _, f := range keep {
			f.Close()
		}
	}()
	for _, path := range sorted(d.objects) {
		want := obj(d.objects[path])
		if want["directory"] == true || d.changes[path] != nil {
			continue
		}
		f, err := offlineHandle(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, false)
		if err != nil {
			return r, err
		}
		keep = append(keep, f)
		actual, _, err := offlineHeld(f, false, false, 512<<20)
		if err != nil || !sameJSON(actual, want) {
			return r, errors.New("workbuddy_retained_source_changed")
		}
	}
	for _, path := range sorted(d.changes) {
		want := obj(d.objects[path])
		if obj(d.changes[path])["remove"] == true {
			err = buddyRemove(tx, path, want)
		} else {
			err = stageT3File(tx, path, want, d.writes[path])
		}
		if err != nil {
			return r, fmt.Errorf("workbuddy_stage_changed: %w", err)
		}
	}
	if err = buddyClosed(s.roots); err != nil {
		return r, err
	}
	if err = stageOfflineProof(tx, receipt, body); err != nil {
		return r, err
	}
	// The journal, both physically bound receipts and every root commit in
	// this call. No frontend can observe a partial SQL/JSON transition.
	if err = mark(aid, "mutation_observed", true); err != nil {
		return r, err
	}
	r.Modified = true
	if committed, err := offlineCommitted(p); err != nil || !committed {
		return r, errors.New("workbuddy_commit_receipts_unverified")
	}
	if err = buddyAfter(p, s, false); err != nil {
		return r, err
	}
	if err = mark(aid, "verified", false); err != nil {
		return r, err
	}
	r.Goal, r.ScanComplete, r.Verified = "complete", true, []string{aid}
	return r, nil
}
