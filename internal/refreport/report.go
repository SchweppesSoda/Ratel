package refreport

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/pytext"
	"github.com/SchweppesSoda/Ratel/internal/readview"
)

// Input holds reference-only observations. Native identities, project scope and
// write authority must come from an independently qualified native catalog.
type Input struct {
	Client, Reason, Scope, InspectedScope string
	Declared                              []string
	Rows                                  []Row
	Errors                                []map[string]any
	Owners                                map[string]map[string]any
	Aliases                               func([]Row) (doc, doc)
}
type Row struct {
	Engine, Root, ID, Frontend, Binding string
	Value                               map[string]any
	Paths                               []string
}
type doc = map[string]any

func text(v any) string { s, _ := v.(string); return s }
func unique(values []string, s string) []string {
	if !slices.Contains(values, s) {
		return append(values, s)
	}
	return values
}

func last(o map[string][]string, k string) string {
	a := o[k]
	if len(a) == 0 {
		return ""
	}
	return a[len(a)-1]
}
func tally(n int) map[string]int {
	return map[string]int{"healthy": 0, "orphan_native": 0, "orphan_frontend": 0, "orphan_project": 0, "broken_relation": 0, "stale_index": 0, "partial_remote": 0, "corrupt_unreadable": 0, "unknown_operation": 0, "unverified": n}
}
func Capability(client, engine, defaultReason string, declared bool) doc {
	reason := defaultReason
	if !declared {
		reason = "Backend is inventoried but has no verified deletion adapter"
	}
	return doc{"client": client, "engine": engine, "inventory": true, "native_delete": false, "frontend_session_delete": false, "frontend_reference_delete": false, "frontend_project_delete": false, "remote_delete": false, "verify": !declared, "mode": "inventory_only", "reason": reason, "blocker_codes": []string{}, "blockers": []doc{}}
}
func EngineName(raw string) string {
	s := strings.ReplaceAll(pytext.Casefold(strings.TrimSpace(raw)), "_", "-")
	switch s {
	case "codex-cli", "codex-native":
		return "codex"
	case "claude-code", "cc":
		return "claude"
	}
	return s
}

// CanonicalJSON provides Python's unescaped-Unicode compact encoding.
// The binding array uses ASCII while the snapshot digest uses spaced JSON.
func PythonJSON(v any, ascii bool) (string, error) {
	canon, e := legacy.CanonicalJSON(v)
	if e != nil {
		return "", e
	}
	var b bytes.Buffer
	inside, escape := false, false
	for _, r := range string(canon) {
		if ascii && r >= 127 {
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, "\\u%04x", u)
			}
		} else {
			b.WriteRune(r)
		}
		if escape {
			escape = false
			continue
		}
		if inside && r == '\\' {
			escape = true
			continue
		}
		if r == '"' {
			inside = !inside
		}
		if !ascii && !inside && (r == ',' || r == ':') {
			b.WriteByte(' ')
		}
	}
	return b.String(), nil
}

func quote(s string) string {
	delimiter := '\''
	if strings.ContainsRune(s, delimiter) && !strings.ContainsRune(s, '"') {
		delimiter = '"'
	}
	var b strings.Builder
	b.WriteRune(delimiter)
	for _, r := range s {
		switch {
		case r == delimiter || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString("\\n")
		case r == '\t':
			b.WriteString("\\t")
		case r == '\r':
			b.WriteString("\\r")
		case !unicode.IsPrint(r):
			if r <= 255 {
				fmt.Fprintf(&b, "\\x%02x", r)
			} else if r <= 65535 {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				fmt.Fprintf(&b, "\\U%08x", r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteRune(delimiter)
	return b.String()
}
func identifiers(t Row) []string {
	values := []string{t.ID, t.Frontend, t.Binding}
	for _, k := range []string{"frontend_reference_ids", "frontend_binding_keys"} {
		if a, ok := t.Value[k].([]string); ok {
			values = append(values, a...)
		}
	}
	return values
}
func pathKey(s string) string {
	if hostfs.Local(s) == "" {
		return s
	}
	if hostfs.NewProbe().Inspect(s, "project", "dir").Info != nil {
		if p, e := legacy.PhysicalPath(s); e == nil {
			return p
		}
	}
	return filepath.Clean(s)
}
func projectOf(row Row) doc { p, _ := row.Value["project_key"].(doc); return p }
func storeOf(row Row) doc {
	key, _ := row.Value["record_key"].(doc)
	s, _ := key["store"].(doc)
	return s
}
func projectsOf(items []Row) map[string]doc {
	m := map[string]doc{}
	for _, r := range items {
		if p := projectOf(r); p != nil {
			m[text(p["stable_id"])] = p
		}
	}
	return m
}
func resolveProjects(projects map[string]doc, selectors []string) (map[string]bool, string) {
	result := map[string]bool{}
	for _, raw := range selectors {
		s := strings.TrimSpace(raw)
		var exact, heads []string
		for id, p := range projects {
			v := text(p["value"])
			switch {
			case s == id || s == v:
				exact = append(exact, id)
			case s == "":
			case strings.ContainsAny(s, "/\\"):
				if !strings.Contains(s, "://") && pathKey(s) == pathKey(v) {
					exact = append(exact, id)
				}
			case strings.HasPrefix(pytext.Casefold(text(p["display_name"])), pytext.Casefold(s)):
				heads = append(heads, id)
			}
		}
		if len(exact) == 0 {
			exact = heads
		}
		if len(exact) == 0 {
			return nil, "No project matches selector " + quote(s)
		}
		if len(exact) > 1 {
			return nil, fmt.Sprintf("Project selector %s is ambiguous across %d projects", quote(s), len(exact))
		}
		result[exact[0]] = true
	}
	return result, ""
}
func selected(items []Row, o map[string][]string) (map[string]bool, string) {
	ids := o["record_id"]
	if len(ids) == 0 {
		ids = o["thread_id"]
	}
	projects := o["project"]
	all := last(o, "all_projects") == "true"
	for _, set := range [][]string{ids, projects} {
		for _, v := range set {
			if strings.TrimSpace(v) == "" {
				return nil, "project and record selectors must not be blank"
			}
		}
	}
	if all && (len(projects)+len(ids) > 0) {
		return nil, "--all-projects cannot be combined with --project or --record-id"
	}
	if len(projects) > 0 && len(ids) > 0 {
		return nil, "--project cannot be combined with --record-id"
	}
	if all || len(projects) > 0 {
		wanted, code := resolveProjects(projectsOf(items), projects)
		if code != "" {
			return nil, code
		}
		chosen := map[string]bool{}
		for _, t := range items {
			p := projectOf(t)
			if p != nil && (all || wanted[text(p["stable_id"])]) {
				chosen[t.Binding] = true
			}
		}
		if len(chosen) == 0 {
			if all {
				return nil, "No records with project evidence are available for --all-projects"
			}
			return nil, "Selected projects have no records in the chosen engine scope"
		}
		return chosen, ""
	}
	if len(ids) == 0 {
		return nil, ""
	}
	chosen := map[string]bool{}
	for _, raw := range ids {
		sel := strings.TrimSpace(raw)
		var exact, prefix []string
		for _, t := range items {
			idList := identifiers(t)
			if slices.Contains(idList, sel) {
				exact = append(exact, t.Binding)
			}
			for _, id := range idList {
				if strings.HasPrefix(id, sel) {
					prefix = append(prefix, t.Binding)
					break
				}
			}
		}
		if len(exact) == 0 {
			exact = prefix
		}
		if len(exact) == 0 {
			return nil, "No record matches selector " + quote(sel) + "; unmapped records require an exact record/reference ID"
		}
		if len(exact) > 1 {
			return nil, fmt.Sprintf("Record selector %s is ambiguous across %d storage-qualified targets", quote(sel), len(exact))
		}
		chosen[exact[0]] = true
	}
	return chosen, ""
}

func Rejected(client, message string) (any, int) {
	code, scope := "client_inventory_failed", "inventory"
	if strings.Contains(strings.ToLower(message), "ambiguous") {
		code, scope = "ambiguous_project", "selection"
	}
	return doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": client, "goal_status": "blocked", "goal_satisfied": false, "groups": []doc{}, "targets": []doc{}, "records": []doc{}, "classifications": tally(0), "blockers": []doc{{"blocker_code": code, "scope": scope, "severity": "error", "retryable": false, "message": message}}}, 1
}
func Invalid(kind, message string) (any, int) {
	return doc{"command": "records", "error": doc{"type": kind, "message": message}}, 1
}

// Unverified projects an opaque reference. It does not invent a native record or project.
func Unverified(client, reason, e, root, id, frontend, key string, ref doc, complete bool) Row {
	codes := []string{}
	if !complete {
		codes = append(codes, "reference_inventory_incomplete")
	}
	t := Row{Engine: e, Root: root, Frontend: client + ":" + frontend, Binding: key, ID: id}
	t.Value = doc{"client": client, "engine": e, "record_kind": "conversation", "is_subagent": false, "parent_thread_ids": []string{}, "descendant_thread_ids": []string{}, "lineage_status": "root", "cleanup_eligible": false, "frontend_reference_ids": []string{t.Frontend}, "frontend_binding_keys": []string{key}, "classification": "unverified", "capability": Capability(client, e, reason, true), "action_ids": []string{}, "blocker_codes": codes, "blockers": []doc{}, "project_row_evidence": []doc{}, "references": []doc{ref}, "relations": []doc{}}
	if id != "" {
		t.Value["native_thread_id"] = id
		t.Value["record_id"] = id
		ref["native_id"] = id
	}
	return t
}

func (i Input) Render(o map[string][]string) (any, int) {
	known := map[string]bool{}
	for _, s := range i.Declared {
		known[s] = true
	}
	requested := []string{}
	for _, s := range o["engine"] {
		if e := EngineName(s); e != "" {
			requested = unique(requested, e)
		}
	}
	items := []Row{}
	engines := []string{}
	for _, t := range i.Rows {
		known[t.Engine] = true
		if len(requested) > 0 && !slices.Contains(requested, t.Engine) {
			continue
		}
		items = append(items, t)
		engines = unique(engines, t.Engine)
	}
	sort.Strings(engines)
	if len(requested) > 0 {
		engines = requested
	} else {
		for _, e := range i.Declared {
			engines = unique(engines, e)
		}
	}
	chosen, msg := selected(items, o)
	if msg != "" {
		return Rejected(i.Client, msg)
	}
	readview.CaptureClient(o, len(items), len(projectsOf(items)), len(i.Errors))
	groups, records := []doc{}, []doc{}
	caps := doc{}
	allRoots := map[string]bool{}
	selectedRows := []Row{}
	counts := tally(0)
	groupAt := map[string]int{}
	groupMembers := [][]Row{}
	for _, engine := range engines {
		cap := Capability(i.Client, engine, i.Reason, known[engine])
		caps[engine] = cap
		for _, t := range items {
			if t.Engine != engine || chosen != nil && !chosen[t.Binding] {
				continue
			}
			selectedRows = append(selectedRows, t)
			records = append(records, t.Value)
			allRoots[t.Root] = true
			project, store := projectOf(t), storeOf(t)
			key := engine + "\x00" + text(project["stable_id"]) + "\x00" + text(store["value"])
			idx, ok := groupAt[key]
			if !ok {
				idx = len(groups)
				groupAt[key] = idx
				group := doc{"project": nil, "engine": engine, "store": nil, "capability": cap, "classifications": tally(0), "targets": []doc{}, "native_record_count": 0}
				if project != nil {
					group["project"] = project
				}
				if store != nil {
					group["store"] = store
				}
				groups = append(groups, group)
				groupMembers = append(groupMembers, []Row{})
			}
			group := groups[idx]
			groupMembers[idx] = append(groupMembers[idx], t)
			group["targets"] = append(group["targets"].([]doc), t.Value)
			if store != nil {
				group["native_record_count"] = group["native_record_count"].(int) + 1
			}
			class := text(t.Value["classification"])
			counts[class]++
			group["classifications"].(map[string]int)[class]++
		}
	}
	usedIssues := map[int]bool{}
	for index, group := range groups {
		issues := []doc{}
		for j, issue := range i.Errors {
			for _, r := range groupMembers[index] {
				if matchesIssue(r, issue) {
					issues = append(issues, issue)
					usedIssues[j] = true
					break
				}
			}
		}
		if len(issues) > 0 {
			group["errors"] = issues
			group["warning"] = "store_inventory_error"
		}
	}
	relevant, blocks := []doc{}, []doc{}
	for j, issue := range i.Errors {
		if chosen != nil && last(o, "all_projects") != "true" && text(issue["profile_root"]) != "" && !usedIssues[j] {
			continue
		}
		relevant = append(relevant, issue)
		if issue["blocks_inventory"] == true {
			blocks = append(blocks, doc{"blocker_code": "inventory_error", "scope": "inventory", "severity": "error", "retryable": true, "message": issue["message"]})
		}
	}
	value, code := i.payload(o, records, groups, engines, caps, relevant, blocks, chosen != nil, allRoots)
	d := value.(doc)
	if d["snapshot_id"] != nil {
		projects := projectsOf(selectedRows)
		keys := make([]string, 0, len(projects))
		for k := range projects {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pr := []doc{}
		for _, k := range keys {
			pr = append(pr, projects[k])
		}
		d["projects"] = pr
		d["classifications"] = counts
		if i.Aliases != nil {
			d["file_aliases"], d["shared_store_file_aliases"] = i.Aliases(selectedRows)
		}
	}
	return d, code
}

// A storage-qualified failure affects only references to that storage.
// A profile-wide failure affects targets from its persisted sources.
func matchesIssue(r Row, issue doc) bool {
	if text(issue["profile_root"]) != r.Root {
		return false
	}
	want, _ := issue["store"].(doc)
	if want == nil {
		return true
	}
	id := text(want["value"])
	if text(storeOf(r)["value"]) == id {
		return true
	}
	refs, _ := r.Value["references"].([]doc)
	for _, v := range refs {
		key, _ := v["native_record"].(doc)
		s, _ := key["store"].(doc)
		if text(s["value"]) == id {
			return true
		}
		if v["host"] == "local" && v["path_namespace"] == "local" && v["engine"] == want["backend"] {
			locator := text(v["opaque_native_locator"])
			if locator != "" && pathKey(locator) == text(want["canonical_path"]) {
				return true
			}
		}
	}
	return false
}
func (i Input) payload(o map[string][]string, records, groups []doc, engines []string, caps doc, relevant, blockers []doc, scoped bool, roots map[string]bool) (any, int) {
	encoded, err := PythonJSON(records, false)
	if err != nil {
		return Rejected(i.Client, i.Client+"_snapshot_encoding_unavailable")
	}
	goal, code := "complete", 0
	if len(blockers) > 0 {
		goal, code = "blocked", 1
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00")
	shared := doc{"observed_at": now, "stores": []doc{}, "errors": []doc{}, "probe_complete": true, "coverage": "selected_codex_store_metadata_paths", "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven", "sqlite_home_and_api_storage_coverage": "not_probed"}
	aliases := doc{"observed_at": now, "roots": []string{}, "entries": []doc{}, "errors": []doc{}, "probe_complete": true, "coverage": "supplied_paths_only", "alias_coverage_complete": false, "hardlink_scope": "observed_link_count_at_probe_time", "symlink_and_copy_coverage": "not_proven"}
	d := doc{"schema_version": "larj.client-records.v1", "document_type": "client_records", "command": "records", "client": i.Client, "engines": engines, "projects": []doc{}, "groups": groups, "targets": records, "records": records, "classifications": tally(len(records)), "capabilities": caps, "frontend_sessions": []doc{}, "unmapped_frontend_sessions": []doc{}, "frontend_snapshots": []doc{}, "errors": i.Errors, "store_errors": relevant, "count": len(records), "total_count": len(records), "goal_status": goal, "goal_satisfied": code == 0, "blockers": blockers, "snapshot_id": fmt.Sprintf("inventory:v1:%x", sha256.Sum256([]byte(encoded))), "file_aliases": aliases, "shared_store_file_aliases": shared}
	if i.Scope != "" {
		d["inventory_scope"] = i.Scope
	}
	if last(o, "inspect_clients") == "true" {
		if i.InspectedScope != "" {
			d["inventory_scope"] = i.InspectedScope
		}
		names := []string{}
		for r := range i.Owners {
			if !scoped || roots[r] {
				names = append(names, r)
			}
		}
		sort.Strings(names)
		owners := []doc{}
		for _, r := range names {
			owners = append(owners, i.Owners[r])
		}
		d["client_ownership"] = owners
	}
	return d, code
}
