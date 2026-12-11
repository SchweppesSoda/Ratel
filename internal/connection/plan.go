package connection

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const planSchema = "larj.claude-connection-plan.v1"
const lockName = ".larj-claude-connection.lock"

var providerPattern = regexp.MustCompile(`^claude-[a-z0-9]+(-[a-z0-9]+)*$`)

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type input struct{ target, provider, config, binary, home string }

func normalize(i input) (input, error) {
	switch i.target {
	case "paseo":
		if len(i.provider) > 64 || !providerPattern.MatchString(i.provider) {
			return i, code("invalid_provider")
		}
	case "t3code":
		if i.provider != "claude-cindy" && i.provider != "claudeAgent" {
			return i, code("invalid_provider")
		}
		i.provider = "claudeAgent"
	default:
		return i, code("unknown_target")
	}
	i.config, i.binary, i.home = hostfs.Local(i.config), hostfs.Local(i.binary), hostfs.Local(i.home)
	if i.config == "" || i.binary == "" || i.home == "" {
		return i, code("invalid_path")
	}
	if i.target == "paseo" && filepath.Base(i.config) != "config.json" || i.target == "t3code" && (filepath.Base(i.config) != "settings.json" || filepath.Base(filepath.Dir(i.config)) != "userdata") {
		return i, code("wrong_config_path")
	}
	if n := strings.ToLower(filepath.Base(i.binary)); n != "claude" && n != "claude.exe" {
		return i, code("wrong_binary_path")
	}
	return i, nil
}

type entry struct {
	info os.FileInfo
	id   hostfs.IdentityInfo
}

func observe(path, field, kind string) (entry, error) {
	v := hostfs.NewProbe().Inspect(path, field, kind)
	if v.Info != nil {
		if id, ok := hostfs.Identity(path, v.Info); ok {
			return entry{v.Info, id}, nil
		}
	}
	return entry{}, code(field + "_unavailable")
}
func (f entry) identity() []any { return []any{f.id.Device, json.Number(f.id.File)} }
func (f entry) evidence() doc {
	return doc{"size": f.info.Size(), "mtime_ns": f.info.ModTime().UnixNano(), "identity": f.identity()}
}
func modeBits(info os.FileInfo) uint32 {
	m := info.Mode()
	n := uint32(m.Perm())
	if m&os.ModeSetuid != 0 {
		n |= 04000
	}
	if m&os.ModeSetgid != 0 {
		n |= 02000
	}
	if m&os.ModeSticky != 0 {
		n |= 01000
	}
	return n
}

type prepared struct {
	plan doc
	data []byte
	mode os.FileMode
}

func prepare(i input) (p prepared, err error) {
	if i, err = normalize(i); err != nil {
		return p, err
	}
	config, e := observe(i.config, "config", "file")
	if e != nil {
		return p, e
	}
	binary, e := observe(i.binary, "claude_binary", "file")
	if e != nil {
		return p, e
	}
	home, e := observe(i.home, "claude_home", "dir")
	if e != nil {
		return p, e
	}
	if config.id.Links != 1 {
		return p, code("config_unsafe")
	}
	if config.info.Size() > limit {
		return p, code("config_too_large")
	}
	raw, e := hostfs.ReadMetadata(i.config, config.info, limit)
	if e != nil {
		return p, code("config_unsafe")
	}
	after, fields, e := render(raw, i.target, i.provider, i.binary, i.home)
	if e != nil {
		return p, e
	}
	before := config.evidence()
	before["path"] = filepath.Base(i.config)
	before["mode"] = modeBits(config.info)
	before["sha256"] = hash(raw)
	change := doc{"kind": "rewrite", "before": before, "after_sha256": hash(after), "after_size": len(after)}
	status := "ready"
	if bytes.Equal(raw, after) {
		status = "already_configured"
	}
	plan := doc{"schema_version": planSchema, "target": i.target, "provider_id": i.provider, "config_path": i.config, "claude_binary": i.binary, "claude_home": i.home, "binary_evidence": binary.evidence(), "home_identity": home.identity(), "config_change": change, "field_changes": fields, "status": status}
	digest, e := legacy.PlanHash(plan)
	if e != nil {
		return p, code("invalid_plan")
	}
	plan["plan_sha256"] = digest
	return prepared{plan, after, config.info.Mode()}, nil
}
func prepareFile(i input, out string) (doc, error) {
	p, e := prepare(i)
	if e != nil {
		return nil, e
	}
	parent, e := observe(filepath.Dir(out), "plan_parent", "dir")
	if e != nil {
		return nil, e
	}
	data, e := json.MarshalIndent(p.plan, "", "  ")
	if e != nil {
		return nil, e
	}
	if _, e = hostfs.PublishNew(out, parent.id, append(data, '\n')); e != nil {
		return nil, e
	}
	return p.plan, nil
}
func readPlan(path string) (doc, error) {
	entry, e := observe(path, "plan", "file")
	if e != nil {
		return nil, code("connection_io_or_plan_invalid")
	}
	raw, e := hostfs.ReadMetadata(path, entry.info, limit)
	if e != nil {
		return nil, e
	}
	value, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, e
	}
	obj, ok := value.(doc)
	if !ok {
		return nil, code("connection_io_or_plan_invalid")
	}
	return obj, nil
}
func lock(root *os.Root, dir string) (func() error, error) {
	f, e := root.OpenFile(lockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(e, os.ErrExist) {
		return nil, code("config_locked")
	}
	if e != nil {
		return nil, code("config_lock_unavailable")
	}
	path := filepath.Join(dir, lockName)
	opened, e := observe(path, "lock", "file")
	if e != nil {
		f.Close()
		return nil, code("config_lock_cleanup_unverified")
	}
	st, e := f.Stat()
	if e != nil || !os.SameFile(st, opened.info) || opened.id.Links != 1 {
		f.Close()
		return nil, code("config_lock_cleanup_unverified")
	}
	return func() error {
		current, e := observe(path, "lock", "file")
		closeErr := f.Close()
		if e != nil || closeErr != nil || current.id != opened.id || current.info.Size() != 0 || current.info.ModTime() != opened.info.ModTime() {
			return code("config_lock_cleanup_unverified")
		}
		if e = root.Remove(lockName); e != nil {
			return code("config_lock_cleanup_unverified")
		}
		return nil
	}, nil
}
func rewrite(root *os.Root, i input, p prepared) (err error) {
	const uncertain = code("config_write_unverified")
	dir := filepath.Dir(i.config)
	tmp, e := hostfs.NewReplacementFile(root, i.config)
	if e != nil {
		return uncertain
	}
	name := filepath.Base(tmp.Name())
	initial, e := observe(tmp.Name(), "staging", "file")
	if e != nil {
		tmp.Close()
		return uncertain
	}
	defer func() {
		current, e := observe(tmp.Name(), "staging", "file")
		if e == nil {
			if !os.SameFile(current.info, initial.info) || current.id.Links != 1 || root.Remove(name) != nil {
				err = uncertain
			}
		} else if _, e := root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			err = uncertain
		}
	}()
	e = hostfs.WriteReplacementFile(tmp, i.config, p.mode, p.data)
	closeErr := tmp.Close()
	if e != nil || closeErr != nil {
		return uncertain
	}
	staged, e := observe(tmp.Name(), "staging", "file")
	if e != nil || !os.SameFile(initial.info, staged.info) || staged.id.Links != 1 {
		return uncertain
	}
	raw, e := hostfs.ReadMetadata(tmp.Name(), staged.info, limit)
	if e != nil || !bytes.Equal(raw, p.data) {
		return uncertain
	}
	fresh, e := prepare(i)
	if e != nil || fresh.plan["plan_sha256"] != p.plan["plan_sha256"] {
		return code("stale_plan")
	}
	if e = hostfs.CommitReplacementFile(root, dir, name, filepath.Base(i.config)); e != nil {
		return uncertain
	}
	current, e := observe(i.config, "config", "file")
	if e != nil {
		return uncertain
	}
	raw, e = hostfs.ReadMetadata(i.config, current.info, limit)
	if e != nil || !bytes.Equal(raw, p.data) {
		return uncertain
	}
	return nil
}
func apply(path, approved string, closed bool) (report doc, err error) {
	plan, e := readPlan(path)
	if e != nil {
		return nil, e
	}
	if !closed {
		return nil, code("clients_not_closed")
	}
	if plan["schema_version"] != planSchema {
		return nil, code("invalid_plan")
	}
	digest, e := legacy.PlanHash(plan)
	if e != nil || approved != digest || plan["plan_sha256"] != approved {
		return nil, code("approval_mismatch")
	}
	i := input{}
	for k, dest := range map[string]*string{"target": &i.target, "provider_id": &i.provider, "config_path": &i.config, "claude_binary": &i.binary, "claude_home": &i.home} {
		s, ok := plan[k].(string)
		if !ok {
			return nil, code("invalid_plan")
		}
		*dest = s
	}
	i, e = normalize(i)
	if e != nil {
		return nil, code("stale_plan")
	}
	v, e := observe(i.config, "config", "file")
	if e != nil || v.id.Links != 1 {
		return nil, code("stale_plan")
	}
	dir := filepath.Dir(i.config)
	release, e := hostfs.FenceDirectory(dir)
	if e != nil {
		return nil, code("config_lock_unavailable")
	}
	defer release()
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, code("config_lock_unavailable")
	}
	defer root.Close()
	unlock, e := lock(root, dir)
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := unlock(); e != nil {
			report = nil
			err = e
		}
	}()
	p, e := prepare(i)
	if e != nil || p.plan["plan_sha256"] != digest {
		return nil, code("stale_plan")
	}
	status := "already_configured"
	modified := p.plan["status"] == "ready"
	if modified {
		if e = rewrite(root, i, p); e != nil {
			return nil, e
		}
		status = "applied"
	}
	return doc{"schema_version": "larj.claude-connection-result.v1", "target": i.target, "provider_id": i.provider, "config_path": i.config, "status": status, "modified": modified, "provider_enabled": p.plan["field_changes"].(doc)["provider_enabled"], "plan_sha256": digest}, nil
}
func Run(action string, opts map[string][]string) (doc, int) {
	get := func(k string) string {
		a := opts[k]
		if len(a) == 0 {
			return ""
		}
		return a[len(a)-1]
	}
	var r doc
	var e error
	if action == "prepare" {
		provider := get("provider")
		if _, given := opts["provider"]; !given {
			provider = "claude-cindy"
		}
		r, e = prepareFile(input{get("target"), provider, get("config"), get("claude_binary"), get("claude_home")}, get("out"))
	} else {
		r, e = apply(get("plan"), get("approve"), len(opts["clients_closed"]) > 0)
	}
	if e == nil {
		return r, 0
	}
	failure, ok := e.(code)
	if !ok {
		failure = "connection_io_or_plan_invalid"
	}
	status := "blocked"
	if failure == "config_write_unverified" || failure == "config_lock_cleanup_unverified" {
		status = "unknown"
	}
	return doc{"schema_version": "larj.connection-error.v1", "status": status, "code": string(failure)}, 1
}
