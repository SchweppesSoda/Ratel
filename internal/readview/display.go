package readview

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

func extension(r rune) bool {
	return unicode.IsMark(r) || r >= 0xfe00 && r <= 0xfe0f || r >= 0xe0100 && r <= 0xe01ef || r >= 0x1f3fb && r <= 0x1f3ff || r >= 0xe0020 && r <= 0xe007f
}
func regional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
func glyphWidth(r rune) int {
	if r <= 31 || r >= 127 && r <= 159 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	i := sort.Search(len(wide), func(i int) bool { return wide[i][1] >= r })
	if i < len(wide) && wide[i][0] <= r {
		return 2
	}
	return 1
}
func escaped(r rune) (string, int) {
	switch r {
	case '\r':
		return "\\r", 2
	case '\n':
		return "\\n", 2
	case '\t':
		return "\\t", 2
	}
	if r <= 31 || r >= 127 && r <= 159 {
		return fmt.Sprintf("\\x%02x", r), 4
	}
	if r == 0x61c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x2028 || r == 0x2029 {
		return fmt.Sprintf("\\u%04x", r), 6
	}
	return string(r), glyphWidth(r)
}

type unit struct {
	text  string
	width int
}

func single(s string, limit int) string {
	text := []rune(s)
	units := []unit{}
	total := 0
	for i := 0; i < len(text); {
		at := i
		i++
		if regional(text[at]) && i < len(text) && regional(text[i]) {
			i++
		}
		for i < len(text) {
			if extension(text[i]) {
				i++
				continue
			}
			if text[i] == 0x200d && i+1 < len(text) {
				i += 2
				continue
			}
			break
		}
		var buf strings.Builder
		count, maxWidth := 0, 0
		forceWide := false
		escapedControl := false
		for _, r := range text[at:i] {
			word, width := escaped(r)
			buf.WriteString(word)
			count += width
			if width > maxWidth {
				maxWidth = width
			}
			forceWide = forceWide || regional(r) || r == 0xfe0f
			escapedControl = escapedControl || width > 2
		}
		w := maxWidth
		if escapedControl {
			w = count
		} else if forceWide {
			w = 2
		}
		units = append(units, unit{buf.String(), w})
		total += w
		if limit > 0 && total > limit {
			break
		}
	}
	var b strings.Builder
	truncated := limit > 0 && total > limit
	if truncated {
		limit--
		total = 0
	}
	for _, u := range units {
		if truncated && total+u.width > limit {
			break
		}
		b.WriteString(u.text)
		if truncated {
			total += u.width
		}
	}
	if truncated {
		b.WriteRune('…')
	}
	return b.String()
}
func display(v any, width int) string {
	s := single(str(v), width)
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}

var descendant = regexp.MustCompile(`(?i)\b(?:spawned descendant (?:threads?|conversations?)|spawned descendants?|descendant threads?|descendants?)\b`)

func human(s string) string {
	if strings.Contains(strings.ToLower(s), "conflicting codex executable hints") {
		return "Multiple Codex executables were found for this home. Select the matching executable with --codex-bin PATH"
	}
	return single(descendant.ReplaceAllString(s, "child conversation"), 240)
}
func shortID(s string) string {
	r := []rune(single(s, 0))
	if len(r) <= 12 {
		return string(r)
	}
	return string(r[:8]) + "..." + string(r[len(r)-4:])
}
