package cindyrecords

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/readview"
)

type options = map[string][]string

func last(o options, k string) string {
	v := o[k]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}
func blocked(msg string) (any, int) {
	code, scope := "client_inventory_failed", "inventory"
	if strings.Contains(strings.ToLower(msg), "ambiguous") {
		code = "ambiguous_project"
		scope = "selection"
	}
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": "cindy", "goal_status": "blocked", "goal_satisfied": false, "groups": []any{}, "targets": []any{}, "records": []any{}, "classifications": classifications(), "blockers": []doc{{"blocker_code": code, "scope": scope, "severity": "error", "retryable": false, "message": msg}}}, 1
}
func archived(s string) bool {
	s = strings.ToLower(s)
	return strings.HasSuffix(s, "-wal") || strings.HasSuffix(s, "-shm") || strings.HasSuffix(s, "-journal") || strings.HasSuffix(s, ".bak") || strings.HasSuffix(s, ".backup") || strings.Contains(s, ".backup.") || strings.Contains(s, "-backup.") || strings.Contains(s, ".bak.") || strings.HasPrefix(s, "backup-")
}

type namespace struct{ db, root, home string }

func namespaces(o options) ([]namespace, error) {
	explicit, root, home := last(o, "cindy_db"), last(o, "cindy_root"), last(o, "cindy_codex_home")
	if explicitClaude(o) {
		home = last(o, "claude_config_dir")
	}
	roots := []string{}
	if root != "" {
		roots = append(roots, root)
	} else if explicit != "" {
		roots = append(roots, filepath.Dir(explicit))
	} else {
		roaming := last(o, "appdata")
		if roaming == "" {
			roaming = os.Getenv("APPDATA")
		}
		if roaming == "" {
			h, e := os.UserHomeDir()
			if e != nil {
				return nil, e
			}
			roaming = filepath.Join(h, "AppData", "Roaming")
		}
		for _, b := range []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"} {
			roots = append(roots, filepath.Join(roaming, b))
		}
	}
	if home != "" && hostfs.Local(home) == "" || explicit != "" && (hostfs.Local(explicit) == "" || archived(filepath.Base(explicit))) {
		return nil, bad("Cindy requires a qualified local database and store")
	}
	seen := map[string]bool{}
	out := []namespace{}
	for _, r := range roots {
		p := hostfs.NewProbe()
		obs := p.Inspect(r, "Cindy", "dir")
		if obs.Status != "present" && obs.Status != "missing" {
			return nil, bad("Could not inspect the Cindy profile namespace")
		}
		candidates := []string{}
		if obs.Status == "present" {
			for _, f := range p.Children(r, "Cindy", 20000) {
				name := strings.ToLower(filepath.Base(f))
				if !archived(name) && (name == "cindy.db" || name == "xdt-maker.db" || strings.HasPrefix(name, "cindy-") && strings.HasSuffix(name, ".db") || strings.HasPrefix(name, "xdt-maker-") && strings.HasSuffix(name, ".db")) {
					candidates = append(candidates, f)
				}
			}
		}
		if len(p.Issues) > 0 {
			return nil, bad("Could not inspect the Cindy profile namespace")
		}
		if explicit != "" {
			candidates = append(candidates, explicit)
		}
		if len(candidates) == 0 && len(roots) == 1 {
			candidates = []string{filepath.Join(r, "cindy-local-v1.db")}
		}
		sort.SliceStable(candidates, func(i, j int) bool { return strings.ToLower(candidates[i]) < strings.ToLower(candidates[j]) })
		for _, db := range candidates {
			key := legacy.PathSpelling(db)
			if seen[key] {
				continue
			}
			seen[key] = true
			if hostfs.Local(db) == "" {
				return nil, bad("Cindy requires a qualified local database")
			}
			h := home
			if h == "" {
				h = filepath.Join(r, "codex-home")
			}
			out = append(out, namespace{db, r, h})
		}
	}
	return out, nil
}

// A database and its sidecars are checked before and after the inventory.
// Only their display paths and binding keys are reused during that interval.
type inventoryDatabase struct {
	identity, db, root string
}

func inspectInventoryDatabase(n namespace) (inventoryDatabase, error) {
	var d inventoryDatabase
	var err error
	if d.identity, err = agy.ReplicaIdentity(n.db); err != nil {
		return d, err
	}
	if d.db, err = legacy.PhysicalPath(n.db); err != nil {
		return d, err
	}
	d.root, err = legacy.PhysicalPath(n.root)
	return d, err
}

// Keep database order for the session list and engine order for the targets.
func inventoryEngines(requested []string, items []binding) ([]string, map[string][]int) {
	byEngine := map[string][]int{}
	for i, b := range items {
		byEngine[b.engine] = append(byEngine[b.engine], i)
	}
	engines := []string{}
	if len(requested) == 0 {
		engines = slices.Sorted(maps.Keys(byEngine))
		requested = []string{"codex", "pi", "claude", "antigravity"}
	}
	for _, name := range requested {
		if !slices.Contains(engines, name) {
			engines = append(engines, name)
		}
	}
	return engines, byEngine
}

func groupItems(items []binding, idList, projectList []string, all bool) ([]binding, error) {
	if all && (len(idList) > 0 || len(projectList) > 0) {
		return nil, bad("--all-projects cannot be combined with --project or --record-id")
	}
	if len(idList) > 0 && len(projectList) > 0 {
		return nil, bad("--project cannot be combined with --record-id")
	}
	if all {
		scoped := []binding{}
		for _, b := range items {
			if b.project() != nil {
				scoped = append(scoped, b)
			}
		}
		if len(scoped) == 0 {
			return nil, bad("No records with project evidence are available for --all-projects")
		}
		return scoped, nil
	}
	if len(idList)+len(projectList) == 0 {
		return items, nil
	}
	keep := map[int]bool{}
	for _, id := range idList {
		if id = strings.TrimSpace(id); id == "" {
			return nil, bad("project and record selectors must not be blank")
		}
		found, prefix := []int{}, []int{}
		for j, b := range items {
			exact, short := false, false
			for _, value := range []string{b.id, "cindy:" + b.id, b.key, str(b.handle)} {
				if value == id {
					exact = true
				}
				if strings.HasPrefix(value, id) {
					short = true
				}
			}
			if exact {
				found = append(found, j)
			} else if short {
				prefix = append(prefix, j)
			}
		}
		if len(found) == 0 {
			found = prefix
		}
		if len(found) == 0 {
			return nil, fmt.Errorf("No record matches selector '%s'; unmapped records require an exact record/reference ID", id)
		}
		if len(found) > 1 {
			return nil, fmt.Errorf("Record selector '%s' is ambiguous across %d storage-qualified targets", id, len(found))
		}
		keep[found[0]] = true
	}
	for _, raw := range projectList {
		if raw = strings.TrimSpace(raw); raw == "" {
			return nil, bad("project and record selectors must not be blank")
		}
		matches := map[string]bool{}
		qualified := map[string]bool{}
		for _, b := range items {
			p := b.project()
			if p == nil {
				continue
			}
			key, name := str(p["stable_id"]), str(p["display_name"])
			if raw == key || raw == p["value"] {
				qualified[key] = true
			}
			if strings.HasPrefix(strings.ToLower(name), strings.ToLower(raw)) {
				matches[key] = true
			}
		}
		if len(qualified) > 0 {
			matches = qualified
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("Project selector '%s' is missing or ambiguous", raw)
		}
		for j, b := range items {
			if matches[str(b.project()["stable_id"])] {
				keep[j] = true
			}
		}
	}
	out := []binding{}
	for j, b := range items {
		if keep[j] {
			out = append(out, b)
		}
	}
	return out, nil
}
func observed() string { return time.Now().Format("2006-01-02T15:04:05.000000-07:00") }
func aliasInfo(shared bool) doc {
	r := doc{"observed_at": observed(), "errors": []any{}, "probe_complete": true, "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven"}
	if shared {
		r["stores"] = []any{}
		r["coverage"] = "selected_codex_store_metadata_paths"
		r["sqlite_home_and_api_storage_coverage"] = "not_probed"
	} else {
		r["roots"] = []any{}
		r["entries"] = []any{}
		r["coverage"] = "supplied_paths_only"
	}
	return r
}
func inventoryDigest(v any) string {
	raw, _ := legacy.CanonicalJSON(v)
	spaced := make([]byte, 0, len(raw))
	esc, quoted := false, false
	for _, c := range raw {
		spaced = append(spaced, c)
		if esc {
			esc = false
			continue
		}
		if quoted && c == '\\' {
			esc = true
			continue
		}
		if c == '"' {
			quoted = !quoted
		}
		if !quoted && (c == ',' || c == ':') {
			spaced = append(spaced, ' ')
		}
	}
	return "inventory:v1:" + sum(spaced)
}

// Account and location metadata describe independent parts of Cindy's native
// binding. A location can disagree with the selected account even when both
// stores contain the same native ID.
func explicitCindyMappings(o options, n namespace, selected []binding, read func(cindyLocationReader, namespace, string) (doc, error)) (map[string]doc, map[string]doc) {
	proofs := map[string]doc{}
	for _, b := range selected {
		if b.host == "local" {
			proofs[str(b.handle)] = doc{}
		}
	}
	if len(proofs) == 0 {
		return nil, proofs
	}
	lookup, catalog := cindyAccounts, cindyNativeCatalog
	codex := explicitCodex(o)
	if !codex {
		lookup, catalog = claudeAccounts, cindyClaudeRows
	}
	accounts, registry, accountErr := lookup(n)
	type observation struct {
		location doc
		code     string
	}
	readLocation := func(reader cindyLocationReader, id string) observation {
		if !codex || id == "" {
			return observation{}
		}
		loc, err := read(reader, n, id)
		if err != nil {
			return observation{code: inventoryBlocker(err, "cindy_thread_location_unqualified")}
		}
		return observation{location: loc}
	}
	first := cindyLocationReader{}
	locations := map[string]observation{}
	for id := range proofs {
		locations[id] = readLocation(first, id)
	}
	var rows map[string]doc
	nativeIssue := ""
	switch hostfs.NewProbe().Inspect(n.home, "Cindy", "dir").Status {
	case "missing":
		nativeIssue = "cindy_native_store_missing"
	case "present":
		if codex && hostfs.NewProbe().Inspect(filepath.Join(n.home, "state_5.sqlite"), "Cindy", "file").Status == "missing" {
			nativeIssue = "cindy_native_store_missing"
		} else if _, err := checkedCindyStore(o, n); err != nil {
			nativeIssue = inventoryBlocker(err, "cindy_native_store_unverified")
		} else if found, err := catalog(n); err != nil {
			nativeIssue = inventoryBlocker(err, "cindy_native_catalog_unverified")
		} else {
			rows = found
		}
	default:
		nativeIssue = "cindy_native_store_unverified"
	}
	_, currentRegistry, lastAccountErr := lookup(n)
	accountIssue := ""
	switch {
	case accountErr != nil:
		accountIssue = inventoryBlocker(accountErr, "cindy_joint_account_registry_unqualified")
	case lastAccountErr != nil || !sameCindy(registry, currentRegistry):
		accountIssue = "cindy_joint_account_registry_changed"
	}
	second := cindyLocationReader{}
	for id, proof := range proofs {
		prior, now := locations[id], readLocation(second, id)
		locationIssue := now.code
		if prior.code != now.code || !sameCindy(prior.location, now.location) {
			locationIssue = "cindy_thread_location_changed"
		}
		if locationIssue == "" && now.location != nil {
			proof["thread_location"] = now.location
		}
		if accountIssue == "" {
			if home, bound := accounts[id]; bound && id != "" {
				proof["historical_account_home"] = home
			} else if fallback := accounts[""]; fallback != "" {
				proof["legacy_history_home"] = fallback
			}
		}
		switch {
		case id == "":
			proof["blocker_code"] = "cindy_native_id_unverified"
		case accountIssue != "":
			proof["blocker_code"] = accountIssue
		case !cindyHomeMatches(accounts, id, n.home):
			proof["blocker_code"] = "cindy_joint_historical_account_mismatch"
		case locationIssue != "":
			proof["blocker_code"] = locationIssue
		case !locationMatchesStore(n, now.location):
			proof["blocker_code"] = "cindy_thread_location_outside_selected_store"
		case nativeIssue != "":
			proof["blocker_code"] = nativeIssue
		case rows[id] == nil:
			proof["blocker_code"] = "cindy_native_record_unverified"
		case codex && !locationMatchesCatalog(n, now.location, rows[id]):
			proof["blocker_code"] = "cindy_thread_location_rollout_mismatch"
		}
	}
	return rows, proofs
}

func inventoryBlocker(err error, fallback string) string {
	if strings.HasPrefix(err.Error(), "cindy_") {
		return err.Error()
	}
	return fallback
}

// The selected CLI home is a search scope. Publish it as the session home
// only when the native catalog and Cindy's ownership evidence agree.
func annotateCindySession(session doc, engine, home string, proofs map[string]doc) {
	if session["execution_host"] != nil || session["backend"] != engine {
		return
	}
	proof := proofs[str(session["thread_id"])]
	if len(proof) == 0 {
		return
	}
	cindyObj(session["details"])["native_mapping"] = proof
	if engine == "codex" && proof["blocker_code"] == nil {
		session["codex_home"] = home
	}
}

// Records only joins native data when the caller supplied all three local
// paths and the native catalog independently confirms the reference.
func Records(o map[string][]string) (any, int) {
	if len(o["cindy_orphans"]) > 0 {
		return orphanRecords(o)
	}
	for _, k := range []string{"inspect_clients", "cindy_controller_only", "cindy_executor_only"} {
		if len(o[k]) != 0 {
			return blocked("The requested Cindy owner census is unavailable")
		}
	}
	ns, e := namespaces(o)
	if e != nil {
		return blocked(e.Error())
	}
	ids := o["record_id"]
	if len(ids) == 0 {
		ids = o["thread_id"]
	}
	all := last(o, "all_projects") == "true"
	scoped := all || len(ids)+len(o["project"]) != 0
	items := []binding{}
	snapshots := []doc{}
	databases := map[string]inventoryDatabase{}
	absent := map[string]bool{}
	var local namespace
	var nativeRows map[string]doc
	var accountProof doc
	explicit := explicitCodex(o) || explicitClaude(o)
	pi := len(o["engine"]) == 1 && last(o, "engine") == "pi" && last(o, "cindy_root") != "" && last(o, "cindy_db") != "" && hostfs.NewProbe().Inspect(filepath.Join(last(o, "cindy_root"), "pi-agent-home", "sessions"), "Cindy", "dir").Status == "present"
	if pi {
		local, e = piNamespace(o, ns)
		if e != nil {
			return blocked(e.Error())
		}
		_, accountProof, e = cindyAccounts(local)
		if e != nil {
			return blocked(e.Error())
		}
		nativeRows, e = piCatalogRows(local)
		if e != nil {
			return blocked(e.Error())
		}
	}
	if explicit {
		if len(ns) != 1 || legacy.PathSpelling(ns[0].db) != legacy.PathSpelling(last(o, "cindy_db")) || filepath.Dir(ns[0].db) != ns[0].root || !cindyDatabaseName.MatchString(filepath.Base(ns[0].db)) {
			return blocked("cindy_joint_single_profile_database_required")
		}
		local = ns[0]
	}
	for _, n := range ns {
		status := hostfs.NewProbe().Inspect(n.db, "Cindy", "file").Status
		if status == "missing" {
			absent[n.db] = true
			if !scoped {
				snapshots = append(snapshots, snapshot(n.db, inventoryDatabase{}, nil))
			}
			continue
		}
		if status != "present" {
			return blocked("Could not inspect Cindy database")
		}
		databases[n.db], e = inspectInventoryDatabase(n)
		if e != nil {
			return blocked("Cindy database identity is unqualified")
		}
		a, e := readDatabase(n.db, n.root, n.home)
		if e != nil {
			return blocked(e.Error())
		}
		items = append(items, a...)
		// Account registries can select a different native store per native thread.
		// A frontend-only scan cannot infer that store from the database name.
		if owner := cindyOwnerDigest(n); !explicit && nativeRows == nil && owner != "" {
			cfg := filepath.Join(n.root, "owners", owner[:20], "subscription-accounts.json")
			if s := hostfs.NewProbe().Inspect(cfg, "Cindy", "file").Status; s != "missing" {
				if s == "present" && len(o["engine"]) == 1 && last(o, "engine") == "antigravity" {
					// Plugin references do not use subscription accounts. Omit the
					// database-wide snapshot whose other homes are unqualified.
					continue
				}
				return blocked("Cindy native-account bindings need an independently qualified account registry")
			}
			absent[cfg] = true
		}
		if !scoped {
			snapshots = append(snapshots, snapshot(n.db, databases[n.db], a))
		}
	}
	// Repeat namespace discovery to reject an added or replaced sibling.
	check, e := namespaces(o)
	if e != nil || !slices.Equal(ns, check) {
		return blocked("Cindy profile namespace changed during inventory")
	}
	eng, byEngine := inventoryEngines(o["engine"], items)
	inScope := make([]binding, 0, len(items))
	caps := doc{}
	for _, name := range eng {
		for _, n := range ns {
			var path string
			switch name {
			case "codex":
				path = n.home
			case "pi":
				path = filepath.Join(n.root, "pi-agent-home", "sessions")
			case "claude":
				path = filepath.Join(n.root, "claude-home")
			}
			if path != "" && nativeRows == nil && !explicit {
				if hostfs.NewProbe().Inspect(path, "Cindy", "dir").Status != "missing" {
					return blocked("Cindy local " + name + " records require an independently verified native store")
				}
				absent[path] = true
			}
		}
		remoteOnly := true
		for _, i := range byEngine[name] {
			b := &items[i]
			b.key = b.keyFor(databases[b.database].db)
			if b.key == "" {
				return blocked("Cindy binding identity is unqualified")
			}
			remoteOnly = remoteOnly && b.host != "local"
			if !explicit && nativeRows == nil && b.host == "local" && (name == "codex" || name == "pi" || name == "claude") {
				return blocked("Cindy local " + name + " records require an independently verified native store")
			}
			inScope = append(inScope, *b)
		}
		caps[name] = capability(name, len(byEngine[name]) > 0 && remoteOnly)
		if nativeRows != nil && !remoteOnly {
			cap := jointCapability()
			cap["engine"] = name
			caps[name] = cap
		}
	}
	var orphanPaths []string
	if pi && !all && len(o["project"]) == 0 {
		ids, orphanPaths, e = piSelectors(inScope, ids, nativeRows)
		if e != nil {
			return blocked(e.Error())
		}
	}
	selected, e := groupItems(inScope, ids, o["project"], all)
	if e != nil {
		return blocked(e.Error())
	}
	if scoped && len(ids) == 0 && len(orphanPaths) != 0 {
		selected = nil
	}
	proofs := map[string]doc{}
	if explicit {
		nativeRows, proofs = explicitCindyMappings(o, local, selected, cindyLocationReader.read)
		for _, proof := range proofs {
			if proof["blocker_code"] == nil {
				cap := jointCapability()
				cap["engine"] = last(o, "engine")
				caps[last(o, "engine")] = cap
				break
			}
		}
	}
	targets, groups, projects := []doc{}, []doc{}, []doc{}
	classes := classifications()
	byGroup := map[[3]string]doc{}
	seenProj, mapped := map[string]bool{}, map[string]bool{}
	for _, b := range selected {
		t := b.target()
		id := str(b.handle)
		proof := proofs[id]
		paired := b.host == "local" && nativeRows[id] != nil && proof["blocker_code"] == nil
		if explicit && b.host == "local" && len(proof) != 0 {
			t["record_metadata"] = proof
			if code := str(proof["blocker_code"]); code != "" {
				cap := cindyObj(t["capability"])
				cap["blocker_codes"] = []string{code}
				cap["blockers"] = []doc{{"blocker_code": code, "message": "The historical account, location and selected native record could not be verified together."}}
				t["blocker_codes"], t["blockers"] = cap["blocker_codes"], cap["blockers"]
				t["references"].([]doc)[0]["evidence_complete"] = false
			}
		}
		mapped[b.key] = paired
		if paired && pi {
			cap := caps[b.engine].(doc)
			t["record_id"], t["native_record"], t["classification"] = nativeRows[id]["record_id"], nativeRows[id], "healthy"
			t["capability"], t["blocker_codes"], t["blockers"] = cap, cap["blocker_codes"], cap["blockers"]
		} else if pi && b.host == "local" && b.status == "deleted" && b.handle == nil {
			t["classification"] = "orphan_frontend"
		} else if paired {
			pairedCindyTarget(t, b, nativeRows[id], caps[b.engine].(doc))
		}
		p, _ := t["project_key"].(doc)
		project := ""
		if p != nil {
			project = str(p["stable_id"])
			if !seenProj[project] {
				projects = append(projects, p)
				seenProj[project] = true
			}
		}
		key := [3]string{project, b.engine, b.database}
		g := byGroup[key]
		if g == nil {
			path := databases[b.database].db
			g = doc{"project": t["project_key"], "engine": b.engine, "store": doc{"backend": b.engine, "kind": "sqlite", "path": b.database, "canonical_path": path, "value": b.engine + ":sqlite:" + path}, "capability": caps[b.engine], "classifications": classifications(), "targets": []doc{}, "native_record_count": 0}
			groups = append(groups, g)
			byGroup[key] = g
		}
		g["targets"] = append(g["targets"].([]doc), t)
		if paired {
			g["native_record_count"] = g["native_record_count"].(int) + 1
		}
		class := str(t["classification"])
		g["classifications"].(map[string]int)[class]++
		classes[class]++
		targets = append(targets, t)
	}
	orphanClass := "orphan_native"
	if len(orphanPaths) > 0 {
		for _, ref := range inScope {
			if ref.host != "local" || nativeRows[str(ref.handle)] == nil && !(ref.status == "deleted" && ref.handle == nil) {
				orphanClass = "unverified"
				break
			}
		}
	}
	for _, path := range orphanPaths {
		row := nativeRows[path]
		targets = append(targets, doc{"client": "cindy", "record_id": row["record_id"], "native_record": row, "engine": "pi", "references": []doc{}, "classification": orphanClass})
		classes[orphanClass]++
	}
	frontend, unmapped := []doc{}, []doc{}
	for _, b := range items {
		paired, selected := mapped[b.key]
		if !selected {
			continue
		}
		session := b.session(databases[b.database])
		if explicit {
			annotateCindySession(session, last(o, "engine"), local.home, proofs)
		}
		frontend = append(frontend, session)
		if !paired && (!scoped || explicit) {
			unmapped = append(unmapped, session)
		}
	}
	if explicit {
		for _, snap := range snapshots {
			for _, session := range snap["records"].([]doc) {
				annotateCindySession(session, last(o, "engine"), local.home, proofs)
			}
		}
	}
	for _, n := range ns {
		before, ok := databases[n.db]
		if !ok {
			continue // Missing databases are rechecked with the other absent paths.
		}
		after, e := inspectInventoryDatabase(n)
		if e != nil || after != before {
			return blocked("Cindy database changed during inventory")
		}
	}
	if pi {
		current, err := piCatalogRows(local)
		if err != nil || !sameCindy(current, nativeRows) {
			return blocked("Cindy Pi inventory changed during scan")
		}

		_, check, err := cindyAccounts(local)
		if err != nil || !sameCindy(check, accountProof) {
			return blocked("Cindy account registry changed during inventory")
		}
	}
	for path := range absent {
		if hostfs.NewProbe().Inspect(path, "Cindy", "").Status != "missing" {
			return blocked("Cindy profile namespace changed during inventory")
		}
	}
	sort.SliceStable(projects, func(i, j int) bool { return str(projects[i]["stable_id"]) < str(projects[j]["stable_id"]) })
	readview.CaptureProjects(o, inScope, 0, func(item binding) string { return str(item.project()["stable_id"]) })
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": "cindy", "engines": eng, "projects": projects, "groups": groups, "records": targets, "targets": targets, "classifications": classes, "capabilities": caps, "frontend_sessions": frontend, "unmapped_frontend_sessions": unmapped, "frontend_snapshots": snapshots, "errors": []any{}, "store_errors": []any{}, "count": len(targets), "total_count": len(targets), "goal_status": "complete", "goal_satisfied": true, "blockers": []any{}, "snapshot_id": inventoryDigest(targets), "file_aliases": aliasInfo(false), "shared_store_file_aliases": aliasInfo(true)}, 0
}
