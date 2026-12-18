package legacy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func opt(opts map[string][]string, key string) string {
	values := opts[key]
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// Run handles the public state and operation query entries after CLI parsing.
func Run(words []string, opts map[string][]string) (any, int) {
	if len(words) != 2 {
		return doc{"schema_version": "ratel.error.v1", "status": "invalid_arguments", "message": "missing recovery subcommand"}, 2
	}
	if words[0] == "operation" && has(words[1], "status", "verify") {
		return query(words[1], opts)
	}
	verb := words[1]
	if words[0] != "state" || !has(verb, "inventory", "cleanup") {
		return doc{"schema_version": "ratel.error.v1", "status": "invalid_arguments", "message": "unknown recovery command"}, 2
	}
	s, e := locate(opt(opts, "root"))
	var result doc
	if e == nil {
		e = s.locked(func(held bool) error {
			r, e := s.inventory(time.Now(), held)
			if e != nil {
				return e
			}
			if verb == "inventory" {
				result = r
				return nil
			}
			result, e = s.cleanup(r, opt(opts, "apply") == "true", opt(opts, "plan_sha256"), held)
			return e
		})
	}
	if e != nil {
		problem := doc{"schema_version": "lam.state-result.v1", "command": "state", "subcommand": verb, "phase": "blocked", "modified": nil, "error": e.Error(), "message": "Inspect state inventory and re-plan"}
		if result != nil && result["modified"] == true {
			problem["modified"] = true
			problem["completed"] = result["completed"]
			problem["removed_empty_directories"] = result["removed_empty_directories"]
		}
		return problem, 3
	}
	return result, 0
}
func (s store) inventory(now time.Time, held bool) (doc, error) {
	ops := []doc{}
	extras := []string{}
	empty := []string{}
	size := 0
	if held {
		entries, e := os.ReadDir(s.operations)
		if e != nil {
			return nil, e
		}
		for _, ent := range entries {
			if ent.Name() == ".mutation.lock" {
				continue
			}
			j, e := s.snapshot(ent.Name())
			row := doc{"operation_id": ent.Name(), "action": "retain"}
			if e == nil {
				size += j.bytes
				row, e = j.row(now)
			}
			if e != nil {
				row["trusted_terminal"] = false
				row["reason"] = "recovery_required"
				row["message"] = e.Error()
			}
			ops = append(ops, row)
		}
		names, e := os.ReadDir(s.control)
		if e != nil {
			return nil, e
		}
		for _, n := range names {
			name := n.Name()
			if has(name, "operations", "legacy-index.lock") {
				continue
			}
			extras = append(extras, name)
			if has(name, "legacy-index-backups", "desktop-state-backups") {
				dir := filepath.Join(s.control, name)
				if e = dirPath(dir); e != nil {
					return nil, e
				}
				items, e := os.ReadDir(dir)
				if e != nil {
					return nil, e
				}
				if len(items) == 0 {
					empty = append(empty, name)
				}
			}
		}
	}
	return doc{"schema_version": "lam.state-inventory.v1", "root": s.root, "control_directory": s.control,
		"coordination_lock": filepath.Join(s.operations, ".mutation.lock"), "historical_controls": []string{}, "operations": ops,
		"unmanaged_entries": extras, "empty_directories": empty, "operation_count": len(ops), "bytes": size}, nil
}
func (s store) cleanup(report doc, apply bool, approval string, held bool) (doc, error) {
	rows := report["operations"].([]doc)
	plan := doc{"schema_version": "lam.state-cleanup-plan.v1", "root": s.root, "source": ".local-agent-manager", "operations": rows,
		"unmanaged_entries": report["unmanaged_entries"], "empty_directories": report["empty_directories"]}
	h, e := digest(plan, "plan_sha256")
	if e != nil {
		return nil, e
	}
	plan["plan_sha256"] = h
	retain := []string{}
	for _, r := range rows {
		if r["action"] == "retain" {
			retain = append(retain, text(r["operation_id"]))
		}
	}
	result := doc{"schema_version": "lam.state-result.v1", "command": "state", "subcommand": "cleanup", "plan": plan, "plan_sha256": h,
		"modified": false, "phase": "planned", "removed_empty_directories": []string{}, "completed": []string{}, "retained": retain}
	if !apply {
		return result, nil
	}
	if approval != h {
		return nil, errors.New("State plan changed or approval is missing; inspect the current plan and use its hash")
	}
	for _, row := range rows {
		if row["action"] == "retain" {
			continue
		}
		j, e := s.snapshot(text(row["operation_id"]))
		if e != nil {
			return result, e
		}
		if !reflect.DeepEqual(j.files, row["files"]) {
			return result, errors.New("Journal changed after the approved snapshot")
		}
		if e = j.parse(); e != nil {
			return result, e
		}
		if j.locked {
			return result, errors.New("existing child apply.lock requires recovery")
		}
		// The review hash includes every file hash and byte count. A durable
		// receipt is verified before any detail is discarded.
		if e = j.finish(text(row["action"]), result); e != nil {
			return result, e
		}
		result["completed"] = append(result["completed"].([]string), j.id)
	}
	for _, name := range report["empty_directories"].([]string) {
		p := filepath.Join(s.control, name)
		if e = dirPath(p); e != nil {
			return result, e
		}
		if e = os.Remove(p); e != nil {
			return result, e
		}
		result["modified"] = true
		result["removed_empty_directories"] = append(result["removed_empty_directories"].([]string), name)
		if e = syncDir(s.control); e != nil {
			return result, e
		}
	}
	after, e := s.inventory(time.Now(), held)
	if e != nil {
		return result, e
	}
	result["after"] = after
	result["phase"] = "complete"
	return result, nil
}
func publish(path string, raw []byte) error {
	dir := filepath.Dir(path)
	info := hostfs.NewProbe().Inspect(dir, "journal parent", "dir").Info
	if info == nil {
		return errors.New("journal parent is unavailable")
	}
	id, ok := hostfs.Identity(dir, info)
	if !ok {
		return errors.New("journal parent identity is unavailable")
	}
	if _, e := hostfs.PublishNew(path, id, raw); e != nil {
		return e
	}
	return syncDir(dir)
}
func (j *journal) finish(action string, result doc) error {
	boundary, e := os.OpenRoot(j.dir)
	if e != nil {
		return e
	}
	defer boundary.Close()
	sameDir := func() error {
		a, e := boundary.Stat(".")
		if e != nil {
			return e
		}
		b, e := os.Lstat(j.dir)
		if e != nil {
			return e
		}
		if reparse(b) || !os.SameFile(a, b) {
			return errors.New("journal directory changed during cleanup")
		}
		return nil
	}
	if e = sameDir(); e != nil {
		return e
	}
	recPath := filepath.Join(j.dir, "receipt.json")
	if j.receipt == nil {
		rec, e := j.compactReceipt(time.Now())
		if e != nil {
			return e
		}
		b, e := canonical(rec)
		if e != nil {
			return e
		}
		if e = publish(recPath, append(b, '\n')); e != nil {
			return e
		}
		result["modified"] = true
		if e = syncDir(j.dir); e != nil {
			return e
		}
		got, e := readDoc(recPath)
		if e != nil {
			return e
		}
		if e = validateReceipt(got, j.id); e != nil {
			return e
		}
		if text(got["receipt_sha256"]) != text(rec["receipt_sha256"]) {
			return errors.New("published receipt differs from terminal evidence")
		}
		j.receipt = got
	}
	for _, name := range detailFiles {
		before, found := j.raw[name]
		if !found {
			continue
		}
		if e = sameDir(); e != nil {
			return e
		}
		b, e := readFile(filepath.Join(j.dir, name))
		if e != nil {
			return e
		}
		if hashBytes(b) != hashBytes(before) {
			return errors.New("journal detail differs from approved snapshot")
		}
		if e = boundary.Remove(name); e != nil {
			return e
		}
		result["modified"] = true
	}
	if e = syncDir(j.dir); e != nil {
		return e
	}
	if action != "expire" {
		return nil
	}
	expires, err := time.Parse(time.RFC3339Nano, text(j.receipt["receipt_expires_at"]))
	if err != nil || expires.After(time.Now()) {
		return errors.New("approved receipt expiry could not be verified")
	}
	files, e := fs.ReadDir(boundary.FS(), ".")
	if e != nil {
		return e
	}
	if len(files) != 1 || files[0].Name() != "receipt.json" {
		return errors.New("expired receipt directory contains unexpected files")
	}
	if e = sameDir(); e != nil {
		return e
	}
	got, e := readDoc(recPath)
	if e != nil {
		return e
	}
	if e = validateReceipt(got, j.id); e != nil {
		return e
	}
	if text(got["receipt_sha256"]) != text(j.receipt["receipt_sha256"]) {
		return errors.New("receipt differs from approved snapshot")
	}
	if e = boundary.Remove("receipt.json"); e != nil {
		return e
	}
	result["modified"] = true
	if e = syncDir(j.dir); e != nil {
		return e
	}
	if e = sameDir(); e != nil {
		return e
	}
	if e = boundary.Close(); e != nil {
		return e
	}
	if e = os.Remove(j.dir); e != nil {
		return e
	}
	return syncDir(filepath.Dir(j.dir))
}
