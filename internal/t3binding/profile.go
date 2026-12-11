package t3binding

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/remote"
)

const schema = "lam.t3-cleanup-prepare.v1"
const desktopExe = "T3 Code (Nightly).exe"

var idPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.:@/%-]{0,255}$")

func str(v any) string { s, _ := v.(string); return s }
func valid(v any) bool { return idPattern.MatchString(str(v)) }
func option(o map[string][]string, k string) string {
	vs := o[k]
	if len(vs) == 0 {
		return ""
	}
	return vs[len(vs)-1]
}
func first(s, alt string) string {
	if s != "" {
		return s
	}
	return alt
}
func listKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func has(m object, k string) bool { _, ok := m[k]; return ok }
func defaultObject(m object, k string) (object, bool) {
	v, ok := m[k]
	if !ok {
		return object{}, true
	}
	d, ok := v.(map[string]any)
	return d, ok
}
func clean(p string) string {
	return hostfs.Local(p)
}
func envHome(raw, home string) (string, error) {
	if raw == "~" {
		raw = home
	} else if strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~\\") {
		raw = filepath.Join(home, raw[2:])
	}
	if hostfs.Local(raw) != "" {
		return raw, nil
	}
	if strings.TrimSpace(raw) == "" || strings.Contains(raw, "://") || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") || filepath.VolumeName(raw) != "" {
		return "", unverified
	}
	for _, part := range strings.FieldsFunc(raw, func(c rune) bool { return c == '/' || c == '\\' }) {
		if part == ".." {
			return "", unverified
		}
	}
	return filepath.Abs(raw)
}

type blockList []object

func (b blockList) Error() string { return "binding discovery blocked" }
func block(code string) error     { return blockList{{"blocker_code": code}} }
func outcome(e error) (any, int) {
	var b blockList
	if errors.As(e, &b) {
		return object{"schema_version": schema, "status": "blocked", "blockers": b}, 1
	}
	return object{"schema_version": "larj.connection-error.v1", "status": "blocked", "code": "connection_io_or_plan_invalid"}, 1
}

type resource struct {
	path  string
	stamp fileStamp
}

func readRes(path string, limit int64, metadata bool) ([]byte, resource, error) {
	info, e := observe(path, "file")
	if e != nil {
		return nil, resource{}, e
	}
	stamp, e := proof(path, info)
	if e != nil {
		return nil, resource{}, e
	}
	if metadata {
		d, e := hostfs.ReadMetadata(path, info, limit)
		if e != nil {
			return nil, resource{}, e
		}
		stamp.Digest = fmt.Sprintf("%x", sha256.Sum256(d))
		return d, resource{path, stamp}, nil
	}
	h := sha256.New()
	e = hostfs.CopyVerified(path, info, limit, h)
	if e != nil {
		return nil, resource{}, e
	}
	stamp.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return nil, resource{path, stamp}, nil
}
func settings(path string) (object, resource, error) {
	raw, stamp, e := readRes(path, 1<<20, true)
	if errors.Is(e, os.ErrNotExist) {
		return object{}, resource{path: path}, nil
	}
	if e != nil {
		return nil, resource{}, e
	}
	decoded, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, resource{}, e
	}
	d, ok := decoded.(map[string]any)
	if !ok {
		return nil, resource{}, block("t3code_provider_settings_unverified")
	}
	instances, a := defaultObject(d, "providerInstances")
	old, b := defaultObject(d, "providers")
	if !a || !b {
		return nil, resource{}, block("t3code_provider_settings_unverified")
	}
	for _, driver := range []string{"codex", "claudeAgent", "pi", "antigravity", "opencode"} {
		entry, exists := old[driver].(map[string]any)
		if !has(instances, driver) && exists {
			delete(entry, "enabled")
			instances[driver] = object{"driver": driver, "config": entry}
		}
	}
	return instances, stamp, nil
}

type store struct {
	id, engine, root, instance, agent, binary string
	layout, cli, cliHome                      string
	acp                                       []string
	ids                                       map[string]bool
	imported                                  *provenance
}

func (s store) doc() object {
	d := object{"thread_id": s.id, "engine": s.engine, "root": s.root}
	if s.agent != "" {
		d["agent_dir"] = s.agent
	}
	if s.binary != "" {
		d["codex_binary"] = s.binary
	}
	if len(s.acp) != 0 {
		d["provider_instance_id"] = s.instance
		d["acp_runtime_binaries"] = s.acp
	}
	if s.cli != "" {
		d["provider_instance_id"] = s.instance
		d["cli_binary"] = s.cli
		d["cli_user_home"] = s.cliHome
		d["native_layout"] = s.layout
	}
	return d
}

type selection struct {
	home, root string
	settings   object
	data       map[string]*thread
	imports    map[string]*provenance
	stores     map[string]store
	cache      map[string]inventory
	binaries   map[string]resource
	metadata   map[string]resource
}

func prepare(o map[string][]string, allow func() bool) (object, error) {
	home, e := os.UserHomeDir()
	if e != nil || clean(home) == "" {
		return nil, unverified
	}
	root := option(o, "t3code_root")
	if root == "" {
		root = filepath.Join(home, ".t3")
		if raw, ok := os.LookupEnv("T3CODE_HOME"); ok {
			root, e = envHome(raw, home)
			if e != nil {
				return nil, e
			}
		}
	}
	root, e = ordinary(root)
	if e != nil {
		return nil, e
	}
	path := filepath.Join(root, "userdata", "settings.json")
	instances, saved, e := settings(path)
	if e != nil {
		return nil, e
	}
	if !allow() {
		return nil, block("t3code_managed_provider_requires_explicit_bindings")
	}
	s := selection{home: home, root: root, settings: instances, data: map[string]*thread{}, imports: map[string]*provenance{}, stores: map[string]store{}, cache: map[string]inventory{}, binaries: map[string]resource{}, metadata: map[string]resource{}}
	var result object
	e = inSnapshot(root, func(r reader) error {
		if err := s.load(r); err != nil {
			return err
		}
		if err := s.readImports(r); err != nil {
			return err
		}
		if runtime.GOOS != "windows" {
			return unverified
		}
		installed := filepath.Join(home, "AppData", "Local", "Programs", "t3code")
		install := first(option(o, "runtime_root"), installed)
		if clean(install) == "" {
			return unverified
		}
		if !sameLocation(install, installed) {
			item := hostfs.NewProbe().Inspect(filepath.Join(installed, desktopExe), "installed runtime", "file")
			if item.Status != "missing" {
				return block("t3code_installed_runtime_present")
			}
		}
		binary := filepath.Join(install, desktopExe)
		_, file, err := readRes(binary, 512<<20, false)
		if errors.Is(err, os.ErrNotExist) {
			return block("t3code_desktop_runtime_missing")
		}
		if err != nil {
			return err
		}
		s.binaries[binary] = file
		if err = s.bindAll(); err != nil {
			return err
		}
		if len(s.stores) == 0 {
			return unverified
		}
		if err = s.history(r, nil); err != nil {
			return err
		}
		raw, _, err := readRes(filepath.Join(root, "userdata", "environment-id"), 256, true)
		if err != nil {
			return err
		}
		envID := strings.TrimSpace(string(raw))
		if !valid(envID) {
			return unverified
		}
		desktops := []object{}
		appdata := first(os.Getenv("APPDATA"), filepath.Join(home, "AppData", "Roaming"))
		for _, name := range []string{"t3code-v2", "T3 Code"} {
			p := filepath.Join(appdata, name)
			_, err := ordinary(p)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			desktops = append(desktops, object{"root": p, "runtime_binaries": []string{binary}})
		}
		bindings := []object{}
		for _, id := range listKeys(s.stores) {
			bindings = append(bindings, s.stores[id].doc())
		}
		for name, old := range s.binaries {
			_, now, err := readRes(name, 512<<20, false)
			if err != nil || old != now {
				return unverified
			}
		}
		for name, old := range s.metadata {
			_, now, err := readRes(name, 256<<10, true)
			if err != nil || now != old {
				return unverified
			}
		}
		result = object{"schema_version": "larj.t3code-bindings.v1", "profile_root": root, "environment_id": envID, "runtime_binaries": listKeys(s.binaries), "native_stores": bindings, "desktop_profiles": desktops}
		return nil
	})
	if e != nil {
		return nil, e
	}
	_, now, e := settings(path)
	if e != nil || now != saved || !allow() {
		return nil, block("t3code_provider_settings_changed")
	}
	return result, nil
}

func Run(opts map[string][]string) (any, int) {
	manifest, e := prepare(opts, remote.T3ProviderPolicyAllows)
	if e != nil {
		return outcome(e)
	}
	if out := option(opts, "out"); out != "" {
		path := clean(out)
		if path == "" {
			return outcome(unverified)
		}
		dir := filepath.Dir(path)
		info, e := observe(dir, "dir")
		if e != nil {
			return outcome(e)
		}
		ident, ok := hostfs.Identity(dir, info)
		if !ok {
			return outcome(unverified)
		}
		data, e := exportManifest(manifest)
		if e != nil || len(data) > 256<<10 {
			return outcome(unverified)
		}
		if ok, e = hostfs.PublishNew(path, ident, data); !ok || e != nil {
			return outcome(unverified)
		}
	}
	return object{"schema_version": schema, "status": "ready", "binding_manifest": manifest}, 0
}

func sameLocation(a, b string) bool {
	if a == b {
		return true
	}
	ai, e := os.Stat(a)
	if e != nil {
		return false
	}
	bi, e := os.Stat(b)
	return e == nil && os.SameFile(ai, bi)
}
