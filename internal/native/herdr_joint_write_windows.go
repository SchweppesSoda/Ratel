package native

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

func hbClosed(f doc) error {
	names := map[string]bool{"herdr.exe": true, "herdr-dev.exe": true, "herdr": true, "herdr-dev": true}
	for _, v := range hbArray(f["runtime_binaries"]) {
		names[strings.ToLower(filepath.Base(str(hbObj(v)["path"])))] = true
	}
	pids := map[uint32]bool{}
	for _, v := range hbArray(f["session_endpoints"]) {
		if pid := hbNumber(hbObj(v)["pid"]); pid != 0 {
			pids[uint32(pid)] = true
		}
	}
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	var ent windows.ProcessEntry32
	ent.Size = uint32(unsafe.Sizeof(ent))
	for e = windows.Process32First(h, &ent); e == nil; e = windows.Process32Next(h, &ent) {
		if pids[ent.ProcessID] || names[strings.ToLower(windows.UTF16ToString(ent.ExeFile[:]))] {
			return hbErr("writer_running")
		}
	}
	if !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return hbErr("writer_census_unverified")
	}
	return nil
}

func hbCheckHeld(file *os.File, want doc, limit int64) error {
	id, ok := hostfs.OpenIdentity(file)
	info, e := file.Stat()
	if e != nil || !ok || id.Links != 1 || !info.Mode().IsRegular() || info.Size() > limit ||
		!hbEqual(want["identity"], []any{id.Device, json.Number(id.File)}) || !hbEqual(want["size"], info.Size()) ||
		!hbEqual(want["mtime_ns"], info.ModTime().UnixNano()) || hostfs.CheckStreams(file, false) != nil {
		return hbErr("held_file_identity_changed")
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(file, limit+1))
	if e != nil || n != info.Size() || hex.EncodeToString(h.Sum(nil)) != want["sha256"] {
		return hbErr("held_source_changed")
	}
	return nil
}

func hbWithRuntime(f doc, run func() error) error {
	if e := hbClosed(f); e != nil {
		return e
	}
	for _, v := range hbArray(f["runtime_binaries"]) {
		bin := hbObj(v)
		path := str(bin["path"])
		release, e := hostfs.FenceDirectory(filepath.Dir(path))
		if e != nil {
			return e
		}
		defer release()
		p, e := windows.UTF16PtrFromString(path)
		if e != nil {
			return e
		}
		h, e := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if e != nil {
			return hbErr("runtime_exclusive_lease_unavailable")
		}
		file := os.NewFile(uintptr(h), path)
		defer file.Close()
		if e = hbCheckHeld(file, bin, 256<<20); e != nil {
			return e
		}
	}
	for _, v := range hbArray(f["session_endpoints"]) {
		name, e := windows.UTF16PtrFromString(str(hbObj(v)["endpoint"]))
		if e != nil {
			return e
		}
		h, e := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE, windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 4096, 4096, 0, nil)
		if e != nil {
			return fmt.Errorf("herdr_endpoint_lease_unavailable: %w", e)
		}
		defer windows.CloseHandle(h)
	}
	if e := hbClosed(f); e != nil {
		return e
	}
	return run()
}

func hbJointEngine(f doc) string {
	if f["engine"] == "claude" || f["engine"] == "pi" {
		return str(f["engine"])
	}
	return "codex"
}

func hbCheckBefore(f doc) ([]hbJointFile, error) {
	ids := hbArray(f["record_ids"])
	if len(ids) != 1 {
		return nil, hbErr("invalid_selection")
	}
	m, e := parseHerdrManifest([]byte(canonical(f["binding_manifest"])))
	if e != nil {
		return nil, e
	}
	fresh, files, e := hbBefore(m, str(f[hbJointEngine(f)+"_bin"]), str(ids[0]), hbJointEngine(f))
	if e != nil {
		return nil, e
	}
	if !hbEqual(fresh, f) {
		return nil, hbErr("approved_profile_changed")
	}
	return files, nil
}

func hbCheckAfter(f doc) error {
	m, e := parseHerdrManifest([]byte(canonical(f["binding_manifest"])))
	if e != nil {
		return e
	}
	scope, _, sources, e := hbJointScope(m, str(f[hbJointEngine(f)+"_bin"]), hbJointEngine(f))
	if e != nil {
		return e
	}
	for key, value := range scope {
		if !hbEqual(f[key], value) {
			return hbErr("profile_or_recovery_namespace_changed")
		}
	}
	want := hbArray(f["files"])
	files, e := hbLoadFiles(str(f["profile"]), sources)
	if e != nil || len(files) != len(want) {
		return hbErr("after_membership_changed")
	}
	for i, file := range files {
		row := hbObj(want[i])
		expected := shallow(row)
		for _, key := range []string{"sha256", "size", "layout_fingerprint"} {
			expected[key] = row["after_"+key]
			delete(expected, "after_"+key)
		}
		if row["sha256"] != row["after_sha256"] {
			delete(expected, "mtime_ns")
			delete(file.meta, "mtime_ns")
		}
		if !hbEqual(expected, file.meta) {
			return hbErr("after_image_or_identity_changed")
		}
	}
	_, _, e = AuditHerdrHistory(str(f["profile"]))
	return e
}

func hbTransaction(f doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint, runNative func() error) (legacy.BatchResult, error) {
	result := legacy.BatchResult{Goal: "unknown"}
	files, e := hbCheckBefore(f)
	if e != nil {
		return result, e
	}
	root := str(f["profile"])
	aid := str(hbObj(hbArray(f["actions"])[0])["action_id"])
	release, e := hostfs.FenceDirectory(filepath.Dir(root))
	if e != nil {
		return result, e
	}
	defer release()
	e = hbWithRuntime(f, func() error {
		ids := hbArray(f["profile_identity"])
		dir, e := aggregateDirectory(tx, root, doc{"device": ids[0], "inode": ids[1]})
		if e != nil {
			return e
		}
		// A transacted rename of the profile holds its entire subtree. A
		// second rename below it could advance a retained session's clock.
		if e = mark(aid, "mutation_started", false); e == nil {
			e = tx.FreezeNames(root)
		}
		dir.Close()
		if e != nil {
			return fmt.Errorf("herdr_directory_lease: %w", e)
		}
		// The transaction has fenced each spelling, including empty sessions
		// and directories where a new restore copy could otherwise appear.
		sources, e := herdrFiles(root)
		if e != nil {
			return fmt.Errorf("herdr_source_membership_unavailable: %w", e)
		}
		if len(sources) != len(files) {
			return hbErr("source_count_changed")
		}
		for i, s := range sources {
			if s != files[i].herdrFile {
				return hbErr("source_locator_changed")
			}
		}
		m := hbObj(f["binding_manifest"])
		stores := map[[2]string]hbStore{}
		for _, b := range hbArray(m["native_stores"]) {
			stores[[2]string{str(hbObj(b)["session"]), hbJointEngine(f)}] = hbStore{}
		}
		dirsNow, endpoints, e := hbNamespace(str(m["profile_root"]), sources, stores)
		if e != nil || !hbEqual(dirsNow, f["directory_membership"]) || len(endpoints) != len(hbArray(f["session_endpoints"])) {
			return hbErr("namespace_changed")
		}
		for i, item := range endpoints {
			expected := shallow(hbObj(hbArray(f["session_endpoints"])[i]))
			delete(expected, "pid")
			if !hbEqual(item, expected) {
				return hbErr("endpoint_changed")
			}
			if item["absent"] == true {
				continue
			}
			marker, e := tx.Open(filepath.Join(root, str(item["marker"])), windows.GENERIC_READ, windows.OPEN_EXISTING, nil)
			if e != nil {
				return e
			}
			defer marker.Close()
			if e = hbCheckHeld(marker, hbObj(item["file"]), 128); e != nil {
				return e
			}
		}
		handles := make([]*os.File, len(files))
		for i, src := range files {
			access := uint32(windows.GENERIC_READ)
			if src.next != nil {
				access |= windows.GENERIC_WRITE
			}
			held, e := tx.Open(src.path, access, windows.OPEN_EXISTING, nil)
			if e != nil {
				return e
			}
			defer held.Close()
			if e = hbCheckHeld(held, src.meta, 16<<20); e != nil {
				return e
			}
			handles[i] = held
		}
		if e = hbClosed(f); e != nil {
			return e
		}
		if e = runNative(); e != nil {
			return e
		}
		if e = hbClosed(f); e != nil {
			return e
		}
		for i, src := range files {
			if src.next != nil {
				if e = aggregateWriteHeld(handles[i], src.next); e != nil {
					return e
				}
			}
		}
		// The observed event and all current, temporary and recovery files
		// become visible in the same commit.
		return mark(aid, "mutation_observed", true)
	})
	if e != nil {
		return result, e
	}
	result.Modified = true
	if e = hbCheckAfter(f); e != nil {
		return result, e
	}
	if e = mark(aid, "verified", false); e != nil {
		return result, e
	}
	result.Goal, result.ScanComplete, result.Verified = "complete", true, []string{aid}
	return result, nil
}

// HerdrJointFront is entered only by the approved parent. A prior attempt
// may establish completion by observation, never by invoking the writer again.
func HerdrJointFront(verb string, p doc, runNative func() error) (doc, error) {
	f := hbObj(p["frontend"])
	root := str(f["profile"])
	actions := hbArray(f["actions"])
	if len(actions) != 1 ||
		verb != "status" && verb != "verify" && (verb != "apply" || runNative == nil) {
		return nil, hbErr("parent_binding_invalid")
	}
	child, e := legacy.JointFrontendChild(p, "herdr", "herdr_joint_profile")
	if e != nil {
		return nil, e
	}
	cid, digest := str(child["operation_id"]), str(child["plan_sha256"])
	aid := str(hbObj(actions[0])["action_id"])
	fact := doc{"goal_status": "ready", "modified": false, "mutation_started": false}
	uncertain := func(err error) (doc, error) {
		m, s, _ := legacy.InterruptedFacts(root, cid, digest)
		cm, cs := legacy.ContendedBatchFacts(root, cid, digest)
		fact["goal_status"] = "unknown"
		fact["modified"] = fact["modified"] == true || m || cm
		fact["mutation_started"] = fact["mutation_started"] == true || s || cs
		return fact, err
	}
	j, e := legacy.LookupBatch(root, cid)
	if !errors.Is(e, os.ErrNotExist) {
		if e != nil {
			return uncertain(e)
		}
		owner := j.Plan
		if owner == nil {
			owner = j.Receipt
		}
		if owner["plan_sha256"] != digest {
			return uncertain(hbErr("child_approval_changed"))
		}
		for _, item := range []doc{j.State, j.Result, j.Receipt} {
			fact["modified"] = fact["modified"] == true || item["modified"] == true
			fact["mutation_started"] = fact["mutation_started"] == true || item["mutation_started"] == true
		}
		if j.Locked && j.DirectoryClockChanged(aid, f["approved_directory_metadata"]) {
			fact["modified"] = true
		}
		if j.MutationObserved(aid) || j.Receipt["goal_status"] == "complete" && fact["modified"] == true && fact["mutation_started"] == true {
			if e = hbCheckAfter(f); e != nil {
				return uncertain(e)
			}
			fact["goal_status"] = "complete"
			return fact, nil
		}
		if j.Locked || fact["mutation_started"] == true || fact["modified"] == true {
			return uncertain(hbErr("unconfirmed_transaction"))
		}
	}
	if _, e = hbCheckBefore(f); e != nil {
		fact["goal_status"] = "blocked"
		return fact, e
	}
	if verb != "apply" {
		return fact, nil
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return nil, e
	}
	defer tx.Close()
	r, e := legacy.ExecuteOfflineGroup(root, child, tx, hbArray(f["approved_directory_metadata"]), func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return hbTransaction(f, tx, mark, runNative)
	})
	if e != nil {
		return uncertain(e)
	}
	return r, nil
}
