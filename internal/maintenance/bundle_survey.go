package maintenance

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/pytext"
)

func bundleNames(path string) ([]string, error) {
	ss, over, e := readNames(path, entryBudget)
	if e != nil {
		return nil, e
	}
	if over {
		return nil, errors.New("bundle_entry_budget")
	}
	sort.Strings(ss)
	for _, name := range ss {
		if !validRelative(name) || strings.Contains(name, "/") {
			return nil, errors.New("bundle_reference_nonlocal_or_ambiguous")
		}
	}
	return ss, nil
}

func bundleKey(path string) (fileKey, error) {
	_, id, e := plain(path)
	if e != nil {
		return fileKey{}, e
	}
	return keyOf(id), nil
}

func bundleParents(path string) []string {
	chain := []string{path}
	for {
		dir := filepath.Dir(path)
		if dir == path {
			break
		}
		chain = append(chain, dir)
		path = dir
	}
	return chain
}

func bundleResolve(path string, pointers object) (string, error) {
	seen := map[string]bool{}
	for range 32 {
		path = hostfs.Local(path)
		if path == "" {
			return "", errors.New("bundle_reference_nonlocal_or_ambiguous")
		}
		chain := bundleParents(path)
		again := false
		for i := len(chain) - 1; i >= 0; i-- {
			part := chain[i]
			st, e := os.Lstat(part)
			if e != nil {
				return "", e
			}
			if !redirected(st) {
				continue
			}
			if seen[part] {
				return "", errors.New("bundle_reference_cycle")
			}
			seen[part] = true
			proof, _, e := bundleLink(part)
			if e != nil {
				return "", e
			}
			if before, ok := pointers[part]; ok && !eq(before, proof) {
				return "", errors.New("bundle_reference_changed")
			}
			pointers[part] = proof
			dst := value(proof["target"])
			if isWindows {
				dst = strings.TrimPrefix(dst, `\\?\`)
			}
			if !filepath.IsAbs(dst) {
				dst = filepath.Join(filepath.Dir(part), dst)
			}
			dst = hostfs.Local(dst)
			if dst == "" {
				return "", errors.New("bundle_reference_nonlocal_or_ambiguous")
			}
			tail, e := filepath.Rel(part, path)
			if e != nil {
				return "", e
			}
			path = filepath.Join(dst, tail)
			again = true
			break
		}
		if !again {
			return path, nil
		}
	}
	return "", errors.New("bundle_reference_chain_budget")
}

func bundleContaining(path string, versions map[fileKey]string, allowMissing bool) (string, error) {
	for _, candidate := range bundleParents(path) {
		k, e := bundleKey(candidate)
		if allowMissing && os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if s := versions[k]; s != "" {
			return s, nil
		}
	}
	return "", nil
}

func bundleCandidates(root string) ([]string, error) {
	candidates := []string{}
	if strings.EqualFold(filepath.Base(filepath.Dir(root)), "cindy") {
		for _, brand := range []string{"CindyGlobal", "Cindy", "CindyDev", "xdt-maker"} {
			base := filepath.Join(filepath.Dir(filepath.Dir(root)), brand)
			for _, tail := range []string{"managed-agent-skills/cindy/skills", "claude-home/skills", "codex-home/skills", "pi-agent-home/skills"} {
				candidates = append(candidates, filepath.Join(base, filepath.FromSlash(tail)))
			}
		}
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	base := os.Getenv("APPDATA")
	if isWindows && base == "" {
		base = filepath.Join(home, "AppData", "Roaming")
	}
	if runtime.GOOS == "darwin" {
		base = filepath.Join(home, "Library", "Application Support")
	} else if !isWindows {
		base = os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(home, ".config")
		}
	}
	defaultRoot := filepath.Join(base, "Cindy", "shared-system-skills")
	if root == defaultRoot || isWindows && strings.EqualFold(root, defaultRoot) {
		codex := os.Getenv("CODEX_HOME")
		if codex == "" {
			codex = filepath.Join(home, ".codex")
		}
		candidates = append(candidates, filepath.Join(codex, "skills"))
		for _, tail := range []string{".agents/skills", ".claude/skills", ".codex/skills", ".pi/agent/skills"} {
			candidates = append(candidates, filepath.Join(home, filepath.FromSlash(tail)))
		}
	}
	return sortedSet(candidates), nil
}

func bundleDefaults(root string) ([]string, error) {
	candidates, err := bundleCandidates(root)
	if err != nil {
		return nil, err
	}
	found := []string{}
	for _, p := range candidates {
		_, e := os.Lstat(p)
		if os.IsNotExist(e) {
			// A separately published manifest can outlive the skills folder.
			p = filepath.Join(filepath.Dir(p), "skills.json")
			_, e = os.Lstat(p)
		}
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		found = append(found, p)
	}
	return sortedSet(found), nil
}

func bundleManifest(path string) (object, []string, error) {
	proof, b, e := fileProof(filepath.Dir(path), filepath.Base(path), smallBudget, smallBudget)
	if e != nil {
		return nil, nil, e
	}
	valueJSON, e := hostfs.DecodeJSON(b)
	obj := mapValue(valueJSON)
	items, ok := obj["entries"].([]any)
	if e != nil || len(obj) != 1 || !ok {
		return nil, nil, errors.New("bundle_discovery_manifest_unrecognized")
	}
	if len(items) > entryBudget {
		return nil, nil, errors.New("bundle_consumer_scan_budget")
	}
	roots := []string{}
	for _, item := range items {
		row := mapValue(item)
		p := value(row["path"])
		if len(row) != 1 || hostfs.Local(p) == "" {
			return nil, nil, errors.New("bundle_discovery_manifest_entry_unrecognized")
		}
		roots = append(roots, p)
	}
	return proof, roots, nil
}

type consumerEntry struct {
	path, source string
	declared     bool
}

func bundleSurvey(root string, roots []string, versions map[fileKey]string) (object, error) {
	pointers, manifests, slots, refs := object{}, object{}, object{}, object{}
	if _, e := bundleResolve(filepath.Join(root, ".active"), pointers); e != nil {
		return nil, e
	}
	versionsRoot := filepath.Join(root, ".versions")
	storeKey, e := bundleKey(versionsRoot)
	if e != nil {
		return nil, e
	}
	parents := map[fileKey]bool{}
	for _, v := range bundleParents(root) {
		k, e := bundleKey(v)
		if e != nil {
			return nil, e
		}
		parents[k] = true
	}
	pending := []consumerEntry{}
	for _, r := range roots {
		pending = append(pending, consumerEntry{r, r, true})
	}
	for _, r := range roots {
		if pytext.Casefold(filepath.Base(r)) == "skills.json" {
			continue
		}
		p := filepath.Join(filepath.Dir(r), "skills.json")
		if _, ok := slots[p]; ok {
			continue
		}
		_, e := os.Lstat(p)
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		slots[p] = e == nil
		if e == nil {
			pending = append(pending, consumerEntry{p, p, true})
		}
	}
	visited := map[fileKey]bool{}
	directories := []object{}
	seen := 0
	for len(pending) > 0 {
		i := len(pending) - 1
		cur := pending[i]
		pending = pending[:i]
		path, e := bundleResolve(cur.path, pointers)
		if e != nil {
			return nil, e
		}
		info, id, e := plain(path)
		if e != nil {
			return nil, e
		}
		key := keyOf(id)
		if key == storeKey {
			return nil, errors.New("bundle_consumer_exposes_entire_version_store")
		}
		if parents[key] {
			return nil, errors.New("bundle_consumer_root_contains_version_store")
		}
		ref, e := bundleContaining(path, versions, false)
		if e != nil {
			return nil, e
		}
		if ref != "" {
			refs[ref] = sortedSet(append(stringValues(refs[ref]), cur.source))
			continue
		}
		if !info.IsDir() {
			isManifest := pytext.Casefold(filepath.Base(cur.path)) == "skills.json"
			if cur.declared || isManifest {
				if !info.Mode().IsRegular() || !isManifest {
					return nil, errors.New("bundle_consumer_directory_or_skills_json_required")
				}
				if _, ok := manifests[path]; !ok {
					proof, sources, e := bundleManifest(path)
					if e != nil {
						return nil, e
					}
					manifests[path] = proof
					for _, s := range sources {
						pending = append(pending, consumerEntry{s, cur.path, true})
					}
				}
			}
			continue
		}
		if visited[key] {
			continue
		}
		visited[key] = true
		children, e := bundleNames(path)
		if e != nil {
			return nil, e
		}
		seen += len(children) + 1
		if seen > entryBudget {
			return nil, errors.New("bundle_consumer_scan_budget")
		}
		entries := object{}
		for _, name := range children {
			child := filepath.Join(path, name)
			st, e := os.Lstat(child)
			if e != nil {
				return nil, e
			}
			kind := 0100000
			var identity []any
			link := redirected(st)
			if link {
				proof, symlink, e := bundleLink(child)
				if e != nil {
					return nil, e
				}
				identity = proof["identity"].([]any)
				if symlink {
					kind = 0120000
				} else if proof["directory"] == true {
					kind = 0040000
				}
			} else {
				_, childID, e := plain(child)
				if e != nil {
					return nil, e
				}
				identity = jsonID(childID)
				if st.IsDir() {
					kind = 0040000
				}
			}
			entries[name] = []any{kind, link, identity[0], identity[1]}
			if link || kind == 0040000 || pytext.Casefold(name) == "skills.json" {
				source := cur.source
				if link {
					source = child
				}
				pending = append(pending, consumerEntry{child, source, false})
			}
		}
		after, e := bundleNames(path)
		if e != nil || !eq(children, after) {
			return nil, errors.New("bundle_consumer_directory_changed")
		}
		final, e := bundleKey(path)
		if e != nil || final != key {
			return nil, errors.New("bundle_consumer_directory_changed")
		}
		directories = append(directories, object{"path": path, "identity": jsonID(id), "entries": entries})
		if len(pending) > entryBudget {
			return nil, errors.New("bundle_consumer_scan_budget")
		}
	}
	return object{"pointers": pointers, "directories": directories, "manifests": manifests, "manifest_slots": slots, "roots": roots, "references": refs}, nil
}
