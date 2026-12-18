package maintenance

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var partition = regexp.MustCompile("^[A-Za-z0-9_.-]{1,160}$")
var blockName = regexp.MustCompile("^(index|data_[0-9]+|f_[0-9a-f]{6,})$")
var denseName = regexp.MustCompile("^[0-9a-f]{16}_[01]$")

func prefixes(root, client string) ([]string, error) {
	initial := []string{""}
	if client == "cindy" {
		initial = append(initial, "EBWebView/", "EBWebView/Default/")
	}
	if client == "codex-desktop" {
		initial = []string{}
		for _, base := range []string{"", "web/Codex/", "Roaming/Codex/web/Codex/"} {
			for _, s := range []string{"", "Default/", "codex-browser-app/"} {
				initial = append(initial, base+s)
			}
		}
	}
	out := append([]string{}, initial...)
	for _, pre := range initial {
		ss, e := names(root, pre+"Partitions")
		if e != nil {
			return nil, e
		}
		for _, s := range ss {
			if partition.MatchString(s) {
				out = append(out, pre+"Partitions/"+s+"/")
			}
		}
	}
	return out, nil
}
func (r *review) cache(rel string, simple bool) (bool, error) {
	root := r.p.root
	ss, e := names(root, rel)
	if e != nil || len(ss) == 0 {
		return false, e
	}
	if !contains(ss, "index") {
		return false, errFrozen
	}
	if !simple {
		for _, s := range ss {
			if !blockName.MatchString(s) {
				return false, errFrozen
			}
		}
		b, e := r.read(rel+"/index", smallBudget)
		if e != nil {
			return false, e
		}
		if len(b) < 8 || binary.LittleEndian.Uint32(b) != 0xc103cac3 {
			return false, errFrozen
		}
		v := binary.LittleEndian.Uint32(b[4:])
		if v != 0x20000 && v != 0x20001 && v != 0x30000 {
			return false, errFrozen
		}
		for _, s := range ss {
			p, e := checked(root, rel+"/"+s)
			if e != nil {
				return false, e
			}
			i, _, e := plain(p)
			if e != nil {
				return false, e
			}
			if !i.Mode().IsRegular() {
				return false, errFrozen
			}
		}
		return true, nil
	}
	var total int64
	for _, s := range ss {
		name := rel + "/" + s
		switch s {
		case "index-dir":
			m, e := names(root, name)
			if e != nil {
				return false, e
			}
			if len(m) != 1 || m[0] != "the-real-index" {
				return false, errValue
			}
			name += "/the-real-index"
		case "index":
		default:
			if !denseName.MatchString(s) {
				return false, errValue
			}
		}
		b, e := r.read(name, byteBudget-total)
		if e != nil {
			return false, e
		}
		total += int64(len(b))
		le := binary.LittleEndian
		switch s {
		case "index":
			if len(b) != 24 || le.Uint64(b) != 0xfcfb6d1ba7725c30 || le.Uint32(b[8:]) != 9 || le.Uint64(b[12:]) != 0 || le.Uint32(b[20:]) != 0 {
				return false, errValue
			}
		case "index-dir":
			if len(b) < 36 || int(le.Uint32(b)) != len(b)-8 || le.Uint32(b[4:]) != crc32.ChecksumIEEE(b[8:]) || le.Uint64(b[8:]) != 0x656e74657220796f || le.Uint32(b[16:]) != 9 {
				return false, errValue
			}
		default:
			if len(b) < 48 || le.Uint64(b) != 0xfcfb6d1ba7725c30 || le.Uint32(b[8:]) != 5 || le.Uint32(b[12:]) == 0 || int64(le.Uint32(b[12:])) > int64(len(b)-48) || le.Uint64(b[len(b)-24:]) != 0xf4fa6f45970d41d8 {
				return false, errValue
			}
		}
	}
	return true, nil
}

type review struct {
	p                   profile
	cats                []string
	cutoff              int64
	rows                []object
	excluded, discard   []string
	selected, ancestors map[fileKey]bool
	proofs              *capture
}

func (r *review) identities(rel string) (fileKey, []fileKey, error) {
	var self fileKey
	chain := []fileKey{}
	p, e := checked(r.p.root, rel)
	if e != nil {
		return self, nil, e
	}
	for i := 0; p != r.p.root; i++ {
		info, e := os.Lstat(p)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return self, nil, e
		}
		if e == nil {
			if redirected(info) {
				return self, nil, errFrozen
			}
			id, ok := identity(p, info)
			if !ok {
				return self, nil, errFrozen
			}
			if i == 0 {
				self = id
			}
			chain = append(chain, id)
		}
		p = filepath.Dir(p)
	}
	return self, chain, nil
}
func (r *review) add(rel, cat, decision, reason string) {
	if decision == "eligible_for_plan" && len(r.excluded) > 0 {
		self, chain, e := r.identities(rel)
		if e != nil {
			decision = "unqualified"
			reason = "unreadable_linked_or_budgeted"
		} else {
			overlap := r.ancestors[self]
			for _, id := range chain {
				if r.selected[id] {
					overlap = true
				}
			}
			if overlap {
				decision = "retain"
				reason = "explicitly_excluded_from_cleanup"
			}
		}
	}
	r.rows = append(r.rows, measure(r.p.root, rel, cat, decision, reason))
}
func (r *review) want(c string) bool { return contains(r.cats, c) }
func (r *review) desktop() error {
	if contains([]string{"codex", "claude", "pi", "antigravity-cli"}, r.p.client) {
		return nil
	}
	if !r.want("caches") && !r.want("logs") && !r.want("downloads") {
		return nil
	}
	root := r.p.root
	pre, e := prefixes(root, r.p.client)
	if e != nil {
		return e
	}
	if r.want("caches") {
		for _, prefix := range pre {
			http := "Cache"
			if observed(root, prefix+"Cache/Cache_Data") {
				http = "Cache/Cache_Data"
			}
			for _, s := range []string{http, "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache", "GrShaderCache", "ShaderCache"} {
				rel := prefix + s
				if !observed(root, rel) {
					continue
				}
				ok, e := r.cache(rel, false)
				if e != nil {
					r.add(rel, "caches", "unqualified", reasonFor(e, "cache"))
				} else if ok {
					r.add(rel, "caches", "eligible_for_plan", "qualified_chromium_blockfile_cache")
				}
			}
		}
		for _, prefix := range pre {
			for _, s := range []string{"js", "wasm"} {
				rel := prefix + "Code Cache/" + s
				if !observed(root, rel) {
					continue
				}
				ok, e := r.cache(rel, true)
				if e != nil {
					r.add(rel, "caches", "unqualified", reasonFor(e, "simple_cache"))
				} else if ok {
					r.add(rel, "caches", "eligible_for_plan", "qualified_chromium_simple_code_cache")
				}
			}
		}
	}
	if r.want("downloads") || r.want("logs") {
		for _, prefix := range pre {
			for _, rr := range [][3]string{{"Code Cache/electron-preload", "caches", "electron_preload_format_unverified"}, {"component_crx_cache", "downloads", "component_selection_and_rebuild_proof_required"}, {"Crashpad", "logs", "crash_incident_and_recovery_review_required"}} {
				if r.want(rr[1]) && observed(root, prefix+rr[0]) {
					r.add(prefix+rr[0], rr[1], "retain", rr[2])
				}
			}
		}
	}
	return nil
}

func inspect(p profile, cats []string, cutoff int64, opts map[string][]string) (object, error) {
	return inspectWithProofs(p, cats, cutoff, opts, nil)
}
func inspectWithProofs(p profile, cats []string, cutoff int64, opts map[string][]string, c *capture) (object, error) {
	root, e := checkedRoot(p.root)
	if e != nil {
		return nil, e
	}
	p.root = root
	r := &review{p: p, cats: cats, cutoff: cutoff, rows: []object{}, excluded: sortedSet(opts["exclude_path"]), discard: sortedSet(opts["discard_diagnostic"]), selected: map[fileKey]bool{}, ancestors: map[fileKey]bool{}}
	r.proofs = c
	if len(r.excluded) > 0 {
		if r.want("runtimes") {
			return nil, errValue
		}
		for _, rel := range r.excluded {
			self, chain, e := r.identities(rel)
			if e != nil {
				return nil, e
			}
			if self.number != "" {
				r.selected[self] = true
			}
			for _, id := range chain {
				r.ancestors[id] = true
			}
		}
	}
	var bundle object
	bundleStore := isBundle(p, cats)
	if len(opts["consumer_root"]) > 0 && !bundleStore {
		return nil, errors.New("bundle_cindy_shared_system_skills_root_required")
	}
	if bundleStore {
		scan, e := readBundles(root, sortedSet(opts["consumer_root"]), r.excluded, nil, nil, c != nil)
		if e != nil {
			if c != nil {
				return nil, e
			}
			var detail any
			var pe *os.PathError
			if errors.As(e, &pe) {
				detail = pe.Path
			}
			r.rows = append(r.rows, object{"path": ".versions", "category": bundleCategory, "decision": "unqualified", "reason": bundleReason(e), "detail_path": detail})
		} else {
			bundle = scan.evidence
			r.rows = append(r.rows, scan.rows...)
			if c != nil {
				c.bundles = scan
				bundle["go_retained_trees"] = scan.retained
			}
		}
	}
	if e = r.desktop(); e != nil {
		return nil, e
	}
	if e = r.catalogs(); e != nil {
		return nil, e
	}
	if e = r.wbDiscard(); e != nil {
		return nil, e
	}
	if p.client == "paseo" && r.want("backups") {
		for _, s := range []string{"agents", "schedules", "agent-requests", "creations"} {
			if observed(root, s) {
				r.add(s, "backups", "retain", "paseo_record_and_recovery_state_use_record_workflow")
			}
		}
	}
	if e = r.logs(); e != nil {
		return nil, e
	}
	if e = r.backups(); e != nil {
		return nil, e
	}
	if e = r.downloads(); e != nil {
		return nil, e
	}
	var runtimeReport any
	if r.want("runtimes") {
		runtimeReport, e = r.runtimeUnits()
		if e != nil {
			return nil, e
		}
	}
	for _, rule := range [][3]string{
		{"downloads", "agent-binary-downloads|updates|pending|installer.exe|current.blockmap", "updater_selection_and_install_receipt_required"},
		{"runtimes", "claude-code|codex-package|codex|pi|tools|versions|managed-runtime|browser-runtime", "runtime_container_preserved_unit_decisions_require_review"},
		{"runtimes", "runtimes|plugins/.plugin-appserver", "runtime_selection_and_consumer_review_required"},
		{"downloads", ".tmp/plugins|.tmp/bundled-marketplaces", "plugin_extraction_references_and_writer_review_required"},
		{"logs", "logs_2.sqlite|sqlite/logs_2.sqlite", "sqlite_diagnostics_require_record_aware_retention"},
		{"backups", ".local-agent-record-janitor|.local-agent-manager", "manager_state_use_state_inventory_cleanup_migrate"},
	} {
		if r.want(rule[0]) {
			for _, s := range strings.Split(rule[1], "|") {
				if observed(root, s) {
					r.add(s, rule[0], "retain", rule[2])
				}
			}
		}
	}
	_, id, e := plain(root)
	if e != nil {
		return nil, e
	}
	out := object{"schema_version": "lam.client-artifacts.v1", "client": p.client, "root": root, "root_identity": jsonID(id), "categories": sortedSet(cats), "cutoff_ns": cutoff, "observations": r.rows, "excluded_paths": r.excluded, "discard_diagnostics": r.discard, "absent_paths": []string{}, "runtime_inventory": runtimeReport, "runtime_evidence": nil, "coverage": object{"scope": "registered_relative_artifacts", "session_stores_scanned": false, "allocated_bytes_known": false}}
	if bundleStore {
		out["bundle_evidence"] = bundle
		out["consumer_roots"] = sortedSet(opts["consumer_root"])
		if c != nil {
			bundle["go_write_boundary"] = qualifyBundle(p.root, cats, c.bundles, out)
		}
	}
	return out, nil
}
