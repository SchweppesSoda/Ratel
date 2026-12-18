package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/cindyrecords"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/orcarecords"
	"golang.org/x/sys/windows"
)

var changedController = errors.New("remote_controller_generation_changed")

func pairedHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pairedIdentity(path string, dir bool) ([]any, error) {
	_, id, e := inspectPath(path, dir)
	if e != nil {
		return nil, e
	}
	return []any{id.Device, json.Number(id.File)}, nil
}

func pairedFiles(root string) (object, error) {
	entries, e := os.ReadDir(root)
	if e != nil || len(entries) == 0 || len(entries) > 32 {
		return nil, changedController
	}
	files := object{}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		st, id, e := inspectPath(path, false)
		if e != nil {
			return nil, e
		}
		data, e := hostfs.ReadMetadata(path, st, 256<<20)
		if e != nil {
			return nil, e
		}
		files[path] = object{"identity": []any{id.Device, json.Number(id.File)}, "sha256": pairedHash(data)}
	}
	return files, nil
}

func pairedSnapshot(selection, env object) (object, map[string][]byte, error) {
	root := str(selection["root"])
	if hostfs.Local(root) != root || root == "" || filepath.Dir(root) == root {
		return nil, nil, changedController
	}
	dirs := []object{}
	for _, path := range []string{filepath.Dir(root), root} {
		id, e := pairedIdentity(path, true)
		if e != nil {
			return nil, nil, e
		}
		dirs = append(dirs, object{"path": path, "identity": id, "reason": "offline controller directory lease"})
	}
	before, e := pairedFiles(root)
	if e != nil {
		return nil, nil, e
	}
	var view object
	var images map[string][]byte
	switch selection["client"] {
	case "cindy":
		database := str(selection["database"])
		if len(before) != 1 || before[database] == nil || selection["record_id"] != env["cindy_task"] || sessionMap(env["owner"])["client"] != "native" {
			return nil, nil, changedController
		}
		var image []byte
		view, image, e = cindyrecords.PairedImage(root, database, str(selection["record_id"]), str(env["destination"]), str(env["record_id"]))
		images = map[string][]byte{database: image}
	case "orca":
		if selection["record_id"] != env["record_id"] || sessionMap(env["owner"])["client"] != "orca" {
			return nil, nil, changedController
		}
		view, images, e = orcarecords.PairedImages(root, str(selection["record_id"]), str(env["authority"]), str(env["workspace_id"]))
	default:
		return nil, nil, changedController
	}
	if e != nil {
		return nil, nil, e
	}
	after, e := pairedFiles(root)
	if e != nil || digest(after) != digest(before) {
		return nil, nil, changedController
	}
	for path, image := range images {
		if len(image) == 0 || after[path] == nil {
			return nil, nil, changedController
		}
		sessionMap(after[path])["sha256"] = pairedHash(image)
	}
	return object{"files": before, "after": after, "directories": dirs, "view": view}, images, nil
}

func pairedClosed(client string) error {
	if client == "cindy" {
		return cindyrecords.PairedClosed()
	}
	return orcarecords.PairedClosed()
}

func pairedAfter(plan object) error {
	selection, scope := sessionMap(plan["selection"]), sessionMap(plan["controller"])
	for _, entry := range sessionItems(scope, "directories") {
		dir := sessionMap(entry)
		id, e := pairedIdentity(str(dir["path"]), true)
		if e != nil || digest(id) != digest(dir["identity"]) {
			return changedController
		}
	}
	files, e := pairedFiles(str(selection["root"]))
	if e != nil || digest(files) != digest(scope["after"]) {
		return changedController
	}
	return nil
}

// The read gate holds all approved existing objects across remote dispatch.
// The commit gate also excludes new names and stages the exact after-images.
func withPairedFiles(plan object, tx *hostfs.FileTransaction, start func() error, check func() error) error {
	selection, scope := sessionMap(plan["selection"]), sessionMap(plan["controller"])
	root := str(selection["root"])
	fresh, images, e := pairedSnapshot(selection, sessionMap(plan["executor"]))
	if e != nil || digest(fresh) != digest(scope) {
		return changedController
	}
	release, e := hostfs.FenceDirectory(filepath.Dir(root))
	if e != nil {
		return e
	}
	defer release()
	dir, e := tx.OpenDirectory(root)
	if e != nil {
		return e
	}
	defer dir.Close()
	id, ok := hostfs.OpenIdentity(dir)
	dirs := sessionItems(scope, "directories")
	if !ok || len(dirs) != 2 || digest([]any{id.Device, json.Number(id.File)}) != digest(sessionMap(dirs[1])["identity"]) || hostfs.CheckStreams(dir, true) != nil {
		return changedController
	}
	if start != nil {
		if e = start(); e != nil {
			return e
		}
		if e = tx.FreezeNames(root); e != nil {
			return e
		}
	}
	if e = dir.Close(); e != nil {
		return e
	}
	held := map[string]*os.File{}
	files := sessionMap(scope["files"])
	for path, raw := range files {
		access := uint32(windows.GENERIC_READ)
		if start != nil && images[path] != nil {
			access |= windows.GENERIC_WRITE
		}
		f, e := tx.Open(path, access, windows.OPEN_EXISTING, nil)
		if e != nil {
			return e
		}
		defer f.Close()
		held[path] = f
		want := sessionMap(raw)
		id, ok := hostfs.OpenIdentity(f)
		data, e := io.ReadAll(io.LimitReader(f, (256<<20)+1))
		if e != nil || !ok || id.Links != 1 || digest([]any{id.Device, json.Number(id.File)}) != digest(want["identity"]) ||
			hostfs.CheckStreams(f, false) != nil || pairedHash(data) != want["sha256"] {
			return changedController
		}
	}
	entries, e := os.ReadDir(root)
	if e != nil || len(entries) != len(files) {
		return changedController
	}
	if e = pairedClosed(str(selection["client"])); e != nil {
		return e
	}
	if e = check(); e != nil {
		return e
	}
	if start == nil {
		return nil
	}
	if e = pairedClosed(str(selection["client"])); e != nil {
		return e
	}
	for path, data := range images {
		f := held[path]
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			return e
		}
		if _, e = f.Write(data); e != nil {
			return e
		}
		if e = f.Truncate(int64(len(data))); e != nil {
			return e
		}
		if e = f.Sync(); e != nil {
			return e
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			return e
		}
		actual, e := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
		if e != nil || pairedHash(actual) != pairedHash(data) {
			return changedController
		}
	}
	return nil
}
