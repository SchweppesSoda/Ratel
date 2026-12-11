package native

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/herdr"
	"github.com/SchweppesSoda/Ratel/internal/herdrrecords"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type hbJointFile struct {
	herdrFile
	meta doc
	data doc
	next []byte
}

// Resolve a pane only if every current and restorable instance of its
// locator identifies the same native record.
func hbTarget(files []hbJointFile, selector, engine string) (string, error) {
	if IsThreadID(selector) {
		return selector, nil
	}
	locator := strings.TrimPrefix(selector, "herdr:")
	var target string
	for _, f := range files {
		if f.role != "snapshot" {
			continue
		}
		for wi, x := range hbArray(f.data["workspaces"]) {
			for ti, y := range hbArray(hbObj(x)["tabs"]) {
				for key, v := range hbObj(hbObj(y)["panes"]) {
					if fmt.Sprintf("%s/workspaces/%d/tabs/%d/panes/%s", f.session, wi, ti, key) != locator {
						continue
					}
					s := hbObj(hbObj(v)["agent_session"])
					id := str(s["value"])
					if s["agent"] != engine || !IsThreadID(id) || target != "" && target != id {
						return "", hbErr("selector_ambiguous")
					}
					target = id
				}
			}
		}
	}
	if target == "" {
		return "", hbErr("selector_not_found")
	}
	return target, nil
}

func hbLoadFiles(root string, sources []herdrFile) ([]hbJointFile, error) {
	files := make([]hbJointFile, 0, len(sources))
	budget := int64(128 << 20)
	for _, s := range sources {
		rel, e := filepath.Rel(root, s.path)
		if e != nil || !filepath.IsLocal(rel) {
			return nil, hbErr("invalid_source_path")
		}
		meta, raw, e := hbFile(s.path, min(budget, 16<<20), true)
		if e != nil {
			return nil, e
		}
		budget -= int64(len(raw))
		value, e := hostfs.DecodeJSON(raw)
		if e != nil || hbObj(value) == nil {
			return nil, hbErr("json_invalid")
		}
		meta["path"], meta["role"], meta["session"] = filepath.ToSlash(rel), s.role, s.session
		if s.role == "snapshot" {
			fp, e := herdr.Fingerprint(raw)
			if e != nil {
				return nil, e
			}
			meta["layout_fingerprint"] = fp
		} else {
			meta["layout_fingerprint"] = hbObj(value)["layout_fingerprint"]
		}
		files = append(files, hbJointFile{s, meta, hbObj(value), nil})
	}
	return files, nil
}

func hbTransform(files []hbJointFile, stores map[[2]string]hbStore, target, selector, engine string) (doc, error) {
	projection := hbProjection{[]doc{}, []doc{}, map[string]bool{}}
	versions := map[[2]string]hbLayout{}
	for i := range files {
		f := &files[i]
		if f.role == "history" {
			continue
		}
		selected, e := projection.panes(f.data, f.herdrFile, str(f.meta["path"]), engine, target, stores)
		if e != nil {
			return nil, e
		}
		fp := str(f.meta["layout_fingerprint"])
		layout, next, e := hbPruneSnapshot(f.data, selected, fp)
		if e != nil {
			return nil, e
		}
		key := [2]string{f.session, fp}
		if prior, ok := versions[key]; ok && !same(prior, layout) {
			return nil, hbErr("history_provenance_ambiguous")
		}
		versions[key] = layout
		f.next = next
		f.meta["after_layout_fingerprint"] = layout.after
	}
	if len(projection.selected) == 0 || len(projection.storeRoots) != 1 {
		return nil, hbErr("bound_record_not_observed")
	}
	// A native-ID selection explicitly covers its entire listed closure.
	// A pane selector must not silently include a different live pane.
	for _, ref := range projection.selected {
		name := str(ref["session"]) + "/" + str(ref["locator"])
		if selector != target && filepath.Base(str(ref["source"])) == "session.json" && name != strings.TrimPrefix(selector, "herdr:") {
			return nil, hbErr("another_current_pane_references_target")
		}
		delete(ref, "native_catalog_present") // The native child proves catalog membership.
	}
	for _, ref := range projection.other {
		if strings.EqualFold(str(ref["record_id"]), target) {
			return nil, hbErr("shared_native_handle")
		}
	}
	for i := range files {
		f := &files[i]
		if f.role == "history" {
			layout, ok := versions[[2]string{f.session, str(f.meta["layout_fingerprint"])}]
			if !ok {
				return nil, hbErr("history_provenance_unverified")
			}
			next, e := hbPruneHistory(f.data, layout)
			if e != nil {
				return nil, e
			}
			f.next = next
			f.meta["after_layout_fingerprint"] = layout.after
		}
		f.meta["after_sha256"], f.meta["after_size"] = f.meta["sha256"], f.meta["size"]
		if f.next != nil {
			f.meta["after_sha256"], f.meta["after_size"] = sha(f.next), len(f.next)
		}
		f.data = nil
	}
	return doc{"selected_panes": projection.selected, "unselected_pane_count": len(projection.other), "unselected_pane_projection_sha256": hash(projection.other)}, nil
}

func hbSeparate(a, b string) bool {
	rel, e := filepath.Rel(legacy.PathSpelling(a), legacy.PathSpelling(b))
	return e != nil || !filepath.IsLocal(rel)
}

// The manifest is embedded in the reviewed plan. A later process must not
// consult a mutable input file to choose a store or a runtime.
func hbJointScope(m doc, binary, engine string) (doc, map[[2]string]hbStore, []herdrFile, error) {
	if _, set := os.LookupEnv("HERDR_SOCKET_PATH"); set {
		return nil, nil, nil, hbErr("custom_socket_namespace_unqualified")
	}
	rawRoot := str(m["profile_root"])
	if _, e := localDir(rawRoot); e != nil {
		return nil, nil, nil, e
	}
	root, e := legacy.PhysicalPath(rawRoot)
	if e != nil || filepath.Dir(root) == root {
		return nil, nil, nil, hbErr("profile_unverified")
	}
	stores := map[[2]string]hbStore{}
	native, agent := "", ""
	var nativeID []any
	for _, x := range hbArray(m["native_stores"]) {
		b := hbObj(x)
		path := str(b["root"])
		id, e := hbDirID(path)
		if e != nil || b["engine"] != engine || engine != "pi" && b["agent_dir"] != nil {
			return nil, nil, nil, hbErr("matching_provider_binding_required")
		}
		if engine == "pi" {
			p, err := legacy.PhysicalPath(str(b["agent_dir"]))
			if err != nil || p == "" || agent != "" && agent != p || !hbSeparate(root, p) || !hbSeparate(p, root) {
				return nil, nil, nil, hbErr("pi_agent_unverified")
			}
			agent = p
		}
		resolved, e := legacy.PhysicalPath(path)
		if e != nil || native != "" && native != resolved || !hbSeparate(root, resolved) || !hbSeparate(resolved, root) {
			return nil, nil, nil, hbErr("native_root_ambiguous")
		}
		if v, ok := b["codex_binary"]; ok && (engine != "codex" || !hbPathEqual(str(v), binary)) {
			return nil, nil, nil, hbErr("codex_binary_mismatch")
		}
		native, nativeID = resolved, id
		stores[[2]string{str(b["session"]), engine}] = hbStore{binding: b, witness: doc{"root_identity": id}}
	}
	if native == "" || hostfs.Local(binary) == "" || !hbSeparate(root, binary) || !hbSeparate(native, binary) {
		return nil, nil, nil, hbErr("independent_native_runtime_required")
	}
	bins := []doc{}
	seen := map[string]bool{}
	for _, x := range hbArray(m["runtime_binaries"]) {
		path := str(x)
		v, _, e := hbFile(path, 256<<20, false)
		if e != nil || seen[canonical(v["identity"])] || hbPathEqual(path, binary) || !hbSeparate(root, path) || !hbSeparate(native, path) {
			return nil, nil, nil, hbErr("bound_runtime_unverified")
		}
		seen[canonical(v["identity"])] = true
		v["path"] = path
		bins = append(bins, v)
	}
	files, e := herdrFiles(root)
	if e != nil {
		return nil, nil, nil, e
	}
	dirs, endpoints, e := hbNamespace(rawRoot, files, stores)
	if e != nil {
		return nil, nil, nil, e
	}
	for _, item := range endpoints {
		if item["absent"] == true {
			continue
		}
		raw, e := body(filepath.Join(root, str(item["marker"])), 128)
		pid, ok := herdrrecords.MarkerPID(raw)
		if e != nil || !ok || sha(raw) != hbObj(item["file"])["sha256"] {
			return nil, nil, nil, hbErr("runtime_marker_unverified")
		}
		item["pid"] = pid
	}
	approved := []doc{}
	for _, dir := range []string{filepath.Dir(root), root} {
		id, e := hbDirID(dir)
		if e != nil {
			return nil, nil, nil, e
		}
		approved = append(approved, doc{"path": dir, "identity": id})
	}
	proof := doc{"profile": root, "profile_identity": approved[1]["identity"], "native_root": native, "native_root_identity": nativeID,
		engine + "_bin": binary, "binding_manifest": m, "runtime_binaries": bins, "session_endpoints": endpoints,
		"directory_membership": dirs, "approved_directory_metadata": approved}
	if engine != "codex" {
		proof["engine"] = engine
	}
	if engine == "pi" {
		image, _, err := hbFile(binary, 256<<20, false)
		if err != nil {
			return nil, nil, nil, err
		}
		image["path"] = binary
		proof["runtime_binaries"] = append(bins, image)
		proof["pi_agent_dir"], proof["pi_session_dir"], proof["objects"] = agent, native, doc{binary: image}
	}
	return proof, stores, files, nil
}

func hbBefore(m doc, binary, selector, engine string) (doc, []hbJointFile, error) {
	f, stores, sources, e := hbJointScope(m, binary, engine)
	if e != nil {
		return nil, nil, e
	}
	files, e := hbLoadFiles(str(f["profile"]), sources)
	if e != nil {
		return nil, nil, e
	}
	id, e := hbTarget(files, selector, engine)
	if e != nil {
		return nil, nil, e
	}
	if engine == "pi" {
		if e = hbPiHandles(f, stores, id); e != nil {
			return nil, nil, e
		}
	}
	impact, e := hbTransform(files, stores, id, selector, engine)
	if e != nil {
		return nil, nil, e
	}
	list := make([]doc, 0, len(files))
	for _, file := range files {
		list = append(list, file.meta)
	}
	f["files"], f["references"] = list, impact
	f["native_ids"], f["record_ids"] = []string{id}, []string{selector}
	f["actions"] = []doc{{"kind": "delete_herdr_frontend", "action_id": "herdr:" + hash(f)[:24], "thread_id": id, "snapshot_fingerprint": hash(f)}}
	return f, files, nil
}

// HerdrJointPlan requires explicit ownership for every persisted agent pane.
func HerdrJointPlan(o options) (doc, error) {
	engine := val(o, "engine")
	if val(o, "client") != "herdr" || (engine != "codex" && engine != "claude" && engine != "pi") || len(o["record_id"]) != 1 || hostfs.Local(val(o, "herdr_bindings")) == "" {
		return nil, hbErr("exact_provider_binding_required")
	}
	raw, e := body(val(o, "herdr_bindings"), 1<<20)
	if e != nil {
		return nil, e
	}
	m, e := parseHerdrManifest(raw)
	if e != nil {
		return nil, e
	}
	if root := val(o, "herdr_root"); root != "" && root != m["profile_root"] {
		return nil, hbErr("profile_locator_mismatch")
	}
	f, _, e := hbBefore(m, hostfs.Local(val(o, engine+"_bin")), val(o, "record_id"), engine)
	if e != nil {
		return nil, e
	}
	again, _, e := hbBefore(m, hostfs.Local(val(o, engine+"_bin")), val(o, "record_id"), engine)
	if e != nil || !hbEqual(f, again) {
		return nil, hbErr("bound_projection_changed")
	}
	return f, nil
}
