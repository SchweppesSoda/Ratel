package connection

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const importSchema = "larj.claude-session-import.v1"
const rpcArchive = "resources/server.asar"
const paseoArchive = "resources/app.asar"
const paseoRunner = "resources/app.asar.unpacked/dist/daemon/node-entrypoint-runner.js"

var recordID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,255}$`)
var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var providerID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var serverID = regexp.MustCompile(`^srv_[A-Za-z0-9_-]{1,128}$`)
var listen = regexp.MustCompile(`(?i)^(?:(?:127\.0\.0\.1|\[::1\]):([1-9][0-9]{0,4})|(?:pipe://)?\\\\\.\\pipe\\(?:LOCAL\\)?[A-Za-z0-9_.-]{1,180})$`)

func str(v any) string { s, _ := v.(string); return s }
func obj(v any) doc    { d, _ := v.(doc); return d }
func intValue(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, e := n.Int64()
	return i, e == nil
}
func textVersion(s string) bool {
	return len(s) > 0 && len(s) <= 128 && strings.IndexFunc(s, func(r rune) bool { return r <= 32 || r >= 127 }) < 0
}
func equalJSON(a, b any) bool {
	v, e := legacy.CanonicalJSON(a)
	if e != nil {
		return false
	}
	w, e := legacy.CanonicalJSON(b)
	return e == nil && bytes.Equal(v, w)
}
func importHash(plan doc) (string, error) {
	d := doc{}
	for k, v := range plan {
		if k != "plan_sha256" {
			d[k] = v
		}
	}
	raw, e := legacy.CanonicalJSON(d)
	if e != nil {
		return "", e
	}
	// Session-import v1 signs the ASCII spelling, distinct from operation v1.
	var b strings.Builder
	for _, r := range string(raw) {
		if r < 127 {
			b.WriteRune(r)
		} else if r <= 0xffff {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&b, "\\u%04x\\u%04x", hi, lo)
		}
	}
	return hash([]byte(b.String())), nil
}
func dirID(path string) ([]any, error) {
	if hostfs.Local(path) == "" {
		return nil, code("import_path_invalid")
	}
	v, e := observe(path, "import_local_path", "dir")
	if e != nil {
		return nil, code("import_local_path_unverified")
	}
	return v.identity(), nil
}
func sameDir(path, expected string) bool {
	if hostfs.Local(path) == "" || hostfs.Local(expected) == "" {
		return false
	}
	a, b := filepath.Clean(path), filepath.Clean(expected)
	if a != b && !(runtime.GOOS == "windows" && strings.EqualFold(a, b)) {
		return false
	}
	one, e := dirID(a)
	if e != nil {
		return false
	}
	two, e := dirID(b)
	return e == nil && equalJSON(one, two)
}
func frozen(root, relative string, limit int64, body bool) (doc, []byte, error) {
	if hostfs.Local(root) == "" || !filepath.IsLocal(filepath.FromSlash(relative)) {
		return nil, nil, code("import_path_invalid")
	}
	path := filepath.Join(root, filepath.FromSlash(relative))
	v, e := observe(path, "import_local_path", "file")
	if e != nil || v.id.Links != 1 {
		return nil, nil, code("import_local_path_unverified")
	}
	h := sha256.New()
	var b bytes.Buffer
	var w io.Writer = h
	if body {
		w = io.MultiWriter(h, &b)
	}
	if e = hostfs.CopyVerified(path, v.info, limit, w); e != nil {
		return nil, nil, e
	}
	proof := v.evidence()
	proof["path"] = relative
	proof["mode"] = modeBits(v.info)
	proof["sha256"] = fmt.Sprintf("%x", h.Sum(nil))
	return proof, b.Bytes(), nil
}
func executable(path string) (doc, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".cmd" || ext == ".bat" || ext == ".ps1" || runtime.GOOS == "windows" && ext != ".exe" {
		return nil, code("import_executable_required")
	}
	p, _, e := frozen(filepath.Dir(path), filepath.Base(path), 512<<20, false)
	return p, e
}
func importObject(root, rel string) (doc, doc, error) {
	p, raw, e := frozen(root, rel, 1<<20, true)
	if e != nil {
		return nil, nil, e
	}
	v, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, nil, e
	}
	if d := obj(v); d != nil {
		return p, d, nil
	}
	return nil, nil, code("import_json_object_required")
}
func readID(root, rel string, pattern *regexp.Regexp) (string, error) {
	_, b, e := frozen(root, rel, 256, true)
	if e != nil {
		return "", e
	}
	id := strings.TrimSpace(string(b))
	if !pattern.MatchString(id) {
		return "", code("import_profile_identity_unverified")
	}
	return id, nil
}
func providerEvidence(target, profile, name string) (doc, doc, error) {
	path := "config.json"
	if target == "t3code" {
		path = "userdata/settings.json"
	}
	p, s, e := importObject(profile, path)
	if e != nil {
		return nil, nil, e
	}
	var binary, home string
	if target == "paseo" {
		i := obj(obj(obj(s["agents"])["providers"])[name])
		args, _ := i["command"].([]any)
		env := obj(i["env"])
		matches := 0
		for k, v := range env {
			if strings.EqualFold(k, "CLAUDE_CONFIG_DIR") {
				home = str(v)
				matches++
			}
		}
		if s["version"] != json.Number("1") || i["extends"] != "claude" || i["enabled"] == false || len(args) != 1 || matches != 1 {
			return nil, nil, code("paseo_import_claude_provider_unverified")
		}
		binary = str(args[0])
	} else {
		i := obj(obj(s["providerInstances"])["claudeAgent"])
		conf := obj(i["config"])
		if i["driver"] != "claudeAgent" || i["enabled"] == false || conf["enabled"] == false {
			return nil, nil, code("t3code_import_claude_provider_unverified")
		}
		binary, home = str(conf["binaryPath"]), str(conf["homePath"])
	}
	if hostfs.Local(binary) == "" || hostfs.Local(home) == "" {
		return nil, nil, code("import_path_invalid")
	}
	ex, e := executable(binary)
	if e != nil {
		return nil, nil, e
	}
	id, e := dirID(home)
	if e != nil {
		return nil, nil, e
	}
	return p, doc{"executable": binary, "identity": ex, "config_root": home, "config_root_identity": id}, nil
}
func locator(target, profile, id string) (doc, error) {
	if target == "t3code" {
		return t3Locator(profile)
	}
	_, d, e := importObject(profile, "paseo.pid")
	if e != nil {
		return nil, e
	}
	pid, ok := intValue(d["pid"])
	_, startOK := d["startedAt"].(string)
	m := listen.FindStringSubmatch(str(d["listen"]))
	if d["serverId"] != id || !ok || pid < 1 || !startOK || m == nil {
		return nil, code("paseo_import_local_daemon_unverified")
	}
	if m[1] != "" {
		port, _ := strconv.Atoi(m[1])
		if port > 65535 {
			return nil, code("paseo_import_local_daemon_unverified")
		}
	}
	return doc{"pid": d["pid"], "serverId": id, "startedAt": d["startedAt"], "listen": d["listen"]}, nil
}
func transcript(path, root, id, cwd string) (doc, error) {
	rel, e := filepath.Rel(root, path)
	if e != nil || !filepath.IsLocal(rel) {
		return nil, code("paseo_import_native_transcript_outside_claude_home")
	}
	canonical, e := filepath.EvalSymlinks(cwd)
	if e != nil {
		return nil, e
	}
	var folder strings.Builder
	for _, c := range canonical {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			folder.WriteRune(c)
		} else {
			folder.WriteByte('-')
			if c > 0xffff {
				folder.WriteByte('-')
			}
		}
	}
	if folder.Len() > 200 || rel != filepath.Join("projects", folder.String(), id+".jsonl") {
		return nil, code("paseo_import_native_transcript_path_unverified")
	}
	p, raw, e := frozen(root, filepath.ToSlash(rel), 64<<20, true)
	if e != nil {
		return nil, e
	}
	match := false
	for len(raw) > 0 {
		line, rest, found := bytes.Cut(raw, []byte("\n"))
		raw = rest
		if len(line) > 4<<20 || found && len(line) == 4<<20 {
			return nil, code("paseo_import_native_transcript_line_budget_exceeded")
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		v, e := hostfs.DecodeJSON(line)
		d := obj(v)
		if e != nil || d == nil {
			return nil, code("paseo_import_native_transcript_unverified")
		}
		s, given := d["sessionId"]
		if !given {
			s = d["session_id"]
		}
		w := d["cwd"]
		if s != nil && s != id || w != nil && !sameDir(str(w), cwd) {
			return nil, code("paseo_import_native_transcript_identity_conflict")
		}
		if (d["type"] == "user" || d["type"] == "assistant") && obj(d["message"]) != nil && s == id && w != nil {
			match = true
		}
	}
	if !match {
		return nil, code("paseo_import_native_transcript_unverified")
	}
	return doc{"path": path, "identity": p}, nil
}
func buildImport(target, exe, profile, cwd, id, native, provider string) (doc, error) {
	for _, path := range []string{exe, profile, cwd} {
		if hostfs.Local(path) == "" {
			return nil, code("import_path_invalid")
		}
	}
	pid, e := dirID(profile)
	if e != nil {
		return nil, e
	}
	wid, e := dirID(cwd)
	if e != nil {
		return nil, e
	}
	b, e := executable(exe)
	if e != nil {
		return nil, e
	}
	files := []doc{b}
	plan := doc{"schema_version": importSchema, "status": "ready", "target": target, "executable": exe, "profile": profile, "profile_identity": pid, "cwd": cwd, "cwd_identity": wid}
	parts := []string{}
	var owner string
	if target == "paseo" {
		if !uuid.MatchString(id) || !providerID.MatchString(provider) {
			return nil, code("paseo_import_target_invalid")
		}
		owner, e = readID(profile, "server-id", serverID)
		bundled := filepath.Base(exe) == "Paseo.exe"
		if bundled {
			parts = []string{paseoArchive, paseoRunner}
		}
		plan["bundled"], plan["provider"], plan["native_id"], plan["scope"] = bundled, provider, id, "exact_claude_session"
	} else {
		if !recordID.MatchString(id) {
			return nil, code("t3code_import_project_id_invalid")
		}
		if filepath.Base(exe) != "T3 Code (Nightly).exe" {
			return nil, code("t3code_import_bundled_executable_required")
		}
		owner, e = readID(profile, "userdata/environment-id", recordID)
		parts = []string{rpcArchive}
		plan["project_id"], plan["scope"], plan["may_include_other_engines"] = id, "all_eligible_recent_project_sessions", true
	}
	if e != nil {
		return nil, e
	}
	for _, part := range parts {
		p, _, e := frozen(filepath.Dir(exe), part, 512<<20, false)
		if e != nil {
			return nil, e
		}
		files = append(files, p)
	}
	settings, claude, e := providerEvidence(target, profile, provider)
	if e != nil {
		return nil, e
	}
	plan["settings"], plan["claude"], plan["runtime"], plan["profile_id"] = settings, claude, files, owner
	endpoint, e := locator(target, profile, owner)
	if e != nil {
		return nil, e
	}
	plan["locator"] = endpoint
	if target == "paseo" {
		source, e := transcript(native, str(claude["config_root"]), id, cwd)
		if e != nil {
			return nil, e
		}
		plan["native_transcript"] = source
		raw, e := product(plan, append(paseoArgs(plan), "--version"), nil, 20)
		if e != nil {
			return nil, e
		}
		version := strings.TrimSpace(string(raw))
		if !textVersion(version) {
			return nil, code("paseo_import_version_unverified")
		}
		plan["version"] = version
	} else {
		if _, e := t3Mappings(profile, id, cwd); e != nil {
			return nil, e
		}
		plan["version"] = endpoint["serverVersion"]
	}
	digest, e := importHash(plan)
	if e != nil {
		return nil, e
	}
	plan["plan_sha256"] = digest
	return plan, nil
}
