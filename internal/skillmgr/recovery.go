package skillmgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func same(a, b any) bool {
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && bytes.Equal(x, y)
}
func ordinary(path string) error {
	if e := plainAncestors(filepath.Dir(path)); e != nil {
		return e
	}
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("refusing non-regular state file: %s", path)
	}
	return nil
}
func atomic(path string, d document) error {
	if e := ordinary(path); e != nil {
		return e
	}
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".ratel-*.tmp")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if e = enc.Encode(d); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return replaceFile(tmp, path)
}
func resourceLockDirectory() string {
	home, _ := os.UserHomeDir()
	dir := os.Getenv("LOCAL_AGENT_MANAGER_LOCK_DIR")
	if dir == "" {
		base := first(os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state"))
		if runtime.GOOS == "windows" {
			base = first(os.Getenv("LOCALAPPDATA"), filepath.Join(home, "AppData", "Local"))
		}
		dir = filepath.Join(base, "ratel", "locks")
	}
	return dir
}
func locks(paths []string) (func(), error) {
	dir := resourceLockDirectory()
	if e := plainAncestors(dir); e != nil {
		return nil, e
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	names := map[string]bool{}
	for _, p := range paths {
		if e := plainAncestors(filepath.Dir(p)); e != nil {
			return nil, e
		}
		loc := p
		if physical, e := resolve(p); e == nil {
			loc = physical
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		if runtime.GOOS == "windows" {
			loc = strings.ToLower(filepath.Clean(loc))
			p = strings.ToLower(filepath.Clean(p))
		}
		names[loc] = true
		names[p] = true
	}
	files := []*os.File{}
	release := func() {
		for i := len(files) - 1; i >= 0; i-- {
			files[i].Close()
		}
	}
	for _, loc := range keys(names) {
		p := filepath.Join(dir, hashBytes([]byte(loc))+".lock")
		if e := ordinary(p); e != nil {
			release()
			return nil, e
		}
		f, e := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0600)
		if e != nil {
			release()
			return nil, e
		}
		files = append(files, f)
		if e = lockFile(f); e != nil {
			release()
			return nil, fmt.Errorf("Another source is modifying a shared Skill resource: %w", e)
		}
		st, e := f.Stat()
		if e != nil {
			release()
			return nil, e
		}
		if st.Size() == 0 {
			if _, e = f.WriteAt([]byte{0}, 0); e != nil {
				release()
				return nil, e
			}
		}
	}
	return release, nil
}
func ownedRelease(path, token string) error {
	if e := ordinary(path); e != nil {
		return e
	}
	d, e := readJSON(path)
	if e != nil {
		return e
	}
	if d["token"] != token {
		return errors.New("Another transaction owns the source lock")
	}
	return os.Remove(path)
}

// Only recognize operations emitted by the historical deployment writer.
// Recovery compares checkpoints and reconciles state. It never replays a step.
func recoveryAction(kind string) bool {
	switch kind {
	case "CREATE_TARGET_ROOT", "CREATE_LINK", "VERIFY_CONSUMER", "UNMOUNT_SKILL",
		"GLOBAL_DELETE_CONSUMER", "GLOBAL_DELETE_REPO_SKILL", manifestCreate, manifestUpdate,
		"MOVE_FILE_TO_BACKUP", "MOVE_REAL_DIR_TO_BACKUP", "IMPORT_LOCAL_SKILL",
		"REPLACE_WRONG_LINK", "REPLACE_TARGET_ROOT_LINK", "LEGACY_CLEANUP":
		return true
	}
	return false
}

var txnPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func recovery(s *source, o options) (any, int) {
	tid := o.last("transaction")
	if !txnPattern.MatchString(tid) {
		return errDoc(2, errors.New("Expected a 32-character transaction ID"))
	}
	path := filepath.Join(s.state, "transactions", tid+".json")
	lock := filepath.Join(s.state, "apply.lock")
	read := func() (document, error) {
		if e := ordinary(path); e != nil {
			return nil, e
		}
		d, e := readJSON(path)
		if e != nil {
			return nil, e
		}
		if d["id"] != tid || d["repoId"] != hashBytes([]byte(norm(s.root))) || object(d["projectMigration"]) == nil {
			return nil, errors.New("This journal does not contain checkpoints for this project migration")
		}
		pm := object(d["projectMigration"])
		if !txnPattern.MatchString(textValue(pm["lockToken"])) || object(pm["steps"]) == nil || object(pm["manifest"]) == nil || object(d["originalManifest"]) == nil {
			return nil, errors.New("Incomplete project migration evidence")
		}
		return d, nil
	}
	journal, e := read()
	if e != nil {
		return errDoc(2, e)
	}
	if o.enabled("yes") {
		if o.last("plan_id") == "" {
			return errDoc(3, errors.New("Recovery requires --plan-id from the reviewed recovery preview"))
		}
		resources := listStrings(object(journal["projectMigration"])["resources"])
		if len(resources) == 0 {
			return errDoc(3, errors.New("missing frozen resource locks"))
		}
		release, e := locks(append(slices.Clone(resources), lock))
		if e != nil {
			return errDoc(3, e)
		}
		defer release()
		journal, e = read()
		if e != nil {
			return errDoc(3, e)
		}
		if !slices.Equal(resources, listStrings(object(journal["projectMigration"])["resources"])) {
			return errDoc(3, errors.New("Recovery lock scope changed"))
		}
	}
	current, e := s.manifest()
	if e != nil {
		return errDoc(3, e)
	}
	pm := object(journal["projectMigration"])
	blocks := []string{}
	reports := []document{}
	status := textValue(journal["status"])
	if frozen, seen := pm["runtimeBindings"]; seen && status != "committed" && status != "reconciled" {
		rows, ok := frozen.([]any)
		if !ok || len(rows) == 0 {
			return errDoc(3, errors.New("Incomplete frozen runtime binding evidence"))
		}
		bindings := []document{}
		for _, row := range rows {
			bindings = append(bindings, object(row))
		}
		if e := s.checkFrozenBindings(bindings); e != nil {
			blocks = append(blocks, e.Error())
		}
	}
	if !slices.Contains([]string{"running", "committing", "committed", "reconciled"}, status) {
		blocks = append(blocks, "The journal needs manual review")
	}
	if !same(current, journal["originalManifest"]) && !same(current, pm["manifest"]) {
		blocks = append(blocks, "The deployment manifest has changed")
	}
	steps := object(pm["steps"])
	for _, id := range keys(steps) {
		st := object(steps[id])
		p := textValue(st["path"])
		if !filepath.IsAbs(p) || !recoveryAction(textValue(st["action"])) {
			return errDoc(3, fmt.Errorf("unsupported recovery step %s", id))
		}
		seen, er := retainedStepIdentity(st)
		expected := st["before"]
		if st["state"] == "confirmed" {
			expected = st["after"]
		}
		result := "unknown"
		if er == nil && same(seen, expected) {
			switch st["state"] {
			case "confirmed":
				result = "completed"
			case "pending":
				result = "not_started"
			}
		}
		if result == "unknown" {
			blocks = append(blocks, "Review "+p)
		}
		reports = append(reports, document{"id": id, "action": st["action"], "path": p, "result": result, "observed": seen})
	}
	if e = ordinary(lock); e != nil {
		return errDoc(3, e)
	}
	var lockDoc any
	l, e := readJSON(lock)
	if e == nil {
		lockDoc = l
		if l["token"] != pm["lockToken"] {
			blocks = append(blocks, "Another transaction owns the source lock")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return errDoc(3, e)
	}
	raw, e := asciiJSON([]any{journal, reports, current, lockDoc})
	if e != nil {
		return errDoc(3, e)
	}
	// Python's historical preview uses json.dumps(sort_keys=True) with spaces.
	planID := hashBytes(spacedJSON(raw))
	if len(blocks) > 0 {
		status = "unknown"
	}
	receipt := document{"transactionId": tid, "status": status, "steps": reports, "blockers": blocks, "planId": planID}
	if !o.enabled("yes") {
		if len(blocks) > 0 {
			return receipt, 4
		}
		return receipt, 0
	}
	if o.last("plan_id") != planID || len(blocks) > 0 {
		return errDoc(3, errors.New("Recovery observations changed or are incomplete; review the journal"))
	}
	if status != "reconciled" && status != "committed" {
		recovered := object(pm["manifest"])
		if recovered["repoId"] != journal["repoId"] || norm(textValue(recovered["repoRoot"])) != norm(s.root) || object(recovered["consumers"]) == nil || object(recovered["backups"]) == nil {
			return errDoc(3, errors.New("Recovery manifest ownership changed"))
		}
		if e = atomic(filepath.Join(s.state, "manifest.json"), recovered); e != nil {
			return errDoc(4, e)
		}
		journal["status"] = "reconciled"
		if e = atomic(path, journal); e != nil {
			return errDoc(4, e)
		}
	}
	if lockDoc != nil {
		if e = ownedRelease(lock, textValue(pm["lockToken"])); e != nil {
			return errDoc(4, e)
		}
	}
	receipt["status"] = journal["status"]
	receipt["next"] = "Review unresolved entries and ownership before handing the target to Skillshare"
	return receipt, 0
}
