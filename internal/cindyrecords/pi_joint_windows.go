package cindyrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"golang.org/x/sys/windows"
)

// The packaged tombstone trigger erases the SDK pointer. Its frontend row
// and the unreferenced transcript then require two independent exact IDs.
func piBefore(o options, frozen doc) (doc, controllerImage, error) {
	var img controllerImage
	n, e := jointNamespace(o)
	if e != nil {
		return nil, img, e
	}
	f, _, e := cindyEnvironment(n, o)
	if e != nil {
		return nil, img, e
	}
	original, e := agy.ReplicaIdentity(n.db)
	if e != nil {
		return nil, img, e
	}
	refs, e := readDatabase(n.db, n.root, n.home)
	if e != nil {
		return nil, img, e
	}
	var selected binding
	var nid string
	for _, id := range o["record_id"] {
		matched := false
		for _, b := range refs {
			if b.boundary == nil && (id == b.id || id == "cindy:"+b.id) {
				if selected.id != "" || b.engine != "pi" || b.host != "local" {
					return nil, img, bad("cindy_pi_ambiguous_frontend")
				}
				selected, matched = b, true
			}
		}
		if !matched {
			if nid != "" || !cindyThreadID.MatchString(id) {
				return nil, img, bad("cindy_pi_exact_native_id_required")
			}
			nid = id
		}
	}
	if selected.id == "" || nid == "" {
		return nil, img, bad("cindy_pi_select_both_records")
	}
	path := str(frozen["session_path"])
	known := map[string]bool{}
	if frozen == nil {
		rows, e := records.CindyPiHandles(n.root)
		if e != nil {
			return nil, img, e
		}
		for _, row := range rows {
			known[str(row["path"])] = true
			if row["record_id"] == nid {
				if path != "" {
					return nil, img, bad("cindy_pi_header_ambiguous")
				}
				path = str(row["path"])
			}
		}
	}
	if path == "" || str(selected.handle) != path && !(selected.status == "deleted" && selected.handle == nil) {
		return nil, img, bad("cindy_pi_session_path_mismatch")
	}
	for _, b := range refs {
		if b.id == selected.id && b.boundary == nil {
			continue
		}
		if b.id == selected.id {
			return nil, img, bad("cindy_pi_history_unqualified")
		}
		if b.engine != "pi" {
			continue
		}
		handle := str(b.handle)
		// An unqualified spelling (short name, link, alternate volume
		// locator) might refer to the target. Require a retained member
		// of the independently scanned profile. Replays verify that same
		// membership in the native child and the original database image.
		if b.host == "local" && handle == "" && b.status == "deleted" {
			continue
		}
		if b.host != "local" || handle == "" || frozen == nil && !known[handle] || legacy.PathSpelling(handle) == legacy.PathSpelling(path) {
			return nil, img, bad("cindy_pi_protective_reference")
		}
	}
	img, e = jointImage(n, selected.id, path, false, "pi")
	if e != nil {
		return nil, img, e
	}
	if current, err := agy.ReplicaIdentity(n.db); err != nil || current != original {
		return nil, img, bad("cindy_pi_database_changed")
	}
	if current, err := jointNamespace(o); err != nil || current != n {
		return nil, img, bad("cindy_pi_namespace_changed")
	}
	if current, _, err := cindyEnvironment(n, o); err != nil || !sameCindy(f, current) {
		return nil, img, bad("cindy_pi_environment_changed")
	}
	bin := last(o, "pi_bin")
	runtime, close, e := piRuntime(bin)
	if e != nil {
		return nil, img, e
	}
	defer close()
	f["engine"], f["pi_agent_dir"], f["pi_session_dir"], f["session_path"] = "pi", filepath.Dir(n.home), n.home, path
	f["pi_bin"], f["objects"] = bin, doc{bin: runtime}
	f["session_id"], f["thread_id"], f["native_ids"], f["record_ids"] = selected.id, path, []string{nid}, o["record_id"]
	f["original_sha256"], f["expected_sha256"], f["rows"] = sum(img.old), sum(img.new), img.witness
	f["actions"] = []doc{{"action_id": "cindy-session:" + selected.id, "kind": controllerFamily, "database": n.db, "session_id": selected.id, "owned_rows": img.witness["owned_rows"]},
		{"action_id": "cindy-reference:" + selected.id, "kind": "remove_frontend_reference", "session_id": selected.id, "thread_id": nid, "binding_key": selected.bindingKey(), "pointer_absent": selected.handle == nil}}
	return f, img, nil
}

func piRuntime(path string) (doc, func(), error) {
	physical, e := legacy.PhysicalPath(path)
	if e != nil || hostfs.Local(path) == "" || path != physical {
		return nil, nil, bad("cindy_pi_explicit_runtime_required")
	}
	release, e := hostfs.FenceDirectory(filepath.Dir(path))
	if e != nil {
		return nil, nil, e
	}
	name, e := windows.UTF16PtrFromString(path)
	if e != nil {
		release()
		return nil, nil, e
	}
	h, e := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		release()
		return nil, nil, e
	}
	file := os.NewFile(uintptr(h), path)
	close := func() { file.Close(); release() }
	id, ok := hostfs.OpenIdentity(file)
	digest := sha256.New()
	size, e := io.Copy(digest, file)
	if !ok || id.Links != 1 || e != nil || size == 0 || hostfs.CheckStreams(file, false) != nil {
		close()
		return nil, nil, bad("cindy_pi_runtime_unavailable")
	}
	return doc{"file": id.File, "device": id.Device, "sha256": hex.EncodeToString(digest.Sum(nil))}, close, nil
}

func refreshCindy(o options, f doc) (doc, controllerImage, error) {
	var current doc
	var img controllerImage
	var err error
	if last(o, "engine") == "pi" {
		current, img, err = piBefore(o, f)
	} else {
		current, img, err = cindyBefore(o, false)
	}
	if err == nil && historicalXDTRegistry(last(o, "cindy_db"), cindyObj(f["accounts"])) {
		observed := cindyObj(current["accounts"])
		if observed["absent"] != true {
			return nil, img, bad("cindy_joint_registry_outside_original_approval")
		}
		delete(observed, "path")
		delete(observed, "absent")
	}
	if err == nil {
		err = compareHistoricalCindyLocations(current, f)
	}
	return current, img, err
}

func PiJointPlan(o options) (doc, error) {
	f, _, e := piBefore(o, nil)
	return f, e
}

func PiJointFront(verb string, p doc, runNative native.JointCommit) (doc, error) {
	if verb != "apply" {
		return CindyJointFront(verb, p, runNative)
	}
	f := cindyObj(p["frontend"])
	bin := str(f["pi_bin"])
	got, close, e := piRuntime(bin)
	if e != nil {
		return nil, e
	}
	defer close()
	if !sameCindy(got, cindyObj(f["objects"])[bin]) {
		return nil, bad("cindy_pi_runtime_changed")
	}
	return CindyJointFront(verb, p, runNative)
}
