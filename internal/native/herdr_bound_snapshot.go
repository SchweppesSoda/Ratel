package native

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/herdr"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

func hbObj(v any) doc           { x, _ := v.(map[string]any); return x }
func hbArray(v any) []any       { a, _ := v.([]any); return a }
func hbErr(reason string) error { return errors.New("herdr_" + reason) }
func hbRawJoin(base, name string) string {
	if strings.HasSuffix(base, "/") || runtime.GOOS == "windows" && strings.HasSuffix(base, "\\") {
		return base + name
	}
	return base + string(os.PathSeparator) + name
}
func hbDirID(path string) ([]any, error) {
	v, e := observed(path, "dir")
	if e != nil {
		return nil, e
	}
	id, ok := hostfs.Identity(path, v)
	if !ok {
		return nil, hbErr("directory_identity_unverified")
	}
	return []any{id.Device, json.Number(id.File)}, nil
}
func hbFile(path string, limit int64, needBytes bool) (doc, []byte, error) {
	id, info, err := identity(path)
	if err != nil {
		return nil, nil, err
	}
	var raw []byte
	var sum string
	if needBytes {
		raw, err = hostfs.ReadMetadata(path, info, limit)
		sum = sha(raw)
	} else {
		h := sha256.New()
		err = hostfs.CopyVerified(path, info, limit, h)
		sum = hex.EncodeToString(h.Sum(nil))
	}
	if err != nil {
		return nil, nil, err
	}
	mode, _, _, ok := aggregateSystemStat(info)
	if !ok {
		return nil, nil, hbErr("file_mode_unverified")
	}
	return doc{"identity": []any{id.Device, json.Number(id.Inode)}, "mode": mode & 0777, "mtime_ns": info.ModTime().UnixNano(), "size": info.Size(), "sha256": sum}, raw, nil
}

type hbStore struct {
	binding, witness doc
	ids              map[string]bool
	paths            map[string]string
}

func hbStores(m doc) (map[[2]string]hbStore, []doc, error) {
	stores := map[[2]string]hbStore{}
	all := []doc{}
	for _, raw := range hbArray(m["native_stores"]) {
		b := hbObj(raw)
		engine := str(b["engine"])
		root := hostfs.Local(str(b["root"]))
		d, err := hbDirID(root)
		if err != nil {
			return nil, nil, hbErr("native_root_identity_unverified")
		}
		s := hbStore{b, doc{"binding": b, "root_identity": d}, map[string]bool{}, map[string]string{}}
		if engine == "pi" {
			d, err := hbDirID(str(b["agent_dir"]))
			if err != nil {
				return nil, nil, hbErr("pi_agent_dir_unverified")
			}
			s.witness["agent_dir_identity"] = d
		}
		if p := str(b["codex_binary"]); p != "" {
			v, _, e := hbFile(p, 256<<20, false)
			if e != nil {
				return nil, nil, hbErr("bound_codex_binary_unverified")
			}
			s.witness["codex_binary_file"] = v
		}
		if engine == "codex" {
			c := snapshot(root)
			if len(c.failures) > 0 {
				return nil, nil, hbErr("bound_native_catalog_incomplete")
			}
			for _, id := range c.ids() {
				s.ids[id] = true
			}
		} else {
			rows, e := records.BindingHandles(engine, root, hostfs.Local(str(b["agent_dir"])))
			if e != nil {
				return nil, nil, hbErr("bound_native_catalog_incomplete")
			}
			for _, r := range rows {
				id := str(r["record_id"])
				if id == "" {
					return nil, nil, hbErr("native_id_unverified")
				}
				s.ids[id] = true
				if engine == "pi" {
					path := legacy.PathSpelling(filepath.Clean(str(r["path"])))
					if path == "" || s.paths[path] != "" {
						return nil, nil, hbErr("pi_path_identity_ambiguous")
					}
					s.paths[path] = id
				}
			}
		}
		s.witness["native_id_count"] = len(s.ids)
		s.witness["native_ids_sha256"] = hash(keys(s.ids))
		stores[[2]string{str(b["session"]), engine}] = s
		all = append(all, s.witness)
	}
	return stores, all, nil
}

type hbProjection struct {
	selected   []doc
	other      []doc
	storeRoots map[string]bool
}

func (p *hbProjection) panes(m doc, f herdrFile, relative, engine, id string, stores map[[2]string]hbStore) (map[string]bool, error) {
	coords := map[string]bool{}
	for i, x := range hbArray(m["workspaces"]) {
		for j, y := range hbArray(hbObj(x)["tabs"]) {
			panes := hbObj(hbObj(y)["panes"])
			for _, key := range keys(panes) {
				pane := hbObj(panes[key])
				session := hbObj(pane["agent_session"])
				if session == nil {
					if pane["agent_resume"] != nil || pane["launch_argv"] != nil {
						return nil, hbErr("unbound_resume_pane")
					}
					continue
				}
				agent := str(session["agent"])
				kind := str(session["kind"])
				value := str(session["value"])
				s, ok := stores[[2]string{f.session, agent}]
				if !ok || session["source"] != "herdr:"+agent || value == "" {
					return nil, hbErr("pane_native_root_unbound")
				}
				handle := value
				if agent == "pi" {
					p := hostfs.Local(value)
					root := hostfs.Local(str(s.binding["root"]))
					rel, e := filepath.Rel(root, p)
					if kind != "path" || p == "" || e != nil || rel == "." || !filepath.IsLocal(rel) {
						return nil, hbErr("pi_path_outside_bound_root")
					}
					handle = s.paths[legacy.PathSpelling(p)]
					if handle == "" {
						return nil, hbErr("pi_header_unverified")
					}
				} else if kind != "id" {
					return nil, hbErr("pane_native_handle_unverified")
				}
				loc := fmt.Sprintf("workspaces/%d/tabs/%d/panes/%s", i, j, key)
				r := doc{"source": relative, "session": f.session, "locator": loc, "engine": agent, "record_id": handle, "native_catalog_present": s.ids[handle], "native_root": s.binding["root"], "native_root_identity": s.witness["root_identity"]}
				if agent == engine && handle == id {
					p.selected = append(p.selected, r)
					coords[loc] = true
					p.storeRoots[legacy.PathSpelling(str(s.binding["root"]))] = true
				} else {
					if pane["launch_argv"] != nil {
						return nil, hbErr("unselected_opaque_launch_unverified")
					}
					if resume := pane["agent_resume"]; resume != nil {
						q := hbObj(resume)
						flag := map[string]string{"codex": "resume", "claude": "--resume", "pi": "--session"}[agent]
						if q["source"] != "herdr:"+agent || q["agent"] != agent || canonical(q["argv"]) != canonical([]string{agent, flag, value}) {
							return nil, hbErr("unselected_opaque_resume_unverified")
						}
					}
					p.other = append(p.other, r)
				}
			}
		}
	}
	return coords, nil
}
func hbNamespace(root string, files []herdrFile, stores map[[2]string]hbStore) ([]doc, []doc, error) {
	sessions := map[string]bool{"default": true}
	for k := range stores {
		sessions[k[0]] = true
	}
	for _, f := range files {
		sessions[f.session] = true
	}
	paths := []string{"sessions"}
	if v := hostfs.NewProbe().Inspect(filepath.Join(root, "sessions"), "Herdr", "dir"); v.Info != nil {
		n, e := names(filepath.Join(root, "sessions"), 4096)
		if e != nil {
			return nil, nil, e
		}
		for _, x := range n {
			sessions[filepath.Base(x)] = true
		}
	}
	endpoints := []doc{}
	for _, s := range keys(sessions) {
		raw := root
		p := ""
		if s != "default" {
			raw = hbRawJoin(hbRawJoin(root, "sessions"), s)
			p = "sessions/" + s + "/"
			paths = append(paths, strings.TrimSuffix(p, "/"))
		}
		for _, n := range []string{"session-snapshots", "session-backups"} {
			paths = append(paths, p+n)
		}
		marker := filepath.Join(root, filepath.FromSlash(p+"herdr.sock"))
		item := doc{"session": s, "marker": p + "herdr.sock", "endpoint": hbRawJoin(raw, "herdr.sock")}
		if runtime.GOOS == "windows" {
			item["endpoint"] = `\\.\pipe\` + str(item["endpoint"])
		}
		t := hostfs.NewProbe().Entry(marker)
		if t.Status != "missing" {
			if t.Info == nil {
				return nil, nil, hbErr("runtime_marker_unverified")
			}
			v, _, e := hbFile(marker, 128, false)
			if e != nil {
				return nil, nil, hbErr("runtime_marker_unverified")
			}
			item["file"] = v
		} else {
			item["absent"] = true
		}
		endpoints = append(endpoints, item)
	}
	slices.Sort(paths)
	dirs := []doc{}
	for _, rel := range paths {
		path := filepath.Join(root, filepath.FromSlash(rel))
		p := hostfs.NewProbe().Entry(path)
		d := doc{"path": rel}
		if p.Status == "missing" {
			d["absent"] = true
		} else {
			id, e := hbDirID(path)
			if e != nil {
				return nil, nil, hbErr("directory_identity_unverified")
			}
			d["identity"] = id
		}
		dirs = append(dirs, d)
	}
	return dirs, endpoints, nil
}
func hbObserve(m doc, engine, id string) (doc, error) {
	root := str(m["profile_root"])
	rid, e := hbDirID(root)
	if e != nil {
		return nil, hbErr("profile_identity_unverified")
	}
	if _, set := os.LookupEnv("HERDR_SOCKET_PATH"); set {
		return nil, hbErr("custom_socket_namespace_unqualified")
	}
	stores, storeList, e := hbStores(m)
	if e != nil {
		return nil, e
	}
	_, _, e = AuditHerdrHistory(root)
	if e != nil {
		return nil, e
	}
	files, e := herdrFiles(root)
	if e != nil {
		return nil, e
	}
	p := hbProjection{[]doc{}, []doc{}, map[string]bool{}}
	byFP := map[[2]string]map[string]bool{}
	history := []doc{}
	output := []doc{}
	budget := int64(128 << 20)
	for _, f := range files {
		v, b, e := hbFile(f.path, min(16<<20, budget), true)
		if e != nil {
			return nil, hbErr("source_changed")
		}
		budget -= int64(len(b))
		data, e := hostfs.DecodeJSON(b)
		if e != nil || hbObj(data) == nil {
			return nil, hbErr("json_invalid")
		}
		rel, e := filepath.Rel(root, f.path)
		if e != nil {
			return nil, e
		}
		rel = filepath.ToSlash(rel)
		v["path"], v["role"], v["session"] = rel, f.role, f.session
		if f.role == "history" {
			v["layout_fingerprint"] = hbObj(data)["layout_fingerprint"]
			slots := []string{}
			for i, x := range hbArray(hbObj(data)["workspaces"]) {
				for j, y := range hbArray(hbObj(x)["tabs"]) {
					for _, k := range keys(hbObj(hbObj(y)["panes"])) {
						slots = append(slots, fmt.Sprintf("workspaces/%d/tabs/%d/panes/%s", i, j, k))
					}
				}
			}
			history = append(history, doc{"source": v, "slots": slots})
		} else {
			fp, e := herdr.Fingerprint(b)
			if e != nil {
				return nil, e
			}
			v["layout_fingerprint"] = fp
			selected, e := p.panes(hbObj(data), f, rel, engine, id, stores)
			if e != nil {
				return nil, e
			}
			k := [2]string{f.session, fp}
			if prior, ok := byFP[k]; ok && !same(prior, selected) {
				return nil, hbErr("history_provenance_ambiguous")
			}
			byFP[k] = selected
		}
		output = append(output, v)
	}
	for _, item := range history {
		source := hbObj(item["source"])
		match, ok := byFP[[2]string{str(source["session"]), str(source["layout_fingerprint"])}]
		if !ok {
			return nil, hbErr("history_provenance_unverified")
		}
		selected := []string{}
		slots := item["slots"].([]string)
		for _, s := range slots {
			if match[s] {
				selected = append(selected, s)
			}
		}
		source["selected_pane_slots"] = selected
		source["unselected_pane_slot_count"] = len(slots) - len(selected)
	}
	if len(p.storeRoots) > 1 {
		return nil, hbErr("record_id_ambiguous_across_stores")
	}
	bins := []doc{}
	binSeen := map[string]bool{}
	for _, x := range hbArray(m["runtime_binaries"]) {
		path := str(x)
		v, _, err := hbFile(path, 256<<20, false)
		if err != nil {
			return nil, hbErr("bound_runtime_unverified")
		}
		key := canonical(v["identity"])
		if binSeen[key] {
			return nil, hbErr("binding_runtime_duplicate")
		}
		binSeen[key] = true
		v["path"] = path
		bins = append(bins, v)
	}
	dirs, endpoints, e := hbNamespace(root, files, stores)
	if e != nil {
		return nil, e
	}
	return doc{"profile_root": root, "profile_identity": rid, "native_stores": storeList, "runtime_binaries": bins, "session_endpoints": endpoints,
		"directory_membership": dirs, "files": output, "selected_panes": p.selected, "unselected_pane_count": len(p.other), "unselected_pane_projection_sha256": hash(p.other)}, nil
}
