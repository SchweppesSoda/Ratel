package maintenance

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const spaceBudget = 500000

type usage struct {
	Files      int   `json:"files"`
	Logical    int64 `json:"logical_bytes"`
	Allocated  int64 `json:"known_allocated_bytes"`
	Unmeasured int   `json:"unmeasured_allocations"`
}
type fileRow struct {
	Path      string   `json:"path"`
	Clients   []string `json:"clients"`
	Decision  string   `json:"decision"`
	Reasons   []string `json:"reasons"`
	Logical   int64    `json:"logical_bytes"`
	Allocated *int64   `json:"allocated_bytes"`
}
type dirRow struct {
	Path string `json:"path"`
	usage
}
type clientRow struct {
	Clients []string `json:"clients"`
	usage
}

func (s *usage) add(f *fileRow) {
	s.Files++
	s.Logical += f.Logical
	if f.Allocated == nil {
		s.Unmeasured++
	} else {
		s.Allocated += *f.Allocated
	}
}
func within(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func space(profiles []profile, cats []string, cutoff int64, top int, opts map[string][]string, budget int) object {
	gaps := []object{}
	roots := map[string][]string{}
	rules := map[profile]map[string]object{}
	for _, p := range profiles {
		if p.discoveryError != "" {
			gaps = append(gaps, object{"path": p.root, "reason": p.discoveryError})
			continue
		}
		root, e := checkedRoot(p.root)
		if e == nil {
			p.root = root
			roots[root] = sortedSet(append(roots[root], p.client))
			var report object
			report, e = inspect(p, cats, cutoff, opts)
			if e == nil {
				table := map[string]object{}
				rules[p] = table
				for _, o := range report["observations"].([]object) {
					path := filepath.Join(root, filepath.FromSlash(o["path"].(string)))
					table[path] = o
					if o["decision"] == "unqualified" {
						gaps = append(gaps, object{"path": path, "reason": o["reason"], "stage": "qualification"})
					}
				}
			}
		}
		if e != nil {
			gaps = append(gaps, object{"path": p.root, "reason": errorName(e), "stage": "profile_rules"})
		}
	}
	physical := []string{}
	for root := range roots {
		physical = append(physical, root)
	}
	sort.Slice(physical, func(i, j int) bool {
		a, b := physical[i], physical[j]
		da, db := strings.Count(a, string(filepath.Separator)), strings.Count(b, string(filepath.Separator))
		if da == db {
			return a < b
		}
		return da < db
	})
	pending := []string{}
	for i, root := range physical {
		outside := true
		for _, parent := range physical[:i] {
			if within(parent, root) {
				outside = false
				break
			}
		}
		if outside {
			pending = append(pending, root)
		}
	}
	visited := map[fileKey]bool{}
	files := map[fileKey]*fileRow{}
	duplicates, entries := 0, 0
	for len(pending) > 0 {
		last := len(pending) - 1
		path := pending[last]
		pending = pending[:last]
		entries++
		if entries > budget {
			gaps = append(gaps, object{"path": path, "reason": "space_entry_budget", "pending": len(pending) + 1})
			break
		}
		// Recheck every ancestor against its current path before measuring a
		// queued entry. A parent may have been replaced since enumeration.
		parent := hostfs.NewProbe().Entry(filepath.Dir(path))
		if parent.Status != "present" {
			reason := "FrozenFilesError"
			if parent.Status == "missing" {
				reason = "FileNotFoundError"
			}
			if parent.Status == "unreadable" {
				reason = "PermissionError"
			}
			gaps = append(gaps, object{"path": path, "reason": reason, "stage": "measurement"})
			continue
		}
		info, e := os.Lstat(path)
		if e != nil {
			gaps = append(gaps, object{"path": path, "reason": errorName(e), "stage": "measurement"})
			continue
		}
		if redirected(info) {
			gaps = append(gaps, object{"path": path, "reason": "redirect_not_traversed"})
			continue
		}
		id, ok := hostfs.Identity(path, info)
		if !ok {
			gaps = append(gaps, object{"path": path, "reason": "physical_identity_unavailable"})
			continue
		}
		key := keyOf(id)
		if info.IsDir() {
			if visited[key] {
				continue
			}
			visited[key] = true
			left := budget - entries - len(pending)
			if left < 0 {
				left = 0
			}
			children, over, e := readNames(path, left)
			if e != nil {
				gaps = append(gaps, object{"path": path, "reason": errorName(e), "stage": "measurement"})
				continue
			}
			for _, s := range children {
				pending = append(pending, filepath.Join(path, s))
			}
			if over {
				gaps = append(gaps, object{"path": path, "reason": "space_entry_budget"})
			}
			continue
		}
		if !info.Mode().IsRegular() {
			gaps = append(gaps, object{"path": path, "reason": "special_entry"})
			continue
		}
		owners, states, reasons := []string{}, []string{}, []string{}
		for _, root := range physical {
			if within(root, path) {
				for _, client := range roots[root] {
					owners = append(owners, client)
					table := rules[profile{client, root, ""}]
					for name := path; ; name = filepath.Dir(name) {
						if rule := table[name]; rule != nil {
							states = append(states, rule["decision"].(string))
							reasons = append(reasons, rule["reason"].(string))
							break
						}
						if name == root || name == filepath.Dir(name) {
							break
						}
					}
				}
			}
		}
		if row := files[key]; row != nil {
			duplicates++
			row.Clients = sortedSet(append(row.Clients, owners...))
			if path < row.Path {
				row.Path = path
			}
			row.Decision = "protected"
			row.Reasons = []string{"shared_hard_link"}
			continue
		}
		decision := "unknown"
		if id.Links != 1 {
			decision = "protected"
			reasons = []string{"shared_hard_link"}
		} else if contains(states, "retain") {
			decision = "protected"
		} else if len(states) > 0 && len(sortedSet(states)) == 1 && states[0] == "eligible_for_plan" {
			decision = "eligible"
		}
		if len(reasons) == 0 {
			reasons = []string{"no_matching_disposal_rule"}
		}
		files[key] = &fileRow{path, sortedSet(owners), decision, sortedSet(reasons), info.Size(), allocation(path, info, id)}
	}
	total := &usage{}
	dirs := map[string]*usage{}
	clients := map[string]*usage{}
	decisions := map[string]*usage{"eligible": {}, "protected": {}, "unknown": {}}
	ranked := []*fileRow{}
	for _, f := range files {
		ranked = append(ranked, f)
		root := ""
		for i := len(physical) - 1; i >= 0; i-- {
			if within(physical[i], f.Path) {
				root = physical[i]
				break
			}
		}
		rel, _ := filepath.Rel(root, f.Path)
		bucket := root
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) > 1 {
			bucket = filepath.Join(root, parts[0])
		}
		if dirs[bucket] == nil {
			dirs[bucket] = &usage{}
		}
		clientKey := strings.Join(f.Clients, "\x00")
		if clients[clientKey] == nil {
			clients[clientKey] = &usage{}
		}
		for _, s := range []*usage{total, dirs[bucket], clients[clientKey], decisions[f.Decision]} {
			s.add(f)
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Logical == ranked[j].Logical {
			return ranked[i].Path < ranked[j].Path
		}
		return ranked[i].Logical > ranked[j].Logical
	})
	largest := func(decision string) []*fileRow {
		out := []*fileRow{}
		for _, f := range ranked {
			if decision == "" || f.Decision == decision {
				out = append(out, f)
				if len(out) == top {
					break
				}
			}
		}
		return out
	}
	directories := []dirRow{}
	for path, u := range dirs {
		directories = append(directories, dirRow{path, *u})
	}
	sort.Slice(directories, func(i, j int) bool {
		a, b := directories[i], directories[j]
		if a.Logical == b.Logical {
			return a.Path < b.Path
		}
		return a.Logical > b.Logical
	})
	if len(directories) > top {
		directories = directories[:top]
	}
	byClient := []clientRow{}
	keys := []string{}
	for k := range clients {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		byClient = append(byClient, clientRow{strings.Split(k, "\x00"), *clients[k]})
	}
	return object{"schema_version": "ratel.space.v1", "command": "maintenance space", "modified": false, "total": total, "by_decision": decisions, "by_client": byClient, "top_directories": directories, "top_files": largest(""), "top_eligible": largest("eligible"), "top_protected": largest("protected"), "top_unknown": largest("unknown"), "eligible_allocated_bytes_estimate": decisions["eligible"].Allocated, "duplicate_file_entries": duplicates, "scan_gaps": gaps, "coverage": "unique_regular_file_data_within_selected_roots"}
}
