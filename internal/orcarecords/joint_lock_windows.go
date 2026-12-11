package orcarecords

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

func orcaClosed() error {
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	count := 0
	for e = windows.Process32First(h, &p); e == nil; e = windows.Process32Next(h, &p) {
		count++
		name := strings.ToLower(windows.UTF16ToString(p.ExeFile[:]))
		if name == "orca.exe" || name == "orcad.exe" || name == "orca-dev.exe" || name == "orca-desktop.exe" {
			return errors.New("orca_joint_frontend_running")
		}
	}
	if count == 0 || !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return errors.New("orca_joint_process_census_unavailable")
	}
	return nil
}

func jointLayout(root string, dirs, files doc) error {
	for path, want := range dirs {
		id, _, e := jointID(path, true)
		if e != nil || compact(id) != compact(want) {
			return errors.New("orca_joint_replaced_directory")
		}
		if path != root && !inDir(path, filepath.Join(root, "profiles")) && path != filepath.Join(root, "profiles") {
			continue
		}
		entries, code := listDir(path)
		if code != "present" {
			return errors.New("orca_joint_directory_unreadable")
		}
		for _, entry := range entries {
			if dirs[entry] == nil && files[entry] == nil {
				return errors.New("orca_joint_new_source")
			}
		}
	}
	return nil
}

func jointAfter(f doc) error {
	return checkGeneration(f, nil)
}

func checkGeneration(f doc, pairingFileID []any) error {
	root := text(f["profile"])
	dirs, files := asControllerDoc(f["directories"]), asControllerDoc(f["files"])
	if len(dirs) == 0 || len(files) == 0 {
		return errors.New("orca_joint_incomplete_frozen_scope")
	}
	for path, w := range files {
		want := asControllerDoc(w)
		id, st, e := jointID(path, false)
		if e != nil || compact(id) != compact(want["identity"]) {
			return errors.New("orca_joint_file_replaced")
		}
		raw, e := hostfs.ReadMetadata(path, st, 256<<20)
		if e != nil || hashController(raw) != want["expected_sha256"] {
			return errors.New("orca_joint_committed_generation_changed")
		}
	}
	if pairingFileID != nil {
		path := filepath.Join(root, "orca-e2ee-keypair.json")
		id, _, err := jointID(path, false)
		if err != nil || compact(id) != compact(pairingFileID) {
			return errors.New("orca_restore_pairing_file_changed")
		}
		files[path] = id
	}
	return jointLayout(root, dirs, files)
}

func heldSource(tx *hostfs.FileTransaction, path string, src *jointFile) (*os.File, error) {
	var f *os.File
	var e error
	if filepath.Base(path) == ".orca-managed-home" {
		// Codex owns this directory during the callback. Deny name and
		// content changes to the marker while permitting ordinary reads.
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return nil, err
		}
		f = os.NewFile(uintptr(h), path)
	} else {
		access := uint32(windows.GENERIC_READ)
		if src.after != nil {
			access |= windows.GENERIC_WRITE
		}
		f, e = tx.Open(path, access, windows.OPEN_EXISTING, nil)
		if e != nil {
			return nil, e
		}
	}
	id, ok := hostfs.OpenIdentity(f)
	data, e := io.ReadAll(io.LimitReader(f, (256<<20)+1))
	st, se := f.Stat()
	if !ok || id.Links != 1 || e != nil || se != nil || st.ModTime().UnixNano() != src.before["mtime_ns"] ||
		compact([]any{id.Device, json.Number(id.File)}) != compact(src.before["identity"]) ||
		hostfs.CheckStreams(f, false) != nil || hashController(data) != src.before["sha256"] {
		f.Close()
		return nil, errors.New("orca_joint_held_file_changed")
	}
	return f, nil
}

func writeSource(f *os.File, data []byte) error {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	if _, e := f.Write(data); e != nil {
		return e
	}
	if e := f.Truncate(int64(len(data))); e != nil {
		return e
	}
	if e := f.Sync(); e != nil {
		return e
	}
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	bytes, e := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
	if e != nil || hashController(bytes) != hashController(data) {
		return errors.New("orca_joint_staged_image_changed")
	}
	return nil
}

func (s *jointSnapshot) transact(tx *hostfs.FileTransaction, proof doc, mark legacy.Checkpoint, runNative func() error) (legacy.BatchResult, error) {
	result := legacy.BatchResult{Goal: "unknown"}
	if e := orcaClosed(); e != nil {
		return result, e
	}
	release, e := hostfs.FenceDirectory(s.home)
	if e != nil {
		return result, e
	}
	defer release()
	files := asControllerDoc(proof["files"])
	if e = jointLayout(s.root, s.dirs, files); e != nil {
		return result, e
	}
	actions := controllerItems(proof["actions"])
	aid := text(asControllerDoc(actions[0])["action_id"])
	if e = mark(aid, "mutation_started", false); e != nil {
		return result, e
	}
	// Leasing all userData also makes the managed Codex home read-only.
	// Instead fence its ancestors and reserve every absent authority name.
	// The independent profiles subtree can be leased recursively, including
	// arbitrary future export names, until the observation commits.
	profiles := filepath.Join(s.root, "profiles")
	if s.dirs[profiles] != nil {
		dir, e := tx.OpenDirectory(profiles)
		if e != nil {
			return result, e
		}
		id, ok := hostfs.OpenIdentity(dir)
		if !ok || compact([]any{id.Device, json.Number(id.File)}) != compact(s.dirs[profiles]) || hostfs.CheckStreams(dir, true) != nil {
			dir.Close()
			return result, errors.New("orca_joint_profile_tree_changed")
		}
		e = tx.FreezeNames(profiles)
		dir.Close()
		if e != nil {
			return result, e
		}
	}
	for _, name := range jointLeaves() {
		path := filepath.Join(s.root, name)
		if s.files[path] == nil && s.dirs[path] == nil {
			if e = tx.Reserve(path); e != nil {
				return result, e
			}
		}
	}
	held := map[string]*os.File{}
	defer func() {
		for _, file := range held {
			file.Close()
		}
	}()
	paths := sortedKeys(s.files)
	for _, path := range paths {
		file, e := heldSource(tx, path, s.files[path])
		if e != nil {
			return result, e
		}
		held[path] = file
	}
	if e = jointLayout(s.root, s.dirs, files); e != nil {
		return result, e
	}
	if e = orcaClosed(); e != nil {
		return result, e
	}
	if e = runNative(); e != nil {
		return result, e
	}
	if e = orcaClosed(); e != nil {
		return result, e
	}
	if e = jointLayout(s.root, s.dirs, files); e != nil {
		return result, e
	}
	for _, path := range paths {
		if data := s.files[path].after; data != nil {
			if e = writeSource(held[path], data); e != nil {
				return result, e
			}
		}
	}
	// Keep original file handles exclusive through the commit. Only this
	// checkpoint can make the staged frontend images externally visible.
	if e = mark(aid, "mutation_observed", true); e != nil {
		return result, e
	}
	result.Modified = true
	for _, path := range paths {
		if e = held[path].Close(); e != nil {
			return result, e
		}
		delete(held, path)
	}
	if e = jointAfter(proof); e != nil {
		return result, e
	}
	if e = mark(aid, "verified", false); e != nil {
		return result, e
	}
	result.Goal, result.ScanComplete = "complete", true
	for _, item := range actions {
		result.Verified = append(result.Verified, text(asControllerDoc(item)["action_id"]))
	}
	slices.Sort(result.Verified)
	return result, nil
}
