package herdr

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Go's JSON reader normally replaces unmatched UTF-16 surrogate escapes by
// U+FFFD. A persisted approval must distinguish malformed input from that rune.
func validEscapes(raw []byte) bool {
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		if i+5 > len(raw) {
			return false
		}
		u, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if u >= 0xdc00 && u <= 0xdfff {
			return false
		}
		if u < 0xd800 || u > 0xdbff {
			continue
		}
		if i+7 > len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		lo, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if e != nil || lo < 0xdc00 || lo > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
func readValue(d *json.Decoder, depth int, nodes *int) (any, error) {
	*nodes++
	if *nodes > 100000 || depth > 64 {
		return nil, errors.New("herdr_json_budget_exceeded")
	}
	tok, e := d.Token()
	if e != nil {
		return nil, errors.New("herdr_json_invalid")
	}
	switch tok {
	case json.Delim('{'):
		m := obj{}
		for d.More() {
			key, e := d.Token()
			if e != nil {
				return nil, errors.New("herdr_json_invalid")
			}
			s, ok := key.(string)
			if !ok {
				return nil, errors.New("herdr_json_invalid")
			}
			if _, duplicate := m[s]; duplicate {
				return nil, errors.New("herdr_json_invalid")
			}
			m[s], e = readValue(d, depth+1, nodes)
			if e != nil {
				return nil, e
			}
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		items := []any{}
		for d.More() {
			v, e := readValue(d, depth+1, nodes)
			if e != nil {
				return nil, e
			}
			items = append(items, v)
		}
		_, e = d.Token()
		return items, e
	default:
		return tok, nil
	}
}

func quoted(buf *bytes.Buffer, s string) {
	const hex = "0123456789abcdef"
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			buf.WriteByte('\\')
			buf.WriteRune(r)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 32 {
				buf.WriteString(`\u00`)
				buf.WriteByte(hex[r>>4])
				buf.WriteByte(hex[r&15])
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

// Herdr first widens f32 to a serde_json Value (f64). zmij emits the
// shortest round-tripping decimals, retains .0 for fixed integral floats,
// and prints signed exponents without zero padding.
func serdeFloat(v float64) string {
	if v == 0 || math.Abs(v) >= 1e-5 && math.Abs(v) < 1e16 {
		s := strconv.FormatFloat(v, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	s := strconv.FormatFloat(v, 'e', -1, 64)
	mantissa, exponent, _ := strings.Cut(s, "e")
	n, _ := strconv.Atoi(exponent)
	if n >= 0 {
		return mantissa + "e+" + strconv.Itoa(n)
	}
	return mantissa + "e" + strconv.Itoa(n)
}

func appendCanonical(buf *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case string:
		quoted(buf, x)
	case bool:
		buf.WriteString(strconv.FormatBool(x))
	case uint64:
		buf.WriteString(strconv.FormatUint(x, 10))
	case float64:
		buf.WriteString(serdeFloat(x))
	case []string:
		buf.WriteByte('[')
		for i, s := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			quoted(buf, s)
		}
		buf.WriteByte(']')
	case []any:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			appendCanonical(buf, item)
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			quoted(buf, k)
			buf.WriteByte(':')
			appendCanonical(buf, x[k])
		}
		buf.WriteByte('}')
	default:
		panic("unexpected normalized Herdr field")
	}
}
