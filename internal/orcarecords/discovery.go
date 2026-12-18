// Package orcarecords inspects the persisted Orca owner-side journal. It
// never launches a provider, connects to another host, or reads credentials.
package orcarecords

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/refreport"
)

type doc = map[string]any

const journalV2 = "agent-session-domain.db"
const journalV4 = "agent-session-journal.db"
const reason = "Orca metadata is inventory-only; no writer or complete runtime verification is supported"

var suffixes = []string{"", "-wal", "-shm", "-journal"}

func last(o map[string][]string, k string) string {
	v := o[k]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}
func physical(path string) string {
	if hostfs.NewProbe().Inspect(path, "orca", "").Info != nil {
		if p, e := legacy.PhysicalPath(path); e == nil {
			return p
		}
	}
	return path
}
func exists(p string) bool { return hostfs.NewProbe().Entry(p).Status != "missing" }
func inDir(path, root string) bool {
	v, e := filepath.Rel(root, path)
	return e == nil && v != "." && filepath.IsLocal(v)
}
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	a, b = physical(a), physical(b)
	return a == b
}
func local(raw string) (string, error) {
	p := hostfs.Local(raw)
	if p == "" {
		return "", errors.New("orca_local_path_unproven")
	}
	return p, nil
}
func defaultRoots(o map[string][]string) ([]string, error) {
	user, _ := os.UserHomeDir()
	if hostfs.Local(user) == "" {
		return nil, errors.New("orca_local_path_unproven")
	}
	daemon := os.Getenv("ORCA_USER_DATA")
	explicitDaemon := daemon != ""
	if !explicitDaemon {
		if x := os.Getenv("XDG_DATA_HOME"); x != "" {
			v, e := local(x)
			if e != nil {
				return nil, e
			}
			daemon = filepath.Join(v, "Orca")
		} else {
			daemon = filepath.Join(user, ".orca")
		}
	}
	daemon, e := local(daemon)
	if e != nil {
		return nil, e
	}
	markers := []string{"orcad.lock", "orca-runtime.json", "orca-e2ee-keypair.json", "codex-accounts", "orca-data.json", "orca-profile-index.json", "profiles", "profile-state.db", "agent-sessions"}
	for _, db := range []string{journalV2, journalV4} {
		for _, s := range suffixes {
			markers = append(markers, db+s)
		}
	}
	useDaemon := explicitDaemon
	if !useDaemon {
		for _, m := range markers {
			if exists(filepath.Join(daemon, m)) {
				useDaemon = true
				break
			}
		}
	}
	var paths []string
	if useDaemon {
		paths = append(paths, daemon)
	}
	desktop := os.Getenv("ORCA_USER_DATA_PATH")
	explicitDesktop := desktop != ""
	if explicitDesktop {
		if strings.TrimSpace(desktop) == "" {
			return nil, errors.New("orca_environment_root_invalid")
		}
	} else {
		switch runtime.GOOS {
		case "darwin":
			desktop = filepath.Join(user, "Library", "Application Support", "orca")
		case "windows":
			b := last(o, "appdata")
			if b == "" {
				b = os.Getenv("APPDATA")
			}
			if b == "" {
				b = filepath.Join(user, "AppData", "Roaming")
			}
			base, e := local(b)
			if e != nil {
				return nil, e
			}
			desktop = filepath.Join(base, "orca")
		default:
			b := os.Getenv("XDG_CONFIG_HOME")
			if b == "" {
				b = filepath.Join(user, ".config")
			}
			base, e := local(b)
			if e != nil {
				return nil, e
			}
			desktop = filepath.Join(base, "orca")
		}
	}
	desktop, e = local(desktop)
	if e != nil {
		return nil, e
	}
	if explicitDesktop || len(paths) == 0 || exists(desktop) {
		paths = append(paths, desktop)
	}
	return paths, nil
}
func roots(o map[string][]string) ([]string, error) {
	paths := []string{}
	for _, raw := range o["orca_root"] {
		p, e := local(raw)
		if e != nil {
			return nil, e
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		var e error
		paths, e = defaultRoots(o)
		if e != nil {
			return nil, e
		}
	}
	if home := hostfs.Local(last(o, "codex_home")); home != "" && filepath.Base(home) == "home" {
		parent := filepath.Dir(filepath.Dir(home))
		if filepath.Base(parent) == "codex-accounts" && exists(filepath.Join(home, ".orca-managed-home")) {
			paths = append(paths, filepath.Dir(parent))
		}
	}
	unique := []string{}
	keys := map[string]int{}
	for _, p := range paths {
		k := physical(p)
		if idx, ok := keys[k]; ok {
			unique[idx] = p
		} else {
			keys[k] = len(unique)
			unique = append(unique, p)
		}
	}
	return unique, nil
}

type inventory struct {
	errors []doc
	rows   []refreport.Row
	seen   map[string]bool
	owners map[string]doc
}

func store(engine, path string) doc {
	canonical := physical(path)
	return doc{"backend": engine, "kind": "directory", "path": path, "canonical_path": canonical, "value": engine + ":directory:" + canonical}
}
func (i *inventory) issue(root, path, code string, storeInfo doc) {
	k := root + "\x00" + path + "\x00" + code
	if storeInfo != nil {
		k += "\x00" + text(storeInfo["value"])
	}
	if i.seen[k] {
		return
	}
	i.seen[k] = true
	d := doc{"source": path, "message": code, "error_type": "OrcaInventoryIncomplete", "profile_root": root, "database": path, "blocks_delete": true, "blocks_inventory": true}
	if storeInfo != nil {
		d["store"] = storeInfo
	}
	i.errors = append(i.errors, d)
}
func listDir(path string) ([]string, string) {
	p := hostfs.NewProbe()
	v := p.Inspect(path, "orca", "dir")
	if v.Info == nil {
		return nil, v.Status
	}
	names := p.Children(path, "orca", 4096)
	if len(p.Issues) > 0 {
		return nil, p.Issues[0].Code
	}
	sort.Strings(names)
	return names, "present"
}
func journalPath(root string) string {
	for _, s := range suffixes {
		if exists(filepath.Join(root, journalV2+s)) {
			return filepath.Join(root, journalV2)
		}
	}
	return filepath.Join(root, journalV4)
}
func account(root, home, accountID string) bool {
	if accountID == "" || accountID == "." || accountID == ".." || strings.ContainsAny(accountID, "/\\\x00") {
		return false
	}
	accounts := filepath.Join(root, "codex-accounts")
	expected := filepath.Join(accounts, accountID, "home")
	if !samePath(home, expected) || hostfs.NewProbe().Inspect(expected, "orca", "dir").Info == nil || !inDir(physical(expected), physical(accounts)) {
		return false
	}
	if user, e := os.UserHomeDir(); e == nil {
		p := filepath.Join(user, ".codex")
		if samePath(home, p) || inDir(physical(home), physical(p)) {
			return false
		}
	}
	marker := filepath.Join(expected, ".orca-managed-home")
	v := hostfs.NewProbe().Inspect(marker, "orca", "file")
	if v.Info == nil || v.Info.Size() > 1024 {
		return false
	}
	raw, e := hostfs.ReadMetadata(marker, v.Info, 1024)
	return e == nil && utf8.Valid(raw) && strings.TrimSpace(string(raw)) == accountID && hostfs.NewProbe().Inspect(filepath.Join(expected, "sessions"), "orca", "dir").Info != nil
}
func (i *inventory) accounts(root string) map[string]doc {
	stores := map[string]doc{}
	accounts := filepath.Join(root, "codex-accounts")
	names, status := listDir(accounts)
	if status == "missing" {
		return stores
	}
	if status != "present" {
		i.issue(root, accounts, "account_inventory_unavailable", nil)
		return stores
	}
	for _, dir := range names {
		v := hostfs.NewProbe().Entry(dir)
		if v.Info != nil && v.Info.Mode().IsRegular() {
			continue
		}
		h := filepath.Join(dir, "home")
		s := store("codex", h)
		if account(root, h, filepath.Base(dir)) {
			stores[physical(h)] = s
		} else {
			i.issue(root, filepath.Join(h, ".orca-managed-home"), "account_ownership_unproven", s)
		}
	}
	return stores
}
