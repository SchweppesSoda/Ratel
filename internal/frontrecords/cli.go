package frontrecords

import (
	"errors"
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/readview"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
)

func rejected(client, msg string) (any, int) {
	code, scope := "client_inventory_failed", "inventory"
	if strings.Contains(strings.ToLower(msg), "ambiguous") {
		code, scope = "ambiguous_project", "selection"
	}
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": client, "goal_status": "blocked", "goal_satisfied": false, "groups": []doc{}, "targets": []doc{}, "records": []doc{}, "classifications": tally(), "blockers": []doc{{"blocker_code": code, "scope": scope, "severity": "error", "retryable": false, "message": msg}}}, 1
}
func invalid(msg string) (any, int) {
	return doc{"command": "records", "error": doc{"type": "ValueError", "message": msg}}, 1
}

func boundFailure(client, msg string) (any, int) {
	if client == "paseo" && msg == "client_file_link_or_special" {
		return doc{"command": "records", "error": doc{"type": "FrozenFilesError", "message": msg}}, 1
	}
	if strings.HasPrefix(msg, "antigravity_cli_") {
		return doc{"command": "records", "error": doc{"type": "CleanupError", "message": msg}}, 1
	}
	if client == "paseo" && strings.HasPrefix(msg, "paseo_") {
		return doc{"command": "records", "error": doc{"type": "PaseoInventoryError", "message": msg}}, 1
	}
	if client == "t3code" && strings.HasPrefix(msg, "t3code_") {
		return doc{"command": "records", "error": doc{"type": "T3CodeError", "message": msg}}, 1
	}
	return rejected(client, msg)
}
func profiles(client string, o options) ([]string, error) {
	roots := o[client+"_root"]
	if client == "qwenwork" && len(roots) == 0 {
		var e error
		roots, e = officeDefaults(o)
		if e != nil {
			return nil, e
		}
	}
	if len(roots) == 0 {
		var k, base string
		switch client {
		case "t3code":
			k, base = "T3CODE_HOME", ".t3"
		case "paseo":
			k, base = "PASEO_HOME", ".paseo"
		case "workbuddy":
			k, base = "WORKBUDDY_CONFIG_DIR", ".workbuddy"
		}
		raw, ok := os.LookupEnv(k)
		if client == "workbuddy" && raw == "" {
			ok = false
		}
		if !ok {
			home, e := os.UserHomeDir()
			if e != nil {
				return nil, e
			}
			raw = filepath.Join(home, base)
		}
		if !filepath.IsAbs(raw) {
			if client == "workbuddy" {
				return nil, errors.New("workbuddy_root_unproven")
			}
			if strings.TrimSpace(raw) == "" || strings.Contains(raw, ":") || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") {
				return nil, errors.New(client + "_environment_root_unproven")
			}
			var e error
			raw, e = filepath.Abs(raw)
			if e != nil {
				return nil, e
			}
		}
		roots = []string{raw}
	}
	seen := map[string]int{}
	list := []string{}
	for _, p := range roots {
		if hostfs.Local(p) == "" {
			return nil, errors.New(client + "_local_root_unproven")
		}
		p = filepath.Clean(p)
		key := p
		if runtime.GOOS == "windows" {
			key = strings.ToLower(p)
		}
		if n, ok := seen[key]; ok {
			list[n] = p
		} else {
			seen[key] = len(list)
			list = append(list, p)
		}
	}
	return list, nil
}
func chosenTargets(c string, items []target, o options) ([]target, error) {
	ids := o["record_id"]
	if len(ids) == 0 {
		ids = o["thread_id"]
	}
	projects := o["project"]
	all := last(o, "all_projects") == "true"
	if len(ids) > 0 && len(projects) > 0 || all && (len(ids) > 0 || len(projects) > 0) {
		return nil, errors.New("project and record selectors cannot be combined")
	}
	if len(ids) == 0 && len(projects) == 0 && !all {
		return items, nil
	}
	selected := map[int]bool{}
	for _, id := range ids {
		var exact, match []int
		for j, t := range items {
			labels := []string{t.id, t.key(c)}
			for _, r := range t.refs {
				labels = append(labels, text(r["binding_key"]))
			}
			isExact, isPrefix := false, false
			for _, v := range labels {
				if v == id {
					isExact = true
				}
				if id != "" && strings.HasPrefix(v, id) {
					isPrefix = true
				}
			}
			if isExact {
				exact = append(exact, j)
			} else if isPrefix {
				match = append(match, j)
			}
		}
		if len(exact) > 0 {
			match = exact
		}
		if len(match) == 0 {
			return nil, fmt.Errorf("No record matches selector '%s'; unmapped records require an exact record/reference ID", id)
		}
		if len(match) > 1 {
			return nil, fmt.Errorf("Record selector '%s' is ambiguous across %d storage-qualified targets", id, len(match))
		}
		selected[match[0]] = true
	}
	for _, p := range projects {
		paths := map[string]bool{}
		for _, t := range items {
			if t.cwd != "" && (t.cwd == p || c+":path:"+t.cwd == p || strings.EqualFold(filepath.Base(t.cwd), p)) {
				paths[t.cwd] = true
			}
		}
		if len(paths) != 1 {
			return nil, fmt.Errorf("Project selector '%s' is absent or ambiguous", p)
		}
		for j, t := range items {
			if paths[t.cwd] {
				selected[j] = true
			}
		}
	}
	out := []target{}
	for j, t := range items {
		if selected[j] || all && t.cwd != "" {
			out = append(out, t)
		}
	}
	return out, nil
}

// Run reads projected metadata from the selected owner-side frontend stores.
func Run(words []string, o options) (any, int) {
	return runWithBinding(words, o, nil)
}

func runWithBinding(words []string, o options, binding *explicitManifest) (any, int) {
	c := last(o, "client")
	if len(words) != 1 || words[0] != "records" || (c != "t3code" && c != "paseo" && c != "qwenwork" && c != "workbuddy") {
		return rejected(c, "unknown inventory client")
	}
	if c != "t3code" && last(o, "include_titles") == "true" {
		return invalid("--include-titles requires --client t3code")
	}
	if platform := o["platform"]; len(platform) > 0 && !slices.Contains(platform, "all") && !slices.Contains(platform, c) {
		return invalid("--client " + c + " and --platform " + strings.Join(platform, ",") + " conflict")
	}
	if len(o["record_id"]) > 0 && len(o["thread_id"]) > 0 && !slices.Equal(o["record_id"], o["thread_id"]) {
		return invalid("--record-id and --thread-id must agree when used together")
	}
	var roots []string
	var e error
	if binding != nil {
		roots = []string{binding.root}
	} else if len(o["t3code_bindings"])+len(o["paseo_bindings"]) != 0 {
		binding, e = loadExplicit(c, o)
		if e != nil {
			return boundFailure(c, e.Error())
		}
		roots = []string{binding.root}
	} else {
		roots, e = profiles(c, o)
	}
	if e != nil {
		return rejected(c, e.Error())
	}
	inv := inventory{client: c, binding: binding, roots: roots, engines: map[string]bool{}, errors: []doc{}, rows: []target{}}
	sdk := last(o, "qwenwork_sdk_root")
	if c == "qwenwork" && sdk == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return rejected(c, "office_local_root_unproven")
		}
		sdk = filepath.Join(home, ".qwenworkcn")
	}
	for _, root := range roots {
		if c == "t3code" {
			inv.readT3(root, last(o, "include_titles") == "true")
		} else if c == "qwenwork" {
			inv.readOffice(root, sdk, last(o, "qwenwork_sdk_root") != "")
		} else if c == "workbuddy" {
			inv.readBuddy(root)
		} else {
			inv.readPaseo(root)
		}
	}
	if len(inv.engines) == 0 {
		inv.engines["unknown"] = true
	}
	if binding != nil {
		if e := binding.check(); e != nil {
			return boundFailure(c, e.Error())
		}
		for _, issue := range inv.errors {
			if issue["blocks_inventory"] == true {
				return boundFailure(c, text(issue["message"]))
			}
		}
	}
	allowed := inv.engines
	if len(o["engine"]) > 0 {
		allowed = map[string]bool{}
		for _, v := range o["engine"] {
			allowed[strings.ToLower(strings.TrimSpace(v))] = true
		}
	}
	candidates := []target{}
	for _, t := range inv.rows {
		if allowed[t.engine] {
			candidates = append(candidates, t)
		}
	}
	sort.SliceStable(candidates, func(a, b int) bool {
		x, y := candidates[a], candidates[b]
		if x.engine != y.engine {
			return x.engine < y.engine
		}
		if c == "workbuddy" {
			return false
		}
		if x.root != y.root {
			return x.root < y.root
		}
		return x.id < y.id
	})
	selected, e := chosenTargets(c, candidates, o)
	if e != nil {
		return rejected(c, e.Error())
	}
	// The bound Paseo descriptor names the native engine. Its registry
	// targets retain the provider label, selectable by explicit --engine.
	if c == "paseo" && binding != nil && len(binding.agy.rows) != 0 && len(o["engine"]) == 0 {
		allowed = map[string]bool{}
		for _, s := range binding.stores {
			allowed[s.engine] = true
		}
	}
	value, code := inv.report(selected, allowed, o)
	readview.CaptureProjects(o, candidates, len(inv.errors), func(item target) string { return text(item.project(c)["stable_id"]) })
	return value, code
}
func (i inventory) report(selected []target, engines map[string]bool, o options) (any, int) {
	c := i.client
	groups := []doc{}
	projects := []doc{}
	targets := []doc{}
	seenProj := map[string]bool{}
	groupIDs := map[string]int{}
	caps := doc{}
	counts := tally()
	selectedRoots := map[string]bool{}
	for _, e := range sorted(engines) {
		caps[e] = capability(c, e)
	}
	for _, t := range selected {
		selectedRoots[t.root] = true
		proj := t.project(c)
		if proj != nil && !seenProj[t.cwd] {
			projects = append(projects, proj)
			seenProj[t.cwd] = true
		}
		if !engines[t.engine] {
			continue
		}
		r := t.render(c)
		targets = append(targets, r)
		class := text(r["classification"])
		counts[class]++
		k := t.cwd + "\x00" + t.engine + "\x00" + t.root + "\x00" + t.database
		at, ok := groupIDs[k]
		if !ok {
			at = len(groups)
			groupIDs[k] = at
			groups = append(groups, doc{"project": proj, "engine": t.engine, "store": t.store(c), "capability": caps[t.engine], "classifications": tally(), "targets": []doc{}, "native_record_count": 0})
			errs := []doc{}
			for _, err := range i.errors {
				if err["profile_root"] == t.root {
					errs = append(errs, err)
				}
			}
			if len(errs) > 0 {
				groups[at]["errors"] = errs
				groups[at]["warning"] = "store_inventory_error"
			}
		}
		gp := groups[at]
		gp["classifications"].(map[string]int)[class]++
		gp["targets"] = append(gp["targets"].([]doc), r)
		gp["native_record_count"] = gp["native_record_count"].(int) + 1
	}
	scoped := len(o["record_id"])+len(o["thread_id"])+len(o["project"]) > 0
	errs, blocks := []doc{}, []doc{}
	for _, err := range i.errors {
		if !scoped || selectedRoots[text(err["profile_root"])] {
			errs = append(errs, err)
			if err["blocks_inventory"] == true {
				blocks = append(blocks, doc{"blocker_code": "inventory_error", "scope": "inventory", "severity": "error", "retryable": true, "message": err["message"]})
			}
		}
	}
	goal, rc := "complete", 0
	if len(blocks) > 0 {
		goal, rc = "blocked", 1
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00")
	shared := doc{"observed_at": now, "stores": []doc{}, "errors": []doc{}, "probe_complete": true, "coverage": "selected_codex_store_metadata_paths", "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven", "sqlite_home_and_api_storage_coverage": "not_probed"}
	aliases := doc{"observed_at": now, "roots": []string{}, "entries": []doc{}, "errors": []doc{}, "probe_complete": true, "coverage": "supplied_paths_only", "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven"}
	scope := "database_metadata"
	if c == "paseo" {
		scope = "persisted_agent_registry"
	} else if c == "qwenwork" {
		scope = "database_metadata_and_known_sdk_paths"
	}
	d := doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": c, "engines": sorted(engines), "projects": projects, "groups": groups, "targets": targets, "records": targets, "classifications": counts, "capabilities": caps, "frontend_sessions": []doc{}, "unmapped_frontend_sessions": []doc{}, "frontend_snapshots": []doc{}, "errors": i.errors, "store_errors": errs, "count": len(targets), "total_count": len(targets), "goal_status": goal, "goal_satisfied": rc == 0, "blockers": blocks, "snapshot_id": "inventory:v1:" + sha(python(targets, false)), "inventory_scope": scope, "file_aliases": aliases, "shared_store_file_aliases": shared}
	if last(o, "inspect_clients") == "true" {
		owners := []doc{}
		for _, root := range i.roots {
			if scoped && !selectedRoots[root] {
				continue
			}
			r := doc{"owner_client": c, "owner_process_root": root, "check_mode": "persisted_metadata", "clients_closed": nil, "probe_complete": false, "coverage_complete": false}
			if c == "t3code" {
				r["errors"] = []string{"t3code_writer_coverage_unverified"}
			} else if c == "qwenwork" {
				r["errors"] = []string{"office_process_owner_unverified"}
			} else if c == "workbuddy" {
				r["errors"] = []string{"workbuddy_process_owner_unverified"}
			} else {
				r["probe_source"] = "not_requested"
				r["metadata_complete"] = true
				for _, f := range errs {
					if f["profile_root"] == root && f["blocks_inventory"] == true {
						r["metadata_complete"] = false
					}
				}
				r["errors"] = []string{"paseo_native_roots_and_writer_coverage_unverified"}
			}
			owners = append(owners, r)
		}
		d["client_ownership"] = owners
	}
	if c == "workbuddy" {
		delete(d, "inventory_scope")
	}
	return d, rc
}
