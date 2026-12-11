package skillmgr

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var skillID = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
var linkRef = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
var tickRef = regexp.MustCompile("\x60([^\x60\\r\\n]+)\x60")
var isResource = regexp.MustCompile(`(?i)^(?:\./)?(?:scripts|references|assets|specs)[/\\]`)
var scriptCmd = regexp.MustCompile(`(?i)^["']?((?:\./)?scripts[/\\].+?\.(?:py|ps1|sh))(?:["']?(?:\s|$))`)
var forbidden = []struct {
	code, description string
	pattern           *regexp.Regexp
}{
	{"SANDBOX_BYPASS", "sandbox bypass instruction", regexp.MustCompile(`(?i)dangerouslyDisableSandbox|--dangerously-skip-permissions`)},
	{"CLIENT_SCRIPT_PATH", "client-specific bundled-resource path", regexp.MustCompile("(?i)(?:\\.workbuddy|\\.codex|\\.qoderworkcn)[/\\\\]skills[/\\\\][^\\s\x60'\"]+[/\\\\](?:scripts|references|assets)[/\\\\]")},
	{"DESKTOP_RESOURCE_PATH", "desktop resource path", regexp.MustCompile(`(?i)(?:[A-Za-z]:)?[/\\](?:Users[/\\][^/\\]+[/\\])?(?:Desktop|桌面)[/\\]`)},
	{"UNSAFE_RM", "unsafe shell deletion instruction", regexp.MustCompile(`(?i)\bbash\s+(?:-lc\s+)?['"]?rm\s+-rf\b`)},
}

type issueWriter func(string, string, string, string, string)

func checkMeta(skill, p string, m document, add issueWriter) {
	report := func(code, msg string) { add("error", code, skill, p, msg) }
	known := []string{"name", "description", "license", "compatibility", "metadata", "allowed-tools"}
	extras := []string{}
	for _, k := range keys(m) {
		if !slices.Contains(known, k) {
			extras = append(extras, k)
		}
	}
	if len(extras) > 0 {
		add("warning", "FRONTMATTER_UNKNOWN_FIELDS", skill, p, "client/extension fields are retained and should be ignored when unsupported: "+strings.Join(extras, ", "))
	}
	name := textValue(m["name"])
	switch {
	case strings.TrimSpace(name) == "":
		report("FRONTMATTER_NAME", "name must be a non-empty string")
	case name != skill:
		report("NAME_FOLDER_MISMATCH", fmt.Sprintf("frontmatter name '%s' must match folder '%s'", name, skill))
	case len(name) > 63 || !skillID.MatchString(name):
		report("SKILL_NAME_INVALID", "name must be lowercase hyphen-case and shorter than 64 characters")
	}
	desc := textValue(m["description"])
	if strings.TrimSpace(desc) == "" || utf8.RuneCountInString(desc) > 1024 {
		report("FRONTMATTER_DESCRIPTION", "description must be a non-empty string of at most 1024 characters")
	}
	if v, ok := m["license"]; ok && strings.TrimSpace(textValue(v)) == "" {
		report("FRONTMATTER_LICENSE", "license must be a non-empty string when present")
	}
	if v, ok := m["compatibility"]; ok && (strings.TrimSpace(textValue(v)) == "" || utf8.RuneCountInString(textValue(v)) > 500) {
		report("FRONTMATTER_COMPATIBILITY", "compatibility must be a non-empty string of at most 500 characters")
	}
	if v, ok := m["metadata"]; ok {
		d := object(v)
		valid := d != nil
		for _, vv := range d {
			if _, ok := vv.(string); !ok {
				valid = false
			}
		}
		if !valid {
			report("FRONTMATTER_METADATA", "metadata must map string keys to string values")
		}
	}
	if v, ok := m["allowed-tools"]; ok {
		if _, ok := v.(string); !ok {
			report("FRONTMATTER_ALLOWED_TOOLS", "allowed-tools must be a space-delimited string when present")
		}
	}
}
func references(body string) []string {
	result := map[string]bool{}
	for _, m := range linkRef.FindAllStringSubmatch(body, -1) {
		ss := strings.Fields(strings.TrimSpace(strings.Trim(m[1], "<>")))
		if len(ss) > 0 {
			result[ss[0]] = true
		}
	}
	for _, m := range tickRef.FindAllStringSubmatch(body, -1) {
		s := strings.TrimSpace(m[1])
		if a := scriptCmd.FindStringSubmatch(s); a != nil {
			s = a[1]
		}
		if isResource.MatchString(s) {
			result[s] = true
		}
	}
	return keys(result)
}
func (s *source) checkReference(skill, source, raw string, add issueWriter) {
	for _, prefix := range []string{"#", "http://", "https://", "mailto:", "skill://"} {
		if strings.HasPrefix(raw, prefix) {
			return
		}
	}
	v, _, _ := strings.Cut(raw, "#")
	v, _, _ = strings.Cut(v, "?")
	v, err := url.PathUnescape(v)
	if err != nil {
		return
	}
	v = strings.ReplaceAll(strings.Trim(strings.TrimSpace(v), "<>"), "\\", "/")
	if v == "" || strings.ContainsAny(v, "<>*{}") || filepath.IsAbs(v) || (len(v) > 2 && v[1] == ':') || strings.HasPrefix(v, "//") {
		return
	}
	root := filepath.Join(s.skills, skill)
	base := filepath.Dir(source)
	if isResource.MatchString(v) {
		base = root
	}
	candidate := filepath.Join(base, filepath.FromSlash(v))
	final, e := filepath.EvalSymlinks(candidate)
	if e != nil {
		final = candidate
	}
	if !within(final, root) {
		allowed := false
		for _, a := range s.cfg.SourceAudit.Shared[skill] {
			expected := filepath.Join(s.skills, filepath.FromSlash(a))
			if norm(expected) == norm(final) && norm(expected) == norm(filepath.Join(filepath.Dir(source), v)) {
				if _, err := os.Stat(filepath.Join(s.skills, strings.Split(filepath.ToSlash(a), "/")[0], "SKILL.md")); err == nil {
					allowed = true
				}
			}
		}
		if !allowed {
			add("error", "REFERENCE_ESCAPE", skill, source, "reference escapes skill directory: "+raw)
			return
		}
	}
	if _, err := os.Stat(final); err != nil {
		add("error", "REFERENCE_MISSING", skill, source, "referenced file does not exist: "+raw)
	}
}
func (s *source) audit() (any, int) {
	skills, skipped, e := s.list()
	if e != nil {
		return errDoc(2, e)
	}
	issues := []document{}
	nerrors, nwarnings := 0, 0
	add := func(level, code, skill, path, message string) {
		issues = append(issues, document{"severity": level, "code": code, "skill": skill, "path": path, "message": message})
		if level == "error" {
			nerrors++
		} else {
			nwarnings++
		}
	}
	for _, w := range skipped {
		add("warning", "SOURCE_DIRECTORY_SKIPPED", "repo", s.skills, w)
	}
	for _, skill := range skills {
		root := filepath.Join(s.skills, skill)
		skillDoc := filepath.Join(root, "SKILL.md")
		meta, body, e := metadata(skillDoc)
		if e != nil {
			add("error", "FRONTMATTER_INVALID", skill, skillDoc, e.Error())
		}
		checkMeta(skill, skillDoc, meta, add)
		agentPath := filepath.Join(root, "agents", "openai.yaml")
		if b, e := os.ReadFile(agentPath); e == nil {
			var info document
			e = yaml.Unmarshal(b, &info)
			intf := object(info["interface"])
			if e != nil || intf == nil {
				add("error", "OPENAI_YAML_INVALID", skill, agentPath, "top-level interface mapping is required")
			} else {
				for _, k := range []string{"display_name", "short_description", "default_prompt"} {
					if strings.TrimSpace(textValue(intf[k])) == "" {
						add("error", "OPENAI_INTERFACE_FIELD", skill, agentPath, fmt.Sprintf("interface.%s must be a non-empty string", k))
					}
				}
				if s, ok := intf["short_description"].(string); ok {
					n := utf8.RuneCountInString(strings.TrimSpace(s))
					if n < 25 || n > 64 {
						add("error", "OPENAI_SHORT_DESCRIPTION", skill, agentPath, "interface.short_description must be 25-64 characters")
					}
				}
				if s, ok := intf["default_prompt"].(string); ok && !strings.Contains(s, "$"+skill) {
					add("error", "OPENAI_DEFAULT_PROMPT", skill, agentPath, "interface.default_prompt must mention $"+skill)
				}
				for _, k := range []string{"icon_small", "icon_large"} {
					if v, ok := intf[k].(string); ok {
						s.checkReference(skill, agentPath, v, add)
					}
				}
			}
		} else if !os.IsNotExist(e) {
			add("error", "OPENAI_YAML_INVALID", skill, agentPath, e.Error())
		}
		refs, texts, pyScripts := []string{}, []string{}, []string{}
		e = filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Type()&os.ModeSymlink != 0 || d.Type()&os.ModeIrregular != 0 {
				return fmt.Errorf("Unsupported linked audit resource: %s", p)
			}
			if !d.Type().IsRegular() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext == ".md" {
				refs = append(refs, p)
			}
			if slices.Contains([]string{".md", ".txt", ".yaml", ".yml", ".py", ".ps1", ".sh"}, ext) {
				texts = append(texts, p)
			}
			if ext == ".py" && within(p, filepath.Join(root, "scripts")) {
				pyScripts = append(pyScripts, p)
			}
			return nil
		})
		if e != nil {
			add("error", "SOURCE_AUDIT_INCOMPLETE", skill, root, e.Error())
		}
		for _, p := range refs {
			content := body
			if p != skillDoc {
				b, e := os.ReadFile(p)
				if e != nil {
					add("error", "SOURCE_AUDIT_INCOMPLETE", skill, p, e.Error())
					continue
				}
				content = string(b)
			}
			for _, raw := range references(content) {
				s.checkReference(skill, p, raw, add)
			}
		}
		for _, p := range texts {
			b, e := os.ReadFile(p)
			if e != nil {
				add("error", "SOURCE_AUDIT_INCOMPLETE", skill, p, e.Error())
				continue
			}
			for _, rule := range forbidden {
				if rule.code == "CLIENT_SCRIPT_PATH" && !s.cfg.SourceAudit.ForbidClient || rule.code == "DESKTOP_RESOURCE_PATH" && !s.cfg.SourceAudit.ForbidDesktop {
					continue
				}
				if rule.pattern.Match(b) {
					add("error", rule.code, skill, p, rule.description)
				}
			}
		}
		auditPython(root, skill, pyScripts, add)
	}
	code := 0
	if nerrors > 0 {
		code = 3
	}
	return document{"repoRoot": s.root, "skillsRoot": s.skills, "skills": skills, "issues": issues, "errors": nerrors, "warnings": nwarnings, "staticErrors": nerrors, "systemPython": document{"status": "not-requested", "errors": []string{}, "executable": nil, "selectedExecutable": nil, "returnCode": 0, "errorCount": 0}}, code
}
