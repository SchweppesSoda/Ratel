package frontrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/connection"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
)

func offlineClient(client string) bool { return client == "t3code" || client == "paseo" }

func discoveryConfig(client, root string) (doc, error) {
	path := filepath.Join(root, "config.json")
	if client == "t3code" {
		path = filepath.Join(root, "userdata", "settings.json")
	}
	v := hostfs.NewProbe().Inspect(path, "provider configuration", "file")
	if v.Status == "missing" {
		return doc{"path": path, "missing": true}, nil
	}
	if v.Info == nil || v.Info.Size() > 1<<20 {
		return nil, errors.New("binding_discovery_config_unverified")
	}
	return boundFile(path)
}

func bindingForPreview(client string, o options) (*explicitManifest, error) {
	if len(o["t3code_bindings"])+len(o["paseo_bindings"]) != 0 {
		return loadExplicit(client, o)
	}
	roots, e := profiles(client, o)
	if e != nil {
		return nil, e
	}
	if len(roots) != 1 {
		return nil, errors.New("automatic_binding_requires_one_profile")
	}
	config, e := discoveryConfig(client, roots[0])
	if e != nil {
		return nil, e
	}
	var v any
	var rc int
	if client == "t3code" {
		v, rc = t3binding.Run(options{"t3code_root": roots})
	} else {
		v, rc = connection.PaseoCleanup(roots[0], "")
	}
	d := obj(v)
	if rc != 0 {
		reason := text(d["code"])
		if bs, ok := d["blockers"].([]doc); ok && len(bs) > 0 {
			reason = text(bs[0]["blocker_code"])
		}
		return nil, errors.New(client + "_binding_discovery_unverified " + reason)
	}
	data, e := json.Marshal(d["binding_manifest"])
	if e != nil {
		return nil, e
	}
	m, e := parseExplicit(client, o, "", data)
	if e != nil {
		return nil, e
	}
	m.discoveryConfig = config
	return m, m.check()
}

func boundFile(path string) (doc, error) {
	id, ok := fileIdentity(path, "file")
	if !ok {
		return nil, errors.New("binding_file_identity_unverified")
	}
	info := hostfs.NewProbe().Inspect(path, "bound file", "file").Info
	h := sha256.New()
	if info == nil {
		return nil, errors.New("binding_file_identity_unverified")
	}
	if err := hostfs.CopyVerified(path, info, 512<<20, h); err != nil {
		return nil, err
	}
	end, ok := fileIdentity(path, "file")
	if !ok || !slicesEqualID(id, end) {
		return nil, errors.New("binding_file_changed")
	}
	return doc{"path": path, "identity": id, "sha256": hex.EncodeToString(h.Sum(nil))}, nil
}

func (m *explicitManifest) frontendWitness() (doc, error) {
	files := map[string]bool{m.ownerPath: true}
	if m.path != "" {
		files[m.path] = true
	}
	for _, bin := range m.runtimes {
		files[bin] = true
	}
	if m.client == "t3code" {
		db := filepath.Join(m.root, "userdata", "statev2.sqlite")
		files[db] = true
		for _, suffix := range []string{"-wal", "-journal"} {
			v := hostfs.NewProbe().Inspect(db+suffix, "bound database sidecar", "file")
			if v.Info != nil {
				files[db+suffix] = true
			} else if v.Status != "missing" {
				return nil, errors.New("binding_database_sidecar_unverified")
			}
		}
	} else {
		list, e := paseo.BoundRegistry(m.root)
		if e != nil {
			return nil, e
		}
		for _, r := range list {
			files[r.SourcePath] = true
		}
	}
	witness := []doc{}
	for _, p := range sorted(files) {
		v, e := boundFile(p)
		if e != nil {
			return nil, e
		}
		witness = append(witness, v)
	}
	roots := map[string]bool{m.root: true}
	for _, p := range m.desktops {
		roots[p] = true
	}
	for _, s := range m.stores {
		roots[s.root] = true
		if s.agent != "" {
			roots[s.agent] = true
		}
	}
	dirs := []doc{}
	for _, p := range sorted(roots) {
		id, ok := fileIdentity(p, "dir")
		if !ok {
			return nil, errors.New("binding_directory_identity_unverified")
		}
		dirs = append(dirs, doc{"path": p, "identity": id})
	}
	out := doc{"files": witness, "directories": dirs, "owner": m.owner, "manifest_sha256": m.digest}
	if m.discoveryConfig != nil {
		out["discovery_config"] = m.discoveryConfig
	}
	return out, nil
}

func boundScopes(client string, opts options, m *explicitManifest) ([]doc, []doc) {
	fail := func(msg string) ([]doc, []doc) {
		return nil, []doc{previewBlock(client+"_bound_selection_unverified", msg)}
	}
	if m == nil {
		var e error
		m, e = bindingForPreview(client, opts)
		if e != nil {
			return fail(e.Error())
		}
	}
	if len(m.agy.rows) != 0 {
		return fail("binding_antigravity_read_only")
	}
	if m.schema == t3Retired {
		return nil, []doc{retiredT3Block(m, opts)}
	}
	value, rc := runWithBinding([]string{"records"}, opts, m)
	d, _ := value.(doc)
	if rc != 0 {
		return fail("The bound records selection could not be reproduced.")
	}
	rows, _ := d["targets"].([]doc)
	if len(rows) == 0 {
		return fail("The bound selection has no matching records.")
	}
	witness, e := m.frontendWitness()
	if e != nil {
		return fail(e.Error())
	}
	cache := map[explicitStore]map[string]bool{}
	out := []doc{}
	for _, row := range rows {
		id := text(row["record_id"])
		s, ok := m.stores[id]
		if !ok {
			return fail("Unbound frontend record.")
		}
		ids, found := cache[s]
		if !found {
			switch s.engine {
			case "codex":
				ids, e = native.BindingIDs(s.root)
			default:
				var recs []doc
				recs, e = records.BindingHandles(s.engine, s.root, s.agent)
				ids = map[string]bool{}
				for _, r := range recs {
					ids[text(r["record_id"])] = true
				}
			}
			if e != nil {
				return fail(e.Error())
			}
			cache[s] = ids
		}
		refs, _ := row["references"].([]doc)
		targets := []doc{}
		seen := map[string]bool{}
		for _, r := range refs {
			n := text(r["native_id"])
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			targets = append(targets, doc{"record_id": n, "present": ids[n], "record_key": r["native_record"]})
		}
		summary := doc{"root": m.root, "record_id": id, "native_root": s.root, "engine": s.engine, "native_targets": targets, "bound_references": refs,
			"native_member_count": len(ids), "native_member_ids_sha256": sha(python(sorted(ids), true))}
		out = append(out, summary)
	}
	// The complete frontend and declared owner set is shared by all selections.
	out[0]["frontend_witness"] = witness
	return out, nil
}
