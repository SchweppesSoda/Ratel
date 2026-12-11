// Package records inventories standalone provider files without dispatching a
// provider process or changing a session. Native roots remain independent.
package records

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type doc = map[string]any
type options = map[string][]string

func arg(o options, k string) string {
	v := o[k]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}
func stringAt(d doc, k string) string { s, _ := d[k].(string); return s }
func objectValues(v any) []doc {
	if a, ok := v.([]doc); ok {
		return a
	}
	x, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]doc, 0, len(x))
	for _, item := range x {
		m, ok := item.(doc)
		if !ok {
			return nil
		}
		out = append(out, m)
	}
	return out
}
func stringValues(v any) []string {
	if a, ok := v.([]string); ok {
		return a
	}
	x, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(x))
	for _, item := range x {
		s, ok := item.(string)
		if !ok || s == "" {
			return nil
		}
		out = append(out, s)
	}
	return out
}
func norm(path string) string {
	return legacy.PathSpelling(filepath.Clean(path))
}
func pathFor(raw, home string) (string, error) {
	if raw == "~" {
		raw = home
	} else if strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~\\") {
		raw = filepath.Join(home, raw[2:])
	}
	for _, part := range strings.Split(filepath.ToSlash(raw), "/") {
		if part == ".." {
			return "", errors.New("provider path contains an unqualified parent component")
		}
	}
	if filepath.IsAbs(raw) && hostfs.Local(raw) == "" {
		return "", errors.New("nonlocal or opaque provider path")
	}
	path, e := filepath.Abs(raw)
	if e != nil {
		return "", e
	}
	if hostfs.Local(path) == "" {
		return "", errors.New("nonlocal or opaque provider path")
	}
	return path, nil
}
func hashJSON(v any) string { return hashEncoding(v, false) }
func hashEncoding(v any, spaced bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	raw := bytes.TrimSuffix(b.Bytes(), []byte{'\n'})
	// encoding/json emits literal UTF-8 except for U+2028 and U+2029.
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			if i+6 <= len(raw) && (string(raw[i:i+6]) == "\\u2028" || string(raw[i:i+6]) == "\\u2029") {
				if raw[i+5] == '8' {
					out = append(out, "\u2028"...)
				} else {
					out = append(out, "\u2029"...)
				}
				i += 5
				continue
			}
			out = append(out, raw[i], raw[i+1])
			i++
			continue
		}
		out = append(out, raw[i])
	}
	if spaced {
		quoted, escaped := false, false
		padded := make([]byte, 0, len(out))
		for _, c := range out {
			padded = append(padded, c)
			if escaped {
				escaped = false
				continue
			}
			if quoted && c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				quoted = !quoted
				continue
			}
			if !quoted && (c == ',' || c == ':') {
				padded = append(padded, ' ')
			}
		}
		out = padded
	}
	h := sha256.Sum256(out)
	return hex.EncodeToString(h[:])
}
func observe(path, kind string) (os.FileInfo, bool, error) {
	check := hostfs.NewProbe().Inspect(path, "records", kind)
	if check.Status == "missing" {
		return nil, false, nil
	}
	if check.Status != "present" {
		return nil, false, fmt.Errorf("cannot inspect %s (%s)", path, check.Status)
	}
	return check.Info, true, nil
}
func children(path string) ([]string, error) {
	probe := hostfs.NewProbe()
	names := probe.Children(path, "records", 65536)
	if len(probe.Issues) > 0 {
		return nil, fmt.Errorf("directory inventory is incomplete: %s", path)
	}
	sort.SliceStable(names, func(i, j int) bool { return norm(names[i]) < norm(names[j]) })
	return names, nil
}

// A streamed read verifies the file handle and its namespace before returning
// any metadata. Selectors never introduce additional content reads.
func stream(path string, consume func(io.Reader) error) (os.FileInfo, hostfs.IdentityInfo, string, error) {
	var id hostfs.IdentityInfo
	before, exists, e := observe(path, "file")
	if e != nil {
		return nil, id, "", e
	}
	if !exists {
		return nil, id, "", os.ErrNotExist
	}
	id, ok := hostfs.Identity(path, before)
	if !ok {
		return nil, id, "", errors.New("provider file identity unavailable")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, id, "", e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(before, opened) {
		return nil, id, "", errors.New("file changed before inventory")
	}
	digest := sha256.New()
	r := io.TeeReader(f, digest)
	if consume != nil {
		e = consume(r)
	} else {
		_, e = io.Copy(io.Discard, r)
	}
	if e != nil {
		return nil, id, "", e
	}
	after, exists, e := observe(path, "file")
	if e != nil || !exists || !os.SameFile(after, before) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, id, "", errors.New("file changed during inventory")
	}
	end, ok := hostfs.Identity(path, after)
	if !ok || id != end {
		return nil, id, "", errors.New("file alias changed during inventory")
	}
	return before, id, hex.EncodeToString(digest.Sum(nil)), nil
}
func jsonLines(r io.Reader, callback func(doc, int) error) error {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 8192), 16*1024*1024+1)
	line := 0
	for s.Scan() {
		line++
		raw := bytes.TrimSpace(s.Bytes())
		if len(raw) == 0 {
			continue
		}
		if !utf8.Valid(raw) {
			return fmt.Errorf("invalid UTF-8 at line %d", line)
		}
		d, err := hostfs.DecodeJSON(raw)
		if err != nil {
			return fmt.Errorf("invalid JSON at line %d", line)
		}
		m, ok := d.(map[string]any)
		if !ok {
			return fmt.Errorf("entry at line %d is not an object", line)
		}
		if e := callback(m, line); e != nil {
			return e
		}
	}
	return s.Err()
}
func cindyEvidence(o options, home string) (string, error) {
	return cindyEvidenceExcept(o, home, "")
}

func cindyEvidenceExcept(o options, home, participating string) (string, error) {
	if path := arg(o, "cindy_db"); path != "" {
		return path, errors.New("an explicit Cindy database requires its reference adapter")
	}
	appdata := arg(o, "appdata")
	if appdata == "" {
		appdata = os.Getenv("APPDATA")
	}
	if appdata == "" {
		appdata = filepath.Join(home, "AppData", "Roaming")
	}
	var profiles []string
	if root := arg(o, "cindy_root"); root != "" {
		profiles = []string{root}
	} else {
		for _, brand := range []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"} {
			profiles = append(profiles, filepath.Join(appdata, brand))
		}
	}
	for _, p := range profiles {
		abs, e := pathFor(p, home)
		if e != nil {
			return p, e
		}
		_, exists, e := observe(abs, "dir")
		if e != nil {
			return p, e
		}
		if exists && (participating == "" || norm(abs) != norm(participating)) {
			return p, errors.New("Cindy references require an independent profile and database binding")
		}
	}
	return "", nil
}
func selectRows(rows []doc, o options) []doc {
	result := []doc{}
	for _, r := range rows {
		if ids := o["record_id"]; len(ids) > 0 {
			found := false
			for _, id := range ids {
				if strings.HasPrefix(strings.ToLower(stringAt(r, "session_id")), strings.ToLower(id)) {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		if projects := o["project"]; len(projects) > 0 {
			found := false
			for _, p := range projects {
				if strings.Contains(strings.ToLower(stringAt(r, "cwd")), strings.ToLower(p)) {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		// The legacy per-engine row does not carry an engine field. The
		// client-scoped records projection has separate filter semantics.
		if len(o["engine"]) > 0 {
			continue
		}
		result = append(result, r)
	}
	return result
}
func Run(words []string, o options) (any, int) {
	names := o["platform"]
	client := arg(o, "client")
	if client != "" {
		names = []string{client}
	}
	if len(names) != 1 || (names[0] != "pi" && names[0] != "claude") {
		return doc{"command": "records", "goal_status": "blocked", "goal_satisfied": false, "error": "provider-specific record inventory is unavailable"}, 1
	}
	engine := names[0]
	if len(words) == 1 && words[0] == "delete" {
		return directDelete(engine, o)
	}
	if len(words) != 1 || words[0] != "records" {
		return doc{"error": "native operation entry is unavailable"}, 1
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return doc{"command": "records", "goal_status": "blocked", "error": "home directory is unavailable"}, 1
	}
	if client == "" && len(o["thread_id"]) > 0 {
		return doc{"command": "records", "error": "native_session_thread_selector_unsupported", "goal_status": "blocked"}, 1
	}
	var rows, fail []doc
	if engine == "pi" {
		rows, fail = piCatalog(o, home)
	} else {
		rows, fail = claudeCatalog(o, home)
	}
	if client != "" {
		if guardErr := providerGuard(o, home); guardErr != nil && len(fail) == 0 {
			fail = append(fail, doc{"source": "native-reference-protection", "message": guardErr.Error(), "blocks_delete": true})
			for _, r := range rows {
				blockers, _ := r["blockers"].([]string)
				r["blockers"] = append(blockers, guardErr.Error())
				r["deletable"] = false
			}
		}
		return clientRecords(client, rows, fail, o)
	}
	rows = selectRows(rows, o)
	for _, row := range rows {
		if arg(o, "json") != "true" {
			if engine == "pi" {
				row["path"] = row["_file"]
			} else {
				row["config_dir"] = row["_root"]
			}
		}
		delete(row, "_file")
		delete(row, "_files")
		delete(row, "_root")
	}
	payload := doc{"schema_version": 1, "command": "records", "records": []any{}, "count": 0, "unmapped_frontend_sessions": []any{}, "errors": []any{}, "total_count": len(rows),
		engine + "_sessions": rows, engine + "_failures": fail, engine + "_count": len(rows)}
	if engine == "pi" {
		payload["pi_frontend_only_references"] = []any{}
	}
	if len(fail) > 0 {
		return payload, 1
	}
	return payload, 0
}
