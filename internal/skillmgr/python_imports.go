package skillmgr

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var pythonStdlib = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(stdlib312) {
		m[n] = true
	}
	return m
}()
var distributionSeparators = regexp.MustCompile("[-_.]+")
var requirementName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]*")
var importAliases = map[string]string{
	"cv2": "opencv-python", "docx": "python-docx", "fitz": "pymupdf", "pil": "pillow",
	"pythoncom": "pywin32", "ntsecuritycon": "pywin32", "pywintypes": "pywin32", "win32api": "pywin32",
	"win32com": "pywin32", "win32con": "pywin32", "win32process": "pywin32", "win32security": "pywin32", "yaml": "pyyaml",
}

func distName(s string) string {
	return distributionSeparators.ReplaceAllString(strings.ToLower(s), "-")
}

func pythonText(path string) (string, bool) {
	v := hostfs.NewProbe().Inspect(path, "skill source audit", "file")
	if v.Info == nil {
		return "", false
	}
	raw, e := hostfs.ReadMetadata(path, v.Info, 16<<20)
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if e != nil || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return "", false
	}
	return strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n"), true
}

func requirements(root string) (map[string]bool, error) {
	m := map[string]bool{}
	entries, e := os.ReadDir(root)
	if e != nil {
		return nil, e
	}
	for _, d := range entries {
		name := d.Name()
		if runtime.GOOS == "windows" {
			name = strings.ToLower(name)
		}
		if name != "requirements.lock" && !(strings.HasPrefix(name, "requirements") && strings.HasSuffix(name, ".txt")) {
			continue
		}
		if !d.Type().IsRegular() {
			continue
		}
		txt, ok := pythonText(filepath.Join(root, d.Name()))
		if !ok {
			continue
		}
		for _, line := range strings.Split(txt, "\n") {
			s, _, _ := strings.Cut(line, "#")
			s = strings.TrimSpace(s)
			if s == "" || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "git+") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
				continue
			}
			if name := requirementName.FindString(s); name != "" {
				m[distName(name)] = true
			}
		}
	}
	return m, nil
}

type pyLine struct {
	indent int
	tokens []string
}

func nameStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.Other_ID_Start, r)
}
func namePart(r rune) bool {
	return nameStart(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Pc, r) || unicode.Is(unicode.Other_ID_Continue, r)
}
func pyName(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return nameStart(r) &&
		!strings.Contains(" False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield ", " "+s+" ")
}
func pyPrefix(s string) bool {
	switch strings.ToLower(s) {
	case "f", "r", "u", "b", "fr", "rf", "br", "rb":
		return true
	}
	return false
}

// skipString skips ordinary, raw, triple-quoted and formatted literals. An f-string
// expression can contain its own literals, including the outer quote in Python 3.12.
func skipString(code string, start int, prefix string, depth int) (int, bool) {
	if depth > 96 {
		return start, false
	}
	prefix = strings.ToLower(prefix)
	formatted := strings.Contains(prefix, "f")
	ch := code[start]
	n := 1
	if start+2 < len(code) && code[start+1] == ch && code[start+2] == ch {
		n = 3
	}
	delim := strings.Repeat(string(ch), n)
	braces := 0
	for i := start + n; i < len(code); {
		if braces == 0 && strings.HasPrefix(code[i:], delim) {
			return i + n, true
		}
		switch code[i] {
		case '\\':
			if i+1 >= len(code) {
				return i, false
			}
			i += 2
		case '\n':
			if n == 1 && braces == 0 {
				return i, false
			}
			i++
		case '{':
			if !formatted {
				i++
				continue
			}
			if braces == 0 && i+1 < len(code) && code[i+1] == '{' {
				i += 2
				continue
			}
			braces++
			i++
		case '}':
			if formatted && braces > 0 {
				braces--
			}
			i++
		case '\'', '"':
			if braces > 0 {
				j := i
				for j > start && strings.ContainsRune("rRfFbB", rune(code[j-1])) {
					j--
				}
				next, ok := skipString(code, i, code[j:i], depth+1)
				if !ok {
					return i, false
				}
				i = next
			} else {
				i++
			}
		case '#':
			if braces == 0 {
				i++
				continue
			}
			for i < len(code) && code[i] != '\n' {
				i++
			}
		default:
			i++
		}
	}
	return len(code), false
}
func openBracket(s string) bool  { return s == "(" || s == "[" || s == "{" }
func closeBracket(s string) bool { return s == ")" || s == "]" || s == "}" }
func pairBracket(a, b string) bool {
	return a == "(" && b == ")" || a == "[" && b == "]" || a == "{" && b == "}"
}
func logicalLines(src string) ([]pyLine, bool) {
	var result []pyLine
	var tokens, brackets []string
	indent := 0
	lineStart := true
	tokenCount := 0
	finish := func() {
		if len(tokens) > 0 {
			result = append(result, pyLine{indent, tokens})
			tokens = nil
		}
		indent = 0
		lineStart = true
	}
	for i := 0; i < len(src); {
		ch := src[i]
		if ch == ' ' || ch == '\t' || ch == '\f' {
			if lineStart {
				switch ch {
				case ' ':
					indent++
				case '\t':
					indent = (indent/8 + 1) * 8
				case '\f':
					indent = 0
				}
			}
			i++
			continue
		}
		if ch == '#' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '\n' {
			if len(brackets) == 0 {
				finish()
			}
			i++
			continue
		}
		if ch == '\\' {
			if i+1 < len(src) && src[i+1] == '\n' {
				lineStart = false
				i += 2
				continue
			}
			return nil, false
		}
		lineStart = false
		r, n := utf8.DecodeRuneInString(src[i:])
		end := i + n
		token := src[i:end]
		if nameStart(r) {
			for end < len(src) {
				r, bytes := utf8.DecodeRuneInString(src[end:])
				if !namePart(r) {
					break
				}
				end += bytes
			}
			token = src[i:end]
		}
		prefix := ""
		quote := i
		if pyPrefix(token) && end < len(src) && (src[end] == '\'' || src[end] == '"') {
			prefix = token
			quote = end
		}
		if ch == '\'' || ch == '"' || prefix != "" {
			var ok bool
			end, ok = skipString(src, quote, prefix, 0)
			if !ok {
				return nil, false
			}
			token = "<string>"
		}
		if openBracket(token) {
			brackets = append(brackets, token)
		} else if closeBracket(token) {
			if len(brackets) == 0 || !pairBracket(brackets[len(brackets)-1], token) {
				return nil, false
			}
			brackets = brackets[:len(brackets)-1]
		}
		tokens = append(tokens, token)
		tokenCount++
		if tokenCount > 2_000_000 || len(brackets) > 512 {
			return nil, false
		}
		i = end
	}
	if len(brackets) != 0 {
		return nil, false
	}
	finish()
	return result, true
}

// The import grammar is deliberately implemented separately from expression text.
// Top-level if/for/with imports are required. Classes, functions and normal
// try suites are optional in the baseline's AST. TryStar is a distinct node.
type guard struct{ optional bool }
type suite struct {
	indent int
	g      *guard
}
type occurrence struct {
	module string
	guards []*guard
}

func firstStatementSep(tokens []string, sep string) int {
	nesting := 0
	for i, t := range tokens {
		if openBracket(t) {
			nesting++
		}
		if closeBracket(t) {
			nesting--
		}
		if t == sep && nesting == 0 {
			return i
		}
	}
	return len(tokens)
}
func headerKind(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	first := tokens[0]
	if first == "async" && len(tokens) > 1 {
		first = tokens[1]
	}
	switch first {
	case "try", "except", "else", "finally", "if", "elif", "while", "for", "with", "def", "class", "match", "case":
		return first
	}
	return ""
}
func readImport(tokens []string) ([]string, bool) {
	if len(tokens) == 0 {
		return nil, true
	}
	if tokens[0] != "from" && tokens[0] != "import" {
		return nil, true
	}
	at := 1
	from := tokens[0] == "from"
	relative := false
	var modules []string
	dotted := func() (string, bool) {
		if at >= len(tokens) || !pyName(tokens[at]) {
			return "", false
		}
		root := tokens[at]
		at++
		for at < len(tokens) && tokens[at] == "." {
			at++
			if at >= len(tokens) || !pyName(tokens[at]) {
				return "", false
			}
			at++
		}
		return root, true
	}
	if from {
		for at < len(tokens) && tokens[at] == "." {
			relative = true
			at++
		}
		if at < len(tokens) && tokens[at] != "import" {
			m, ok := dotted()
			if !ok {
				return nil, false
			}
			if !relative {
				modules = append(modules, m)
			}
		} else if !relative {
			return nil, false
		}
		if at >= len(tokens) || tokens[at] != "import" {
			return nil, false
		}
		at++
		if at+1 == len(tokens) && tokens[at] == "*" {
			return modules, true
		}
	}
	paren := from && at < len(tokens) && tokens[at] == "("
	if paren {
		if len(tokens) < at+3 || tokens[len(tokens)-1] != ")" {
			return nil, false
		}
		tokens = tokens[:len(tokens)-1]
		at++
	}
	for {
		if at >= len(tokens) || !pyName(tokens[at]) {
			return nil, false
		}
		if from {
			at++
		} else {
			m, ok := dotted()
			if !ok {
				return nil, false
			}
			modules = append(modules, m)
		}
		if at < len(tokens) && tokens[at] == "as" {
			at++
			if at >= len(tokens) || !pyName(tokens[at]) {
				return nil, false
			}
			at++
		}
		if at == len(tokens) {
			return modules, true
		}
		if tokens[at] != "," {
			return nil, false
		}
		at++
		if at == len(tokens) {
			return modules, paren
		}
	}
}
func importedModules(src string) (map[string]string, bool) {
	lines, ok := logicalLines(src)
	if !ok {
		return nil, false
	}
	var frames []suite
	tries := map[int]*guard{}
	var found []occurrence
	for _, line := range lines {
		for len(frames) > 0 && frames[len(frames)-1].indent >= line.indent {
			frames = frames[:len(frames)-1]
		}
		for level := range tries {
			if level > line.indent {
				delete(tries, level)
			}
		}
		guards := make([]*guard, 0, len(frames)+1)
		for _, f := range frames {
			if f.g != nil {
				guards = append(guards, f.g)
			}
		}
		t := line.tokens
		kind := headerKind(t)
		sep := firstStatementSep(t, ":")
		var current *guard
		if kind == "except" || kind == "finally" || kind == "else" {
			current = tries[line.indent]
			if kind == "except" && len(t) > 1 && t[1] == "*" && current != nil {
				current.optional = false
			}
		} else {
			delete(tries, line.indent)
			if kind == "try" {
				current = &guard{true}
				tries[line.indent] = current
			}
			if kind == "class" || kind == "def" {
				current = &guard{true}
			}
		}
		if kind != "" && sep < len(t) {
			if current != nil {
				guards = append(guards, current)
			}
			if sep+1 == len(t) {
				frames = append(frames, suite{line.indent, current})
			}
			t = t[sep+1:]
		}
		for len(t) > 0 {
			n := firstStatementSep(t, ";")
			mods, ok := readImport(t[:n])
			if !ok {
				return nil, false
			}
			for _, name := range mods {
				found = append(found, occurrence{name, guards})
			}
			if n == len(t) {
				break
			}
			t = t[n+1:]
		}
	}
	results := map[string]string{}
	for _, hit := range found {
		if results[hit.module] == "error" {
			continue
		}
		severity := "error"
		for _, g := range hit.guards {
			if g.optional {
				severity = "warning"
				break
			}
		}
		results[hit.module] = severity
	}
	return results, true
}
func auditPython(root, skill string, scripts []string, add issueWriter) {
	if len(scripts) == 0 {
		return
	}
	declared, e := requirements(root)
	if e != nil {
		add("error", "SOURCE_AUDIT_INCOMPLETE", skill, root, e.Error())
		return
	}
	local := map[string]map[string]bool{}
	sort.Strings(scripts)
	for _, script := range scripts {
		parent := filepath.Dir(script)
		siblings, seen := local[parent]
		if !seen {
			entries, e := os.ReadDir(parent)
			if e != nil {
				add("error", "SOURCE_AUDIT_INCOMPLETE", skill, parent, e.Error())
				continue
			}
			siblings = map[string]bool{}
			for _, d := range entries {
				ext := filepath.Ext(d.Name())
				if ext == ".py" || runtime.GOOS == "windows" && strings.EqualFold(ext, ".py") {
					siblings[strings.TrimSuffix(d.Name(), ext)] = true
				}
			}
			local[parent] = siblings
		}
		src, ok := pythonText(script)
		if !ok {
			add("error", "SOURCE_AUDIT_INCOMPLETE", skill, script, "Python source could not be read within the static audit budget")
			continue
		}
		imports, ok := importedModules(src)
		if !ok {
			continue
		}
		for _, n := range keys(imports) {
			if pythonStdlib[n] || siblings[n] {
				continue
			}
			dist := distName(n)
			if alias, ok := importAliases[dist]; ok {
				dist = alias
			}
			if !declared[dist] {
				add(imports[n], "RUNTIME_DEPENDENCY_UNDECLARED", skill, script, "Third-party import has no matching skill requirement declaration: "+n)
			}
		}
	}
}
