package frontrecords

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

// A name lease can affect both directory clocks even if NTFS rolls back.
// Freeze the identity of every leased directory and its parent in the plan.
func officeDirs(w doc) []any {
	dirs := []any{}
	objects := obj(w["objects"])
	for _, path := range sorted(objects) {
		if obj(objects[path])["directory"] == true {
			dirs = append(dirs, doc{"path": path, "identity": offlineDirectoryID(obj(objects[path]))})
		}
	}
	return dirs
}

func officeClosed(w doc) error {
	for _, k := range []string{"profile", "sdk"} {
		if err := offlineClosed("qwenwork", text(w[k]), nil); err != nil {
			return err
		}
	}
	return nil
}

func officeDispatch(p doc, children []doc, phase int) error {
	w := obj(p["proof"])
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return e
	}
	defer tx.Close()
	dirs := officeDirs(w)
	result, e := legacy.ExecuteOfficeGroup(children, phase, tx, dirs, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		defer tx.Close()
		return officeWrite(p, children, phase, tx, mark)
	})
	if e != nil {
		return e
	}
	if result["goal_status"] != "complete" {
		if bs, ok := result["blockers"].([]doc); ok && len(bs) > 0 {
			return errors.New(text(bs[0]["message"]))
		}
		return errors.New("office_incomplete_batch")
	}
	return nil
}

func officeWrite(p doc, children []doc, phase int, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "blocked"}
	w := obj(p["proof"])
	role := officeRoles[phase]
	aid := "office:" + role
	if e := officeClosed(w); e != nil {
		return r, e
	}
	for i, ch := range children {
		done, e := officeCommitted(p, ch, i)
		if e != nil || done != (i < phase) {
			return r, errors.New("office_peer_commit_changed")
		}
	}
	receipt, body, e := officeProof(p, children[phase], phase)
	if e != nil {
		return r, e
	}
	profileParent, sdkParent := filepath.Dir(text(w["profile"])), filepath.Dir(text(w["sdk"]))
	for _, dir := range []string{profileParent, sdkParent, filepath.Dir(receipt)} {
		release, e := hostfs.FenceDirectory(dir)
		if e != nil {
			return r, e
		}
		defer release()
	}
	if e = officeView(w, phase); e != nil {
		return r, e
	}
	var changed map[string][]byte
	if phase > 0 {
		images, e := officeImages(w, phase, phase)
		if e != nil {
			return r, e
		}
		changed = images[phase]
		if !sameJSON(officeImageHashes(changed), obj(w["images"])[role]) {
			return r, errors.New("office_private_image_changed")
		}
	}
	if e = officeClosed(w); e != nil {
		return r, e
	}
	if e = mark(aid, "mutation_started", false); e != nil {
		return r, e
	}
	objects := obj(w["objects"])
	for _, raw := range officeDirs(w) {
		dir := text(obj(raw)["path"])
		if dir == profileParent || dir == sdkParent {
			continue
		}
		f, err := tx.OpenDirectory(dir)
		if err != nil {
			return r, err
		}
		id, ok := hostfs.OpenIdentity(f)
		matches := ok && sameJSON(obj(raw)["identity"], []any{id.Device, json.Number(id.File)})
		if matches {
			err = tx.FreezeNames(dir)
		}
		closed := f.Close()
		if !matches || closed != nil {
			return r, errors.New("office_namespace_identity_unverified")
		}
		if err != nil {
			return r, fmt.Errorf("office_namespace_lease_unavailable: %w", err)
		}
	}
	current, e := officeSnapshot(w)
	if e != nil {
		return r, e
	}
	if e = officeMatch(w, phase, current); e != nil {
		return r, e
	}
	removed := map[string]bool{}
	if phase == 0 {
		for _, v := range array(w["sessions"]) {
			removed[text(obj(v)["transcript"])] = true
		}
	}
	for _, path := range sorted(current) {
		before := obj(current[path])
		if before["directory"] == true {
			continue
		}
		if data, write := changed[path]; write {
			if e = stageT3File(tx, path, before, data); e != nil {
				return r, e
			}
			continue
		}
		if removed[path] {
			file, err := tx.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
			if err != nil {
				return r, err
			}
			got, _, err := offlineHeld(file, false, false, 512<<20)
			closeErr := file.Close()
			if err != nil || closeErr != nil || !sameJSON(got, objects[path]) {
				return r, errors.New("office_transcript_identity_changed")
			}
			if e = tx.Remove(path); e != nil {
				return r, e
			}
			continue
		}
		held, err := offlineHandle(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, false)
		if err != nil {
			return r, err
		}
		defer held.Close()
		got, _, err := offlineHeld(held, false, false, 512<<20)
		if err != nil || !sameJSON(got, before) {
			return r, errors.New("office_retained_file_changed")
		}
	}
	if e = officeClosed(w); e != nil {
		return r, e
	}
	if e = stageOfflineProof(tx, receipt, body); e != nil {
		return r, e
	}
	// This checkpoint, the receipt pair and all stage effects commit together.
	if e = mark(aid, "mutation_observed", true); e != nil {
		return r, e
	}
	r.Modified = true
	sealed, e := officeCommitted(p, children[phase], phase)
	if e != nil || !sealed {
		return r, errors.New("office_commit_proof_missing")
	}
	if e = officeView(w, phase+1); e != nil {
		return r, e
	}
	if e = mark(aid, "verified", false); e != nil {
		return r, e
	}
	r.Goal, r.Verified, r.ScanComplete = "complete", []string{aid}, true
	return r, nil
}
