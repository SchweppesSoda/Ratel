package t3binding

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

//go:embed antigravity_acp_schema.json
var acpContract []byte
var trajectoryID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
var installerID = regexp.MustCompile("^[0-9a-f]{64}$")
var releaseVersion = regexp.MustCompile(`^v?[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(-[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*)?(\+[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*)?$`)

func (s *selection) managedBinary() (string, error) {
	base := filepath.Join(s.root, "tools", "antigravity-acp", "win32-x64")
	metadata := func(path string) (object, error) {
		raw, r, e := readRes(path, 256<<10, true)
		if e != nil {
			return nil, e
		}
		x, e := hostfs.DecodeJSON(raw)
		d, ok := x.(map[string]any)
		if e != nil || !ok {
			return nil, unverified
		}
		s.metadata[path] = r
		return d, nil
	}
	bad := problem("antigravity_managed_runtime_unproven")
	ptr, e := metadata(filepath.Join(base, "active.json"))
	if e != nil {
		return "", bad
	}
	id := str(ptr["releaseId"])
	if !installerID.MatchString(id) {
		return "", bad
	}
	dir := filepath.Join(base, "versions", id)
	man, e := metadata(filepath.Join(dir, ".install-complete.json"))
	if e != nil {
		return "", bad
	}
	v := str(man["version"])
	if str(man["releaseId"]) != id || len(v) > 64 || !releaseVersion.MatchString(v) {
		return "", bad
	}
	for _, spec := range []struct{ key, name string }{{"executable", "agy_acp_server.exe"}, {"harness", "localharness_external.exe"}} {
		rec, _ := man[spec.key].(map[string]any)
		n, ok := rec["bytes"].(json.Number)
		if !ok || str(rec["name"]) != spec.name {
			return "", bad
		}
		want, e := n.Int64()
		info, er := observe(filepath.Join(dir, spec.name), "file")
		if e != nil || er != nil || want <= 0 || info.Size() != want {
			return "", bad
		}
	}
	return filepath.Join(dir, "agy_acp_server.exe"), nil
}

func (s *selection) antigravity(b store, t *thread, inst, cfg object, requireInventory bool) (store, error) {
	local := filepath.Join(s.root, "userdata", "providers", "antigravity", fmt.Sprintf("%x", sha256.Sum256([]byte(b.instance))), "antigravity-acp")
	raw, ok := cfg["binaryPath"].(string)
	if !ok && cfg["binaryPath"] != nil {
		return b, problem("provider_binary_unverified")
	}
	bin := clean(raw)
	var e error
	if raw == "" {
		bin, e = s.managedBinary()
		if e != nil {
			return b, e
		}
	} else if bin == "" {
		return b, problem("provider_binary_unverified")
	}
	b.ids = map[string]bool{}
	if filepath.Base(bin) != "agy_acp_server.exe" {
		if !strings.EqualFold(filepath.Base(bin), "agy.exe") {
			return b, unverified
		}
		if _, seen := s.binaries[bin]; !seen {
			_, runtime, err := readRes(bin, 512<<20, false)
			if err != nil || runtime.stamp.Size == 0 {
				return b, unverified
			}
			s.binaries[bin] = runtime
		}
		b.cli = bin
		home, err := cliHome(inst["environment"], s.home)
		if err != nil {
			return b, err
		}
		b.cliHome = home
		shared := filepath.Join(home, ".gemini", "antigravity-cli")
		strong := map[string]bool{}
		for _, p := range t.providers {
			if p.strength == "strong" && p.id != "" {
				if !trajectoryID.MatchString(p.id) {
					return b, unverified
				}
				strong[p.id] = true
			}
		}
		private, err := presentIn(local, strong)
		if err != nil {
			return b, err
		}
		b.layout = "cli"
		root := shared
		if private > 0 {
			both, err := presentIn(shared, strong)
			if err != nil || both > 0 || private != len(strong) {
				return b, unverified
			}
			b.layout = "t3-instance-cli"
			root = local
		}
		b.root, e = ordinary(root)
		if e != nil {
			return b, e
		}
		if !requireInventory {
			return b, nil
		}
		inv, found := s.cache["antigravity\x00"+b.root]
		if !found {
			value, code := agy.Records(map[string][]string{"antigravity_root": {b.root}})
			doc, ok := value.(map[string]any)
			rows, have := doc["records"].([]map[string]any)
			inv = inventory{ids: map[string]bool{}}
			if !ok || !have || code != 0 || doc["goal_status"] != "complete" {
				inv.err = unverified
			}
			for _, row := range rows {
				sid := str(row["record_id"])
				if !trajectoryID.MatchString(sid) || inv.ids[sid] {
					inv.err = unverified
				}
				inv.ids[sid] = true
			}
			s.cache["antigravity\x00"+b.root] = inv
		}
		if inv.err != nil {
			return b, inv.err
		}
		b.ids = inv.ids
		return b, nil
	}
	for _, name := range []string{"agy_acp_server.exe", "localharness_external.exe"} {
		path := filepath.Join(filepath.Dir(bin), name)
		if _, seen := s.binaries[path]; !seen {
			_, evidence, err := readRes(path, 512<<20, false)
			if err != nil || evidence.stamp.Size == 0 {
				return b, problem("antigravity_managed_runtime_unqualified")
			}
			s.binaries[path] = evidence
		}
		b.acp = append(b.acp, path)
	}
	b.root, e = ordinary(local)
	return b, e
}

func presentIn(root string, ids map[string]bool) (int, error) {
	n := 0
	for id := range ids {
		p := filepath.Join(root, "conversations", id+".db")
		info, e := observe(p, "file")
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return 0, e
		}
		if _, e = proof(p, info); e != nil {
			return 0, e
		}
		n++
	}
	return n, nil
}
func cliHome(env any, fallback string) (string, error) {
	values := map[string]string{}
	add := func(name, value any) error {
		key, ok := name.(string)
		v, b := value.(string)
		key = strings.ToUpper(key)
		if !ok || !b || key == "" {
			return unverified
		}
		if _, dup := values[key]; dup {
			return unverified
		}
		values[key] = v
		return nil
	}
	switch d := env.(type) {
	case nil:
	case map[string]any:
		for k, v := range d {
			if e := add(k, v); e != nil {
				return "", e
			}
		}
	case []any:
		for _, item := range d {
			pair, ok := item.(map[string]any)
			if !ok {
				return "", unverified
			}
			if e := add(pair["name"], pair["value"]); e != nil {
				return "", e
			}
		}
	default:
		return "", unverified
	}
	raw, ok := values["USERPROFILE"]
	if !ok {
		raw = fallback
	}
	home, e := ordinary(raw)
	if e != nil {
		return "", e
	}
	if other := values["HOME"]; other != "" && !sameLocation(other, home) {
		return "", unverified
	}
	return home, nil
}

// ACP does not use the CLI summary database. Verify the exact native trajectory
// in its per-instance database without selecting any step payload or message text.
func acpHandle(root, id string) error {
	if !trajectoryID.MatchString(id) {
		return unverified
	}
	dir := filepath.Join(root, "conversations")
	raw, _, e := readRes(filepath.Join(dir, id+".meta"), 16384, true)
	if e != nil {
		return e
	}
	v, e := hostfs.DecodeJSON(raw)
	m, ok := v.(map[string]any)
	if e != nil || !ok || !exact(m, "cwd") || clean(str(m["cwd"])) == "" {
		return unverified
	}
	return databaseSnapshot(filepath.Join(dir, id+".db"), func(r reader) error {
		var contract struct {
			Objects [][]string `json:"objects"`
		}
		if err := json.Unmarshal(acpContract, &contract); err != nil {
			return err
		}
		expected := map[[2]string][]string{}
		for _, row := range contract.Objects {
			expected[[2]string{row[0], row[1]}] = row
		}
		e := r.rows("SELECT type,name,tbl_name,sql FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,name", func(row object) error {
			key := [2]string{str(row["type"]), str(row["name"])}
			spec, found := expected[key]
			if !found {
				if key[0] == "index" {
					return nil
				}
				return unverified
			}
			if str(row["tbl_name"]) != spec[2] || str(row["sql"]) != spec[3] {
				return unverified
			}
			delete(expected, key)
			return nil
		})
		if e != nil || len(expected) != 0 {
			return unverified
		}
		n := 0
		e = r.rows("PRAGMA quick_check", func(row object) error {
			n++
			if row["quick_check"] != "ok" {
				return unverified
			}
			return nil
		})
		if e != nil || n != 1 {
			return unverified
		}
		n = 0
		e = r.rows("SELECT trajectory_id,cascade_id,trajectory_type,source FROM trajectory_meta", func(row object) error {
			n++
			if row["trajectory_id"] != id || row["cascade_id"] != id || row["trajectory_type"] != int64(4) || row["source"] != int64(0) {
				return unverified
			}
			return nil
		})
		if e != nil || n != 1 {
			return unverified
		}
		return r.rows("SELECT 1 FROM parent_references UNION ALL SELECT 1 FROM steps WHERE has_subtrajectory IS NOT 0 LIMIT 1", func(object) error { return unverified })
	})
}
