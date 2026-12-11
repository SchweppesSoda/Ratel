package skillmgr

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"
)

func asciiJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	var out strings.Builder
	for _, r := range strings.TrimSuffix(b.String(), "\n") {
		if r < 127 {
			out.WriteRune(r)
		} else if r < 65536 {
			fmt.Fprintf(&out, "\\u%04x", r)
		} else {
			x, y := utf16.EncodeRune(r)
			fmt.Fprintf(&out, "\\u%04x\\u%04x", x, y)
		}
	}
	return []byte(out.String()), nil
}

type stamp struct {
	path string
	info os.FileInfo
}

func stable(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func treeDigest(root string) (string, error) {
	records := [][]any{}
	var checked []stamp
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		st, e := os.Lstat(path)
		if e != nil {
			return e
		}
		checked = append(checked, stamp{path, st})
		if path == root {
			if !st.IsDir() {
				return fmt.Errorf("not a Skill directory: %s", path)
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if st.IsDir() {
			records = append(records, []any{rel, "directory"})
			return nil
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("Tree includes an unresolved %s: %s", st.Mode().Type(), path)
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		before, e := f.Stat()
		if e != nil {
			return e
		}
		if !stable(st, before) {
			return fmt.Errorf("File changed while hashing: %s", path)
		}
		digest := sha256.New()
		if _, e = io.Copy(digest, f); e != nil {
			return e
		}
		flags := int(st.Mode().Perm() & 0111)
		if runtime.GOOS == "windows" && slices.Contains([]string{".exe", ".com", ".cmd", ".bat"}, strings.ToLower(filepath.Ext(path))) {
			flags = 0111
		}
		records = append(records, []any{rel, "file", flags, fmt.Sprintf("%x", digest.Sum(nil))})
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, v := range checked {
		current, e := os.Lstat(v.path)
		if e != nil || !stable(v.info, current) {
			return "", fmt.Errorf("Tree changed while hashing: %s", v.path)
		}
	}
	raw, e := asciiJSON(records)
	if e != nil {
		return "", e
	}
	return hashBytes(raw), nil
}
func direct(path, source string) bool {
	dest, e := os.Readlink(path)
	if e != nil {
		return false
	}
	dest = strings.TrimPrefix(dest, `\\?\`)
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(path), dest)
	}
	if norm(dest) != norm(source) {
		return false
	}
	physical, e := resolve(dest)
	return e == nil && norm(physical) == norm(source)
}
func record(m document, target, skill string) document {
	return object(object(object(object(m["consumers"])[target])["skills"])[skill])
}

type origin struct {
	dir, scope, kind, project, mount, manifest string
	readers                                    []string
	selected                                   any
}

func listStrings(v any) []string {
	if ss, ok := v.([]string); ok {
		return slices.Clone(ss)
	}
	a, _ := v.([]any)
	ss := []string{}
	for _, val := range a {
		if s, ok := val.(string); ok {
			ss = append(ss, s)
		}
	}
	return ss
}
func conventional(project, home, codex string) []origin {
	roots := []origin{{dir: filepath.Join(home, ".agents", "skills"), scope: "user", kind: "convention", readers: []string{"codex"}}, {dir: filepath.Join(codex, "skills"), scope: "user", kind: "convention", readers: []string{"codex"}}, {dir: filepath.Join(first(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), "skills"), scope: "user", kind: "convention", readers: []string{"claude"}}}
	gitRoot := ""
	for p := project; ; p = filepath.Dir(p) {
		if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
			gitRoot = p
			break
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	for p := project; ; p = filepath.Dir(p) {
		roots = append(roots, origin{dir: filepath.Join(p, ".agents", "skills"), scope: "project", kind: "convention", project: p, readers: []string{"codex"}}, origin{dir: filepath.Join(p, ".claude", "skills"), scope: "project", kind: "convention", project: p, readers: []string{"claude"}})
		if gitRoot == "" || p == gitRoot || p == filepath.Dir(p) {
			break
		}
	}
	return roots
}
func (s *source) configured(name string, gaps *[]document) ([]origin, error) {
	roots := []origin{{dir: s.skills, scope: "source", kind: "source_configuration", readers: []string{}}}
	if s.cfg.Version != 3 {
		for _, name := range s.order {
			t := s.cfg.Targets[name]
			path, e := filepath.Abs(expandPath(t.Root, s.root, s.config))
			if e != nil || t.Root == "" {
				return nil, fmt.Errorf("Target %s missing root.", name)
			}
			roots = append(roots, origin{dir: path, scope: "user", kind: "configuration", mount: name, readers: []string{}})
		}
		return roots, nil
	}
	for _, mid := range s.mounts {
		m := s.cfg.Mounts[mid]
		root := expandPath(m.Root, s.root, s.config)
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("%s.root must be absolute", mid)
		}
		consumers := map[string]bool{}
		policyCount := 0
		allExclude := true
		for aid, raw := range object(s.raw["adapters"]) {
			adapter := object(raw)
			discoveries, _ := adapter["discoveryRoots"].([]any)
			for _, d := range discoveries {
				id := textValue(object(d)["mountPointId"])
				candidate := expandPath(s.cfg.Mounts[id].Root, s.root, s.config)
				if norm(candidate) == norm(root) {
					for _, r := range listStrings(adapter["consumerIds"]) {
						consumers[r] = true
					}
				}
			}
			if slices.Contains(listStrings(adapter["mountPointIds"]), mid) {
				t, ok := s.cfg.Targets[mid]
				if !ok {
					t = s.cfg.Targets[aid]
				}
				policyCount++
				allExclude = allExclude && slices.Contains(t.Mount.Exclude, name)
			}
		}
		r := origin{dir: root, kind: "configuration", scope: "user", mount: mid, readers: keys(consumers), selected: m.Selection != "none" && (m.Include == nil || slices.Contains(m.Include, name)) && !slices.Contains(m.Exclude, name) && !(policyCount > 0 && allExclude)}
		if m.Project != "" {
			r.scope = "project"
			r.project = expandPath(m.Project, s.root, s.config)
		}
		roots = append(roots, r)
		if m.Manifest == "" {
			continue
		}
		manifest := expandPath(m.Manifest, s.root, s.config)
		raw, e := readJSON(manifest)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		entries, ok := raw["entries"].([]any)
		if e == nil && !ok {
			e = errors.New("Expected a discovery manifest with an entries array")
		}
		next := []origin{}
		for _, entry := range entries {
			p := textValue(object(entry)["path"])
			if !filepath.IsAbs(p) {
				e = errors.New("Expected an absolute path for each discovery entry")
				break
			}
			sub := r
			sub.dir = p
			sub.manifest = manifest
			sub.kind = "discovery_manifest"
			next = append(next, sub)
		}
		if e != nil {
			*gaps = append(*gaps, document{"path": manifest, "reason": e.Error()})
		} else {
			roots = append(roots, next...)
		}
	}
	return roots, nil
}

type discovered struct{ path, state, physical string }

func named(root, name string, gaps *[]document) []discovered {
	type dir struct {
		path    string
		parents []string
	}
	stack := []dir{{root, nil}}
	rows := []discovered{}
	gap := func(p, msg string) { *gaps = append(*gaps, document{"path": p, "reason": msg}) }
	for count := 0; len(stack) > 0; count++ {
		i := len(stack) - 1
		d := stack[i]
		stack = stack[:i]
		physical, e := resolve(d.path)
		if errors.Is(e, os.ErrNotExist) {
			if d.path != root {
				gap(d.path, "Entry disappeared during discovery")
			}
			continue
		}
		if e != nil {
			gap(d.path, e.Error())
			continue
		}
		id := norm(physical)
		if slices.Contains(d.parents, id) {
			gap(d.path, "Discovery link cycle")
			continue
		}
		if count >= 10000 {
			gap(root, "Discovery scan exceeded 10000 directories")
			break
		}
		children, e := os.ReadDir(d.path)
		if e != nil {
			gap(d.path, e.Error())
			continue
		}
		parents := append(slices.Clone(d.parents), id)
		for _, ch := range children {
			p := filepath.Join(d.path, ch.Name())
			st, e := os.Stat(p)
			if e != nil {
				if ch.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 && (errors.Is(e, os.ErrNotExist) || strings.Contains(strings.ToLower(e.Error()), "loop") || strings.Contains(e.Error(), "too many")) {
					if ch.Name() == name {
						rows = append(rows, discovered{p, "broken_link", ""})
					} else {
						gap(p, "Unresolved discovery link")
					}
				} else {
					gap(p, e.Error())
					if ch.Name() == name {
						rows = append(rows, discovered{p, "unresolved", ""})
					}
				}
				continue
			}
			if !st.IsDir() {
				continue
			}
			body := filepath.Join(p, "SKILL.md")
			bodyStat, e := os.Stat(body)
			if errors.Is(e, os.ErrNotExist) {
				stack = append(stack, dir{p, parents})
				continue
			}
			if e != nil || !bodyStat.Mode().IsRegular() {
				gap(p, "Skill body is not a regular file")
				continue
			}
			meta, _, e := metadata(body)
			if e != nil {
				gap(p, e.Error())
				if ch.Name() == name {
					rows = append(rows, discovered{p, "unresolved", ""})
				}
				continue
			}
			declared, exists := meta["name"]
			if (exists && declared != name) || (!exists && ch.Name() != name) {
				continue
			}
			final, e := resolve(p)
			if e != nil {
				gap(p, e.Error())
				rows = append(rows, discovered{p, "unresolved", ""})
				continue
			}
			rows = append(rows, discovered{p, "skill", final})
		}
	}
	return rows
}
func explain(o options) (any, int) {
	name := o.last("name")
	if name == "" || strings.ContainsAny(name, "/\\\x00") {
		return errDoc(2, errors.New("Specify a Skill name"))
	}
	project, e := resolve(first(o.last("project"), "."))
	if e != nil {
		return errDoc(2, e)
	}
	st, e := os.Stat(project)
	if e != nil || !st.IsDir() {
		return errDoc(2, fmt.Errorf("Project directory does not exist: %s", project))
	}
	binary, selectedHome := o.last("codex_bin"), o.last("codex_home")
	if (binary == "") != (selectedHome == "") {
		return errDoc(2, errors.New("Select both --codex-bin and --codex-home for a runtime check"))
	}
	osHome, _ := os.UserHomeDir()
	codex := first(selectedHome, os.Getenv("CODEX_HOME"), filepath.Join(osHome, ".codex"))
	gaps := []document{}
	roots := []origin{}
	manifest := document{}
	sourcePath := ""
	_, defaultErr := os.Stat(filepath.Join("config", "skill-targets.yaml"))
	if o.last("config") != "" || o.last("repo_root") != "" || defaultErr == nil {
		s, e := sourceOf(o)
		if e != nil {
			return errDoc(2, e)
		}
		sourcePath = s.skills
		if e = s.validateModel(); e != nil {
			return errDoc(2, e)
		}
		manifest, e = s.manifest()
		if e != nil {
			return errDoc(2, e)
		}
		roots, e = s.configured(name, &gaps)
		if e != nil {
			return errDoc(2, e)
		}
	} else {
		roots = conventional(project, first(os.Getenv("HOME"), osHome), codex)
	}
	inspected, entries, relations := []document{}, []document{}, []document{}
	byPath := map[string]document{}
	hashes := map[string]any{}
	for _, r := range roots {
		origin := document{"kind": r.kind, "root": r.dir, "scope": r.scope, "project": nullable(r.project), "appliesToProject": r.project == "" || within(project, r.project), "consumers": r.readers, "mount": nullable(r.mount), "selectedForDeployment": r.selected, "manifest": nullable(r.manifest)}
		inspected = append(inspected, origin)
		for _, entry := range named(r.dir, name, &gaps) {
			k := norm(entry.path)
			row := byPath[k]
			if row == nil {
				key := norm(entry.physical)
				if _, ok := hashes[key]; !ok && entry.state == "skill" {
					h, e := treeDigest(entry.physical)
					hashes[key] = nullable(h)
					if e != nil {
						gaps = append(gaps, document{"path": entry.path, "reason": e.Error()})
					}
				}
				row = document{"path": entry.path, "physicalPath": nullable(entry.physical), "state": entry.state, "treeSha256": hashes[key], "origins": []document{}, "ownership": "unregistered", "maintenanceSource": nil}
				byPath[k] = row
				entries = append(entries, row)
			}
			row["origins"] = append(row["origins"].([]document), origin)
			if r.scope == "source" && entry.state == "skill" {
				row["ownership"] = "source"
				row["maintenanceSource"] = entry.path
			} else if r.mount != "" && r.manifest == "" {
				rec := record(manifest, r.mount, filepath.Base(entry.path))
				p := textValue(rec["source"])
				if rec["deploymentOwned"] == true && norm(textValue(rec["path"])) == k {
					if p != "" && norm(filepath.Dir(p)) == norm(sourcePath) && direct(entry.path, p) {
						row["ownership"] = "managed_link"
						row["maintenanceSource"] = p
					} else {
						row["ownership"] = "record_mismatch"
					}
				}
			}
		}
	}
	listing := document{"status": "not_queried"}
	if binary != "" {
		listing, e = runtimeListing(binary, codex, project, name)
		if e != nil {
			listing = document{"status": "unknown", "binary": binary, "home": codex, "error": e.Error()}
		} else {
			entries = mergeListing(listing, entries, byPath, &gaps)
		}
	}
	originals := map[string]any{}
	for _, r := range entries {
		if r["maintenanceSource"] != nil && r["state"] == "skill" {
			originals[norm(textValue(r["physicalPath"]))] = r["maintenanceSource"]
		}
	}
	for i, a := range entries {
		if a["state"] == "skill" && a["maintenanceSource"] == nil {
			a["maintenanceSource"] = originals[norm(textValue(a["physicalPath"]))]
		}
		for _, b := range entries[i+1:] {
			kind := "unknown"
			if a["state"] == "broken_link" || b["state"] == "broken_link" {
				kind = "broken_link"
			} else if a["state"] == "skill" && b["state"] == "skill" {
				x, ex := os.Stat(textValue(a["path"]))
				y, ey := os.Stat(textValue(b["path"]))
				if ex == nil && ey == nil {
					switch {
					case os.SameFile(x, y):
						kind = "same_original"
					case a["treeSha256"] == nil || b["treeSha256"] == nil:
					case a["treeSha256"] == b["treeSha256"]:
						kind = "identical_copy"
					default:
						kind = "different_content"
					}
				}
			}
			relations = append(relations, document{"left": a["path"], "right": b["path"], "kind": kind})
		}
	}
	report := document{"name": name, "project": project, "sourceRoot": nullable(sourcePath), "roots": inspected, "entries": entries, "relationships": relations, "gaps": gaps, "runtime": listing}
	if len(gaps) > 0 || listing["status"] == "partial" || listing["status"] == "unknown" {
		return report, 4
	}
	return report, 0
}
