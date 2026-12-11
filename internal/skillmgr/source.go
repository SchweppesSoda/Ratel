// Package skillmgr inspects Skill sources and their deployment state.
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
	"regexp"
	"runtime"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type document = map[string]any
type options map[string][]string

func (o options) last(k string) string {
	vs := o[k]
	if len(vs) > 0 {
		return vs[len(vs)-1]
	}
	return ""
}
func (o options) enabled(k string) bool { return o.last(k) == "true" }

func errDoc(code int, err error) (any, int) {
	var configProblem configReadError
	if errors.As(err, &configProblem) {
		code = 2
	}
	state := map[int]string{2: "invalid_arguments", 3: "blocked", 4: "unknown"}[code]
	return document{"status": state, "error": err.Error(), "exit_code": code, "next_step": "Review the reported error before retrying."}, code
}

type configReadError string

func (e configReadError) Error() string { return string(e) }

func unreadableConfig(path string, err error) error {
	kind := "OSError"
	if errors.Is(err, os.ErrNotExist) {
		kind = "FileNotFoundError"
	} else if errors.Is(err, os.ErrPermission) {
		kind = "PermissionError"
	}
	return configReadError(fmt.Sprintf("Cannot read the Skill configuration at %s (%s)", path, kind))
}
func textValue(v any) string { s, _ := v.(string); return s }
func first(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
func keys[V any](m map[string]V) []string {
	ss := make([]string, 0, len(m))
	for k := range m {
		ss = append(ss, k)
	}
	sort.Strings(ss)
	return ss
}
func object(v any) document { m, _ := v.(map[string]any); return m }
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func hashBytes(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func norm(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return strings.TrimSuffix(p, "/")
}
func within(p, dir string) bool {
	p, dir = norm(p), norm(dir)
	return p == dir || strings.HasPrefix(p, dir+"/")
}
func expandPath(s, root, config string) string {
	home, _ := os.UserHomeDir()
	defaults := map[string]string{"CONFIG_DIR": filepath.Dir(config), "REPO_ROOT": root, "USERPROFILE": home, "HOME": home, "WORKBUDDY_HOME": filepath.Join(home, ".workbuddy"), "CODEX_HOME": filepath.Join(home, ".codex"), "QODERWORK_HOME": filepath.Join(home, ".qoderworkcn")}
	for i := 0; i < 10; i++ {
		v := expansion.ReplaceAllStringFunc(s, func(raw string) string {
			parts := expansion.FindStringSubmatch(raw)
			if val := first(os.Getenv(parts[1]), defaults[parts[1]], parts[2]); val != "" {
				return val
			}
			return raw
		})
		if s == v {
			break
		}
		s = v
	}
	if s == "~" {
		return home
	}
	if strings.HasPrefix(filepath.ToSlash(s), "~/") {
		return filepath.Join(home, s[2:])
	}
	return s
}

var expansion = regexp.MustCompile(`\$\{([^}:]+)(?::-(.*?))?\}`)
var front = regexp.MustCompile(`(?s)^---[ \t]*\r?\n(.*?)\r?\n---[ \t]*(?:\r?\n|$)`)

func metadata(path string) (document, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	return parseMetadata(b)
}
func parseMetadata(b []byte) (document, string, error) {
	m := front.FindSubmatchIndex(b)
	if m == nil {
		return nil, string(b), errors.New("SKILL.md must start with YAML frontmatter delimited by ---")
	}
	var d document
	if err := yaml.Unmarshal(b[m[2]:m[3]], &d); err != nil {
		return nil, string(b), fmt.Errorf("invalid YAML frontmatter: %w", err)
	}
	return d, string(b[m[1]:]), nil
}
func readJSON(path string) (document, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	val, e := readJSONValue(d)
	if e != nil {
		return nil, e
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, fmt.Errorf("unexpected trailing document in %s", path)
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a JSON object in %s", path)
	}
	return obj, nil
}
func readJSONValue(d *json.Decoder) (any, error) {
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := document{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			key, ok := k.(string)
			if !ok {
				return nil, errors.New("invalid JSON key")
			}
			if _, ok := m[key]; ok {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			m[key], e = readJSONValue(d)
			if e != nil {
				return nil, e
			}
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := readJSONValue(d)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, e = d.Token()
		return a, e
	default:
		return t, nil
	}
}

type sourceConfig struct {
	Version int `yaml:"version"`
	Repo    struct {
		Root       string `yaml:"root"`
		SkillsRoot string `yaml:"skillsRoot"`
		SkillsDir  string `yaml:"skillsDir"`
	} `yaml:"repo"`
	Targets     map[string]target `yaml:"targets"`
	SourceAudit struct {
		Shared        map[string][]string `yaml:"sharedResourceReferences"`
		ForbidDesktop bool                `yaml:"forbidDesktopResourcePaths"`
		ForbidClient  bool                `yaml:"forbidClientResourcePaths"`
	} `yaml:"sourceAudit"`
	Mounts map[string]mount `yaml:"mountPoints"`
}
type target struct {
	Root  string `yaml:"root"`
	Mount struct {
		Exclude []string `yaml:"exclude"`
	} `yaml:"mount"`
}
type mount struct {
	Root      string   `yaml:"root"`
	Project   string   `yaml:"projectRoot"`
	Manifest  string   `yaml:"discoveryManifest"`
	Include   []string `yaml:"includeSkills"`
	Exclude   []string `yaml:"excludeSkills"`
	Selection string   `yaml:"sourceSelection"`
}
type source struct {
	root, skills, config, state, configDigest string
	cfg                                       sourceConfig
	raw                                       document
	order                                     []string
	mounts                                    []string
}

func resolve(p string) (string, error) {
	p, e := filepath.Abs(p)
	if e != nil {
		return "", e
	}
	return physicalPath(p)
}
func sourceOf(o options) (*source, error) { return loadSource(o, true) }
func loadSource(o options, requireSkills bool) (*source, error) {
	c := &source{}
	cwd, e := os.Getwd()
	if e != nil {
		return nil, e
	}
	rootInput := o.last("repo_root")
	configInput := o.last("config")
	if rootInput == "" && configInput == "" {
		rootInput = cwd
		if _, e := os.Stat(filepath.Join(cwd, "config", "skill-targets.yaml")); errors.Is(e, os.ErrNotExist) {
			return nil, errors.New("Specify --repo-root for the Skill source repository")
		}
	}
	if rootInput != "" {
		rootPath := expandPath(rootInput, "", "")
		c.root, e = resolve(rootPath)
		if e != nil {
			if errors.Is(e, os.ErrNotExist) && configInput == "" {
				path, err := filepath.Abs(filepath.Join(rootPath, "config", "skill-targets.yaml"))
				if err == nil {
					return nil, unreadableConfig(path, e)
				}
			}
			return nil, e
		}
	}
	if configInput == "" {
		configInput = filepath.Join("config", "skill-targets.yaml")
	}
	if !filepath.IsAbs(configInput) {
		configInput = filepath.Join(first(c.root, cwd), configInput)
	}
	c.config, e = resolve(configInput)
	if e != nil {
		return nil, unreadableConfig(configInput, e)
	}
	b, e := os.ReadFile(c.config)
	if e != nil {
		return nil, unreadableConfig(c.config, e)
	}
	c.configDigest = hashBytes(b)
	var node yaml.Node
	if e = yaml.Unmarshal(b, &node); e != nil {
		return nil, e
	}
	if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("Config root must be a mapping")
	}
	if e = node.Decode(&c.cfg); e != nil {
		return nil, e
	}
	if e = node.Decode(&c.raw); e != nil {
		return nil, e
	}
	contents := node.Content[0].Content
	for i := 0; i < len(contents); i += 2 {
		var order *[]string
		switch contents[i].Value {
		case "targets":
			order = &c.order
		case "mountPoints":
			order = &c.mounts
		default:
			continue
		}
		vals := contents[i+1].Content
		for j := 0; j < len(vals); j += 2 {
			*order = append(*order, vals[j].Value)
		}
	}
	if decl := c.cfg.Repo.Root; decl != "" {
		decl = expandPath(decl, first(c.root, filepath.Dir(c.config)), c.config)
		if !filepath.IsAbs(decl) {
			decl = filepath.Join(filepath.Dir(c.config), decl)
		}
		p, e := resolve(decl)
		if e != nil {
			return nil, e
		}
		if c.root != "" && norm(c.root) != norm(p) {
			return nil, errors.New("Configured repo.root does not match --repo-root")
		}
		c.root = p
	}
	if c.root == "" {
		return nil, errors.New("Configuration-only use requires repo.root")
	}
	c.skills = first(c.cfg.Repo.SkillsRoot, c.cfg.Repo.SkillsDir, "skills")
	if !filepath.IsAbs(c.skills) {
		c.skills = filepath.Join(c.root, c.skills)
	}
	if requireSkills {
		physical, e := resolve(c.skills)
		if e != nil {
			return nil, e
		}
		if !within(physical, c.root) || norm(c.root) == norm(physical) || norm(physical) != norm(c.skills) {
			return nil, fmt.Errorf("Repo skills root must be a real directory inside the repository: %s", c.skills)
		}
		if st, e := os.Stat(physical); e != nil || !st.IsDir() {
			return nil, fmt.Errorf("Repo skills root is not a directory: %s", physical)
		}
	} else if !within(c.skills, c.root) || norm(c.skills) == norm(c.root) {
		return nil, fmt.Errorf("Repo skills root must be inside the repository: %s", c.skills)
	}
	home, _ := os.UserHomeDir()
	base := first(os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state"))
	if runtime.GOOS == "windows" {
		base = first(os.Getenv("LOCALAPPDATA"), filepath.Join(home, "AppData", "Local"))
	}
	c.state = first(os.Getenv("WORK_SKILLS_STATE_DIR"), filepath.Join(base, "work-skills", hashBytes([]byte(norm(c.root)))[:20]))
	c.state, e = filepath.Abs(c.state)
	return c, e
}
func (s *source) manifest() (document, error) {
	id := hashBytes([]byte(norm(s.root)))
	path := filepath.Join(s.state, "manifest.json")
	m, e := readJSON(path)
	if errors.Is(e, os.ErrNotExist) {
		return document{"version": 1, "repoId": id, "repoRoot": s.root, "consumers": document{}, "backups": document{}}, nil
	}
	if e != nil {
		return nil, e
	}
	if m["version"] != json.Number("1") || m["repoId"] != id || norm(textValue(m["repoRoot"])) != norm(s.root) || object(m["consumers"]) == nil || object(m["backups"]) == nil {
		return nil, fmt.Errorf("Unsupported or mismatched state manifest: %s", path)
	}
	return m, nil
}
func (s *source) list() ([]string, []string, error) {
	entries, e := os.ReadDir(s.skills)
	if e != nil {
		return nil, nil, e
	}
	names, warnings := []string{}, []string{}
	for _, v := range entries {
		path := filepath.Join(s.skills, v.Name())
		if v.Type()&os.ModeSymlink != 0 || v.Type()&os.ModeIrregular != 0 {
			return nil, nil, fmt.Errorf("Linked/reparse entries are forbidden in the only source tree: %s", path)
		}
		if !v.IsDir() {
			continue
		}
		st, e := os.Lstat(filepath.Join(path, "SKILL.md"))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, nil, e
		}
		if st != nil && st.Mode().IsRegular() {
			names = append(names, v.Name())
		} else {
			warnings = append(warnings, fmt.Sprintf("Skipping source directory without SKILL.md: %s", path))
		}
	}
	if len(names) == 0 {
		return nil, nil, fmt.Errorf("No source skills found under: %s", s.skills)
	}
	return names, warnings, nil
}
