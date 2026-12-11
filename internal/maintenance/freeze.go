package maintenance

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

type capture struct {
	bundles *bundleScan
	files   map[string]object
	deps    map[string][]string
}

func (r *review) read(rel string, limit int64) ([]byte, error) {
	if r.proofs == nil {
		return read(r.p.root, rel, limit)
	}
	return r.readPrefix(rel, limit, limit)
}

func (r *review) readPrefix(rel string, limit, keep int64) ([]byte, error) {
	proof, b, e := fileProof(r.p.root, rel, limit, keep)
	if e != nil {
		return nil, e
	}
	if r.proofs != nil {
		old := r.proofs.files[rel]
		if old != nil && !reflect.DeepEqual(old, proof) {
			return nil, errors.New("maintenance_qualification_changed")
		}
		r.proofs.files[rel] = proof
	}
	return b, nil
}

// Hash the entire pinned input, while retaining only the bytes needed by its
// specific format parser. Bodies do not enter any plan, receipt or event.
func fileProof(root, rel string, limit, keep int64) (object, []byte, error) {
	path, e := checked(root, rel)
	if e != nil {
		return nil, nil, e
	}
	i, id, e := plain(path)
	if e != nil {
		return nil, nil, e
	}
	if !i.Mode().IsRegular() || i.Size() > limit {
		return nil, nil, errors.New("client_file_budget_exceeded")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, nil, e
	}
	defer f.Close()
	same := func(st os.FileInfo) bool {
		return st.Mode().IsRegular() && os.SameFile(i, st) && i.Size() == st.Size() && i.ModTime().Equal(st.ModTime()) && permissions(i) == permissions(st)
	}
	opened, e := f.Stat()
	if e != nil || !same(opened) {
		return nil, nil, errFrozen
	}
	hash := sha256.New()
	var prefix bytes.Buffer
	if i.Size() > 0 {
		r := io.TeeReader(io.LimitReader(f, limit+1), hash)
		size, e := io.CopyN(&prefix, r, min(i.Size(), keep))
		if e != nil {
			return nil, nil, e
		}
		rest, e := io.Copy(io.Discard, r)
		if e != nil {
			return nil, nil, e
		}
		if size+rest != i.Size() {
			return nil, nil, errFrozen
		}
	}
	end, e := f.Stat()
	if e != nil || !same(end) {
		return nil, nil, errFrozen
	}
	path, e = checked(root, rel)
	if e != nil {
		return nil, nil, e
	}
	final, key, e := plain(path)
	if e != nil || !same(final) || keyOf(id) != keyOf(key) {
		return nil, nil, errFrozen
	}
	return object{"path": rel, "identity": jsonID(id), "size": i.Size(), "mode": permissions(i), "mtime_ns": i.ModTime().UnixNano(), "sha256": hex.EncodeToString(hash.Sum(nil))}, prefix.Bytes(), nil
}

func freezeUnit(root, rel string) (object, error) {
	start, e := snapshot(root, rel)
	if e != nil {
		return nil, e
	}
	files := []object{}
	var total int64
	for _, known := range start["files"].([]object) {
		f, _, e := fileProof(root, known["path"].(string), byteBudget-total, 0)
		if e != nil {
			return nil, e
		}
		for k, v := range known {
			if !reflect.DeepEqual(f[k], v) {
				return nil, errors.New("client_file_tree_changed")
			}
		}
		total += f["size"].(int64)
		files = append(files, f)
	}
	final, e := snapshot(root, rel)
	if e != nil || !reflect.DeepEqual(start, final) {
		return nil, errors.New("client_file_tree_changed")
	}
	return object{"kind": "remove", "path": rel, "directories": start["directories"], "files": files}, nil
}

const writerName = "client-artifact-maintenance"
const mutationKind = "cleanup_client_artifacts"

type preparedProfile struct {
	report      object
	changes     []object
	allocations object
	retained    []object
	total       int64
	approved    int
	estimated   any
}

func frozenProfile(p profile, cats []string, cutoff int64, opts map[string][]string) (*preparedProfile, error) {
	if !isBundle(p, cats) && (len(opts["consumer_root"]) > 0 || len(cats) == 1 && cats[0] == bundleCategory) {
		return nil, errors.New("bundle_cindy_shared_system_skills_root_required")
	}
	c := &capture{files: map[string]object{}, deps: map[string][]string{}}
	report, e := inspectWithProofs(p, cats, cutoff, opts, c)
	if e != nil {
		return nil, e
	}
	if path := last(opts, "runtime_review"); path != "" {
		if e = qualifyReviewedHelpers(p, report, path, c); e != nil {
			return nil, e
		}
	}
	out := &preparedProfile{report: report, changes: []object{}, allocations: object{}, retained: []object{}}
	pathSet := map[string]bool{}
	dependencies := map[string]object{}
	estimated := int64(0)
	known := true
	if c.bundles != nil {
		b := c.bundles.evidence
		m := mapValue(b["manifest"])
		dependencies[value(m["path"])] = m
		for _, proof := range maps(mapValue(b["active"])["files"]) {
			dependencies[value(proof["path"])] = proof
		}
	}
	for _, r := range report["observations"].([]object) {
		if r["decision"] != "eligible_for_plan" {
			out.retained = append(out.retained, r)
			continue
		}
		rel := r["path"].(string)
		reason := r["reason"].(string)
		var unit object
		if r["category"] == bundleCategory && c.bundles != nil {
			unit = c.bundles.eligible[rel]
			if unit == nil {
				return nil, errors.New("bundle_tree_changed")
			}
		} else {
			unit, e = freezeUnit(p.root, rel)
		}
		if e != nil {
			return nil, e
		}
		files := unit["files"].([]object)
		dirs := unit["directories"].([]object)
		switch reason {
		case wbDiscardGroup:
			if e := wbFreezeGroup(p.root, report, c, files, dirs); e != nil {
				return nil, e
			}
		case "verified_unreferenced_installed_bundle":
			if c.bundles == nil || c.bundles.eligible[rel] == nil {
				return nil, errors.New("bundle_tree_changed")
			}
		case "qualified_chromium_blockfile_cache":
			if len(dirs) != 1 || len(files) == 0 || c.files[rel+"/index"] == nil {
				return nil, errors.New("maintenance_qualification_changed")
			}
			for _, f := range files {
				if !blockName.MatchString(strings.TrimPrefix(f["path"].(string), rel+"/")) {
					return nil, errors.New("maintenance_qualification_membership_changed")
				}
			}
		case "qualified_chromium_simple_code_cache":
			for _, f := range files {
				if c.files[f["path"].(string)] == nil {
					return nil, errors.New("maintenance_qualification_changed")
				}
			}
		case "orphan_atomic_fallback_generation":
			c.deps[rel] = []string{".codex-global-state.json", ".codex-global-state.json.bak"}
			fallthrough
		case wbQualified, "ai_reviewed_retirement", "qualified_discovery_catalog_past_retention", "qualified_usage_scan_cache_past_retention", "closed_rotated_diagnostics_past_explicit_retention", "closed_t3_diagnostic_sink_past_explicit_retention":
			if len(files) != 1 || len(dirs) != 0 || c.files[rel] == nil {
				return nil, errors.New("maintenance_qualification_changed")
			}
		case "unselected_electron_updater_temporary_download":
			if len(files) != 1 || len(dirs) != 0 || len(c.deps[rel]) == 0 {
				return nil, errors.New("maintenance_dependency_changed")
			}
		default:
			return nil, errors.New("maintenance_qualification_not_available_for_plan")
		}
		for _, dep := range c.deps[rel] {
			proof := c.files[dep]
			if proof == nil {
				return nil, errors.New("maintenance_dependency_changed")
			}
			dependencies[dep] = proof
		}
		for _, f := range files {
			s := f["path"].(string)
			if pathSet[s] {
				return nil, errors.New("maintenance_overlapping_scope")
			}
			pathSet[s] = true
			if proof := c.files[s]; proof != nil && !reflect.DeepEqual(proof, f) {
				return nil, errors.New("maintenance_qualification_changed")
			}
			out.total += f["size"].(int64)
			out.approved++
			full, e := checked(p.root, s)
			if e != nil {
				return nil, e
			}
			i, id, e := plain(full)
			if e != nil || !reflect.DeepEqual(f["identity"], jsonID(id)) {
				return nil, errFrozen
			}
			alloc := allocation(full, i, id)
			out.allocations[s] = alloc
			if alloc == nil {
				known = false
			} else {
				estimated += *alloc
			}
		}
		out.changes = append(out.changes, object{"category": r["category"], "evidence": unit})
	}
	depNames := []string{}
	for s := range dependencies {
		if pathSet[s] {
			// A qualified payment log may itself be selected alongside its
			// sequence counter. Its own removal proof already pins the file.
			if p.client == "workbuddy" && wbPayment.MatchString(s) && strings.HasSuffix(s, ".xlog") {
				continue
			}
			return nil, errors.New("maintenance_overlapping_scope")
		}
		depNames = append(depNames, s)
	}
	sort.Strings(depNames)
	deps := []object{}
	for _, s := range depNames {
		deps = append(deps, dependencies[s])
	}
	out.report["changes"] = out.changes
	out.report["dependencies"] = deps
	if known {
		out.estimated = estimated
	}
	return out, nil
}
func newID() (string, error) {
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		return "", e
	}
	id[6] = id[6]&15 | 0x40
	id[8] = id[8]&63 | 0x80
	return "maintenance-" + hex.EncodeToString(id[:]), nil
}
func implementation() (object, error) {
	p, e := os.Executable()
	if e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return nil, e
	}
	return object{"ratel": fmt.Sprintf("%x", h.Sum(nil))}, nil
}
func selectedRoot(client, root string, cats []string) (string, error) {
	if root != "" {
		return checkedRoot(root)
	}
	ps, e := defaultProfiles([]string{client}, cats)
	if e != nil {
		return "", e
	}
	if client == "cindy" && len(cats) == 1 && cats[0] == "skill-bundles" {
		for _, p := range ps {
			if filepath.Base(p.root) == "shared-system-skills" {
				return checkedRoot(p.root)
			}
		}
		return "", os.ErrNotExist
	}
	seen := map[fileKey]string{}
	for _, p := range ps {
		if p.client != client || p.discoveryError != "" {
			continue
		}
		root, e := checkedRoot(p.root)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return "", e
		}
		_, id, e := plain(root)
		if e != nil {
			return "", e
		}
		seen[keyOf(id)] = root
	}
	if len(seen) != 1 {
		return "", errors.New("maintenance_multiple_or_unobserved_profiles_use_inventory_and_root")
	}
	for _, s := range seen {
		return s, nil
	}
	return "", errFrozen
}
