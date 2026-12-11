package magpie

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	mc "github.com/SchweppesSoda/Ratel/internal/magpiecompanion"
	"golang.org/x/sys/windows"
)

func digest(v any) string {
	raw, _ := legacy.CanonicalJSON(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func fileProof(p string) (doc, error) {
	info := hostfs.NewProbe().Inspect(p, "Magpie binding", "file").Info
	if info == nil {
		return nil, blocked("file_unqualified")
	}
	id, ok := hostfs.Identity(p, info)
	h := sha256.New()
	if !ok || id.Links != 1 || hostfs.CopyVerified(p, info, 512<<20, h) != nil {
		return nil, blocked("file_unqualified")
	}
	return doc{"device": id.Device, "file_id": id.File, "sha256": hex.EncodeToString(h.Sum(nil))}, nil
}

func recordsFor(profile doc, expected []mc.Record, paths []string, initial bool) ([]mc.Record, error) {
	supplied := items(profile["records"])
	if len(supplied) != len(expected) {
		return nil, blocked("native_binding_scope_mismatch")
	}
	records := make([]mc.Record, 0, len(expected))
	if initial {
		summary, _, e := source(filepath.Join(scalar(profile["cache_root"]), "sessions.json"), true)
		if e != nil {
			return nil, e
		}
		usage, _, e := source(filepath.Join(scalar(profile["config_root"]), "usage.jsonl"), true)
		if e != nil {
			return nil, e
		}
		if e = bindKeys(expected, paths, summary, usage); e != nil {
			return nil, e
		}
	}
	for _, v := range supplied {
		r := object(v)
		row := mc.Record{Engine: scalar(r["engine"]), Root: scalar(r["root"]), ID: scalar(r["id"])}
		if len(r) != 4 || row.Engine != "codex" || !path(row.Root) || !name(row.ID) {
			return nil, blocked("invalid_native_binding")
		}
		for _, value := range items(r["gateway_keys"]) {
			k := object(value)
			if len(k) != 2 || !name(scalar(k["agent"])) || !name(scalar(k["id"])) {
				return nil, blocked("invalid_gateway_key")
			}
			row.GatewayKeys = append(row.GatewayKeys, mc.Key{Agent: scalar(k["agent"]), ID: scalar(k["id"])})
		}
		index := slices.IndexFunc(expected, func(e mc.Record) bool {
			return e.Engine == row.Engine && e.ID == row.ID && legacy.PathSpelling(e.Root) == legacy.PathSpelling(row.Root)
		})
		if index < 0 {
			return nil, blocked("native_binding_scope_mismatch")
		}
		if initial {
			want := expected[index].GatewayKeys
			if len(row.GatewayKeys) != len(want) {
				return nil, blocked("gateway_native_mapping_unproven")
			}
			for _, k := range want {
				if !slices.Contains(row.GatewayKeys, k) {
					return nil, blocked("gateway_native_mapping_unproven")
				}
			}
		}
		expected = slices.Delete(expected, index, index+1)
		records = append(records, row)
	}
	return records, nil
}

// FreezeCompanion accepts only a reviewed binding that covers the complete
// provider tree. Independent profiles have their own before/after proofs.
func FreezeCompanion(binding string, native doc, frontend string, outputs []string) (doc, error) {
	if !path(binding) {
		return nil, blocked("absolute_local_path_required")
	}
	raw, w, err := source(binding, false)
	if err != nil {
		return nil, err
	}
	decoded, err := hostfs.DecodeJSON(raw)
	m := object(decoded)
	profiles := items(m["profiles"])
	if err != nil || len(m) != 2 || m["schema_version"] != "lam.magpie-bindings.v1" || len(profiles) == 0 || len(profiles) > 32 {
		return nil, blocked("bindings_invalid")
	}
	files := doc{binding: doc{"device": w.id.Device, "file_id": w.id.File, "sha256": hex.EncodeToString(w.digest[:])}}
	roots := []string{frontend}
	counts := map[string]int{}
	proof := []doc{}
	changes := 0
	for _, v := range profiles {
		p := object(v)
		cfg, cache := scalar(p["config_root"]), scalar(p["cache_root"])
		if len(p) != 4 || !path(cfg) || !path(cache) || len(items(p["runtime_binaries"])) == 0 || within(cfg, cache) {
			return nil, blocked("profile_invalid")
		}
		rows, paths, e := nativeTargets(native)
		if e != nil {
			return nil, e
		}
		for _, root := range []string{cfg, cache} {
			real, e := legacy.PhysicalPath(root)
			if e != nil || real != root {
				return nil, blocked("profile_identity_unqualified")
			}
			for _, prior := range roots {
				if within(root, prior) || within(prior, root) {
					return nil, blocked("overlapping_profiles")
				}
			}
			for _, r := range rows {
				if within(root, r.Root) || within(r.Root, root) {
					return nil, blocked("overlapping_native_store")
				}
			}
			for _, dst := range outputs {
				if within(dst, root) {
					return nil, blocked("output_overlaps_profile")
				}
			}
		}
		roots = append(roots, cfg, cache)
		bins := map[string]bool{}
		for _, v := range items(p["runtime_binaries"]) {
			file := scalar(v)
			if !path(file) || !slices.Contains([]string{".exe", ".com"}, strings.ToLower(filepath.Ext(file))) || bins[legacy.PathSpelling(file)] {
				return nil, blocked("runtime_unqualified")
			}
			bins[legacy.PathSpelling(file)] = true
			files[file], e = fileProof(file)
			if e != nil {
				return nil, e
			}
		}
		for file := range bins {
			for _, ext := range []string{".exe", ".com"} {
				sibling := strings.TrimSuffix(file, filepath.Ext(file)) + ext
				if !bins[legacy.PathSpelling(sibling)] && hostfs.NewProbe().Entry(sibling).Status != "missing" {
					return nil, blocked("runtime_sibling_unbound")
				}
			}
			dir := filepath.Dir(file)
			marker := filepath.Join(dir, ".portable")
			if hostfs.NewProbe().Entry(marker).Status != "missing" {
				if legacy.PathSpelling(cfg) != legacy.PathSpelling(filepath.Join(dir, "data")) ||
					legacy.PathSpelling(cache) != legacy.PathSpelling(filepath.Join(dir, "data", "cache")) {
					return nil, blocked("portable_roots_mismatch")
				}
				files[marker], e = fileProof(marker)
				if e != nil {
					return nil, e
				}
			}
		}
		rows, e = recordsFor(p, rows, paths, true)
		if e != nil {
			return nil, e
		}
		stores, c, e := mc.Inspect(cfg, cache, rows, paths)
		if e != nil {
			return nil, e
		}
		for k, n := range c {
			counts[k] += n
		}
		for _, s := range stores {
			proof = append(proof, s.Proof())
			if s.Before != s.After {
				changes++
			}
		}
	}
	for _, root := range roots[1:] {
		for file := range files {
			if within(file, root) {
				return nil, blocked("runtime_or_binding_overlaps_store")
			}
		}
	}
	if changes == 0 {
		return nil, blocked("empty_companion_scope")
	}
	_, current, e := source(binding, false)
	if e != nil || current != w {
		return nil, blocked("bindings_changed")
	}
	result := doc{"schema_version": "ratel.magpie-companion.v1", "binding_path": binding, "bindings": m,
		"files": files, "stores": proof, "counts": counts}
	frozen, err := legacy.CanonicalJSON(result)
	if err != nil {
		return nil, err
	}
	value, err := hostfs.DecodeJSON(frozen)
	return object(value), err
}

// Fixed-order binary leases exclude a running Magpie and prevent a restart
// through any of the bound executables through the last store verification.
func HoldCompanion(evidence doc) (func(), error) {
	files := object(evidence["files"])
	paths := make([]string, 0, len(files))
	bound := map[string]bool{}
	for p := range files {
		paths = append(paths, p)
		bound[legacy.PathSpelling(p)] = true
	}
	slices.Sort(paths)
	var releases []func()
	closeAll := func() {
		for _, release := range releases {
			release()
		}
	}
	success := false
	defer func() {
		if !success {
			closeAll()
		}
	}()
	for _, p := range paths {
		release, err := hostfs.FenceDirectory(filepath.Dir(p))
		if err != nil {
			return nil, err
		}
		releases = append(releases, release)
		ptr, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return nil, err
		}
		access := uint32(windows.GENERIC_READ)
		if p != evidence["binding_path"] && !strings.EqualFold(filepath.Base(p), ".portable") {
			// A mapped image can outlive its loader's file handle. Request
			// write access to reject it, then read the approved bytes only.
			access |= windows.GENERIC_WRITE
			base := strings.TrimSuffix(p, filepath.Ext(p))
			for _, candidate := range []string{base + ".exe", base + ".com", filepath.Join(filepath.Dir(p), ".portable")} {
				if !bound[legacy.PathSpelling(candidate)] && hostfs.NewProbe().Entry(candidate).Status != "missing" {
					return nil, blocked("runtime_sibling_unbound")
				}
			}
		}
		h, err := windows.CreateFile(ptr, access, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return nil, blocked("runtime_or_binding_busy")
		}
		f := os.NewFile(uintptr(h), p)
		releases = append(releases, func() { f.Close() })
		id, ok := hostfs.OpenIdentity(f)
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(f, (512<<20)+1))
		got := doc{"device": id.Device, "file_id": id.File, "sha256": hex.EncodeToString(hash.Sum(nil))}
		if err != nil || n > 512<<20 || !ok || id.Links != 1 || hostfs.CheckStreams(f, false) != nil || digest(got) != digest(files[p]) {
			return nil, blocked("runtime_or_binding_changed")
		}
	}
	success = true
	return closeAll, nil
}

func inspectProfile(p, native doc) ([]*mc.Store, error) {
	rows, paths, e := nativeTargets(native)
	if e != nil {
		return nil, e
	}
	rows, e = recordsFor(p, rows, paths, false)
	if e != nil {
		return nil, e
	}
	stores, _, e := mc.Inspect(scalar(p["config_root"]), scalar(p["cache_root"]), rows, paths)
	return stores, e
}

func ChangedStores(evidence doc) []doc {
	var stores []doc
	for _, v := range items(evidence["stores"]) {
		s := object(v)
		if s["before_sha256"] != s["after_sha256"] {
			stores = append(stores, s)
		}
	}
	return stores
}

// Return one independently bound fact per store, including previous commits
// when a sibling store or its invocation failed. Verification never calls Stage.
func CompanionFacts(parent doc, apply bool) ([]doc, error) {
	evidence := object(parent["magpie_evidence"])
	profiles := items(object(evidence["bindings"])["profiles"])
	proofs := items(evidence["stores"])
	native := object(parent["native_plan"])
	if len(profiles) == 0 || len(proofs) != 2*len(profiles) {
		return nil, blocked("profile_evidence_invalid")
	}
	facts := []doc{}
	var problem error
	var snapshot []*mc.Store
	var scanErr error
	for i, entry := range proofs {
		want := object(entry)
		profile := object(profiles[i/2])
		if i%2 == 0 {
			snapshot = nil
		}
		current := func() (*mc.Store, error) {
			if apply || snapshot == nil {
				snapshot, scanErr = inspectProfile(profile, native)
			}
			if scanErr != nil {
				return nil, scanErr
			}
			st := snapshot[i%2]
			if st.Root != want["root"] {
				return nil, blocked("store_identity_changed")
			}
			return st, nil
		}
		verify := func() error {
			st, e := current()
			if e != nil {
				return e
			}
			if st.Before != want["after_sha256"] || st.Before != st.After {
				return blocked("final_state_changed")
			}
			return nil
		}
		if want["before_sha256"] == want["after_sha256"] {
			problem = errors.Join(problem, verify())
			continue
		}
		index := 2 + len(facts)
		var release func()
		stage := func(tx *hostfs.FileTransaction, start func() error) error {
			var e error
			release, e = hostfs.FenceDirectory(filepath.Dir(scalar(want["root"])))
			if e != nil {
				return e
			}
			st, e := current()
			if e != nil {
				return e
			}
			if digest(st.Proof()) != digest(want) {
				return blocked("store_changed")
			}
			return st.Stage(tx, start)
		}
		fact, e := legacy.CompanionStep(parent, index, items(want["approved_directory_metadata"]), apply && problem == nil, verify, nil, stage)
		if release != nil {
			release()
		}
		if e == nil && fact["goal_status"] == "ready" {
			st, check := current()
			if check != nil || digest(st.Proof()) != digest(want) {
				e = blocked("store_changed")
				fact["goal_status"] = "blocked"
			}
		}
		if e == nil && apply && fact["goal_status"] != "complete" {
			e = fmt.Errorf("Magpie batch %d is unconfirmed", index)
		}
		problem = errors.Join(problem, e)
		facts = append(facts, fact)
	}
	return facts, problem
}

func StoreAction(store doc) (string, string) {
	root := scalar(store["root"])
	h := sha256.Sum256([]byte(root))
	return "storage-" + hex.EncodeToString(h[:8]), "magpie:" + digest(store)
}
