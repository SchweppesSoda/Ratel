package t3binding

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type provenance struct {
	thread, engine, instance, native string
	paths                            []string
}

var digits = regexp.MustCompile("^[0-9]+$")

func exact(m object, names ...string) bool {
	if len(m) != len(names) {
		return false
	}
	for _, name := range names {
		if !has(m, name) {
			return false
		}
	}
	return true
}
func jsonObject(raw any) (object, bool) {
	s, ok := raw.(string)
	if !ok {
		return nil, false
	}
	v, e := hostfs.DecodeJSON([]byte(s))
	m, ok := v.(map[string]any)
	return m, e == nil && ok
}
func statistic(v any, allowString bool) bool {
	if s, ok := v.(string); ok {
		return allowString && digits.MatchString(s)
	}
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	f, e := n.Float64()
	return e == nil && !math.IsInf(f, 0) && !math.IsNaN(f) && f >= 0
}
func invalidImport() error { return block("t3code_legacy_restore_closure_unqualified") }
func (s *selection) readImports(r reader) error {
	return r.rows("SELECT thread_id,provider_name,provider_instance_id,resume_cursor_json,runtime_payload_json FROM provider_session_runtime", func(row object) error {
		driver := str(row["provider_name"])
		p := provenance{thread: str(row["thread_id"]), engine: engine(driver), instance: str(row["provider_instance_id"])}
		if !valid(p.thread) || !valid(p.instance) {
			return block("t3code_metadata_identity_invalid")
		}
		cursor, a := jsonObject(row["resume_cursor_json"])
		payload, b := jsonObject(row["runtime_payload_json"])
		if !a || !b || !exact(payload, "cwd", "importedTranscripts") || clean(str(payload["cwd"])) == "" {
			return invalidImport()
		}
		switch p.engine {
		case "codex":
			if !exact(cursor, "threadId") {
				return invalidImport()
			}
			p.native = str(cursor["threadId"])
		case "claude":
			if !exact(cursor, "threadId", "resume") || str(cursor["threadId"]) != p.thread {
				return invalidImport()
			}
			p.native = str(cursor["resume"])
		default:
			return invalidImport()
		}
		if !valid(p.native) {
			return block("t3code_metadata_identity_invalid")
		}
		entries, ok := payload["importedTranscripts"].([]any)
		if !ok || len(entries) == 0 || len(entries) > maxRows {
			return invalidImport()
		}
		for _, x := range entries {
			d, ok := x.(map[string]any)
			if !ok || !exact(d, "birthtimeMs", "device", "filePath", "inode", "mtimeMs", "provider", "providerInstanceId", "providerSessionId", "size") || str(d["provider"]) != driver || str(d["providerInstanceId"]) != p.instance || str(d["providerSessionId"]) != p.native {
				return invalidImport()
			}
			for _, k := range []string{"birthtimeMs", "device", "inode", "mtimeMs", "size"} {
				if !statistic(d[k], k == "device" || k == "inode") {
					return invalidImport()
				}
			}
			path := clean(str(d["filePath"]))
			if path == "" {
				return block("t3code_local_root_unproven")
			}
			p.paths = append(p.paths, path)
		}
		if prior := s.imports[p.thread]; prior != nil && !reflect.DeepEqual(prior, &p) {
			if prior.native == p.native && prior.engine == p.engine {
				return block("legacy_restore_closure_unqualified")
			}
			return blockList{{"blocker_code": "import_provider_binding_unproven", "thread_id": p.thread}}
		}
		s.imports[p.thread] = &p
		if s.data[p.thread] == nil {
			return unverified
		}
		return nil
	})
}

func (p provenance) root() (string, bool, error) {
	var root string
	present := false
	bad := problem("import_transcript_root_unproven")
	for _, file := range p.paths {
		name := filepath.Base(file)
		ext := filepath.Ext(name)
		if !strings.EqualFold(ext, ".jsonl") {
			return "", false, bad
		}
		stem := strings.TrimSuffix(name, ext)
		directory := filepath.Dir(file)
		candidate := ""
		if p.engine == "claude" {
			projects := filepath.Dir(directory)
			if stem != p.native || filepath.Base(projects) != "projects" {
				return "", false, bad
			}
			candidate = filepath.Dir(projects)
		} else {
			if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(stem, "-"+p.native) {
				return "", false, bad
			}
			for at := directory; at != filepath.Dir(at); at = filepath.Dir(at) {
				if filepath.Base(at) == "sessions" || filepath.Base(at) == "archived_sessions" {
					if candidate != "" {
						return "", false, bad
					}
					candidate = filepath.Dir(at)
				}
			}
		}
		current, e := ordinary(candidate)
		if e != nil {
			return "", false, bad
		}
		if root != "" && !sameLocation(current, root) {
			return "", false, bad
		}
		root, e = legacy.PhysicalPath(current)
		if e != nil || !sameLocation(root, current) {
			return "", false, bad
		}
		info, e := observe(file, "file")
		if e == nil {
			if _, e = proof(file, info); e != nil {
				return "", false, bad
			}
			present = true
		} else if !errors.Is(e, os.ErrNotExist) {
			return "", false, bad
		}
	}
	return root, present, nil
}
