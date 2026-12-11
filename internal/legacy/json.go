// Package legacy reads the Python manager's frozen journals and maintains
// reviewed recovery metadata under the same physical store lock.
package legacy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type doc = map[string]any

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// The standard decoder accepts duplicate keys and replaces broken UTF-16.
// Both would change the meaning of a hashed document.
func checkText(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8 in journal")
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) || data[i] != 'u' || i+4 >= len(data) {
			continue
		}
		n, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		if err != nil {
			return err
		}
		i += 4
		if n < 0xd800 || n > 0xdfff {
			continue
		}
		if n > 0xdbff || i+6 >= len(data) || string(data[i+1:i+3]) != "\\u" {
			return errors.New("unpaired UTF-16 surrogate")
		}
		lo, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
		if err != nil || lo < 0xdc00 || lo > 0xdfff {
			return errors.New("unpaired UTF-16 surrogate")
		}
		i += 6
	}
	return nil
}

func decode(data []byte) (any, error) {
	if err := checkText(data); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	v, e := value(d, 0)
	if e != nil {
		return nil, e
	}
	if _, e = d.Token(); !errors.Is(e, io.EOF) {
		return nil, errors.New("trailing data in JSON document")
	}
	return v, nil
}

func value(d *json.Decoder, depth int) (any, error) {
	if depth > 512 {
		return nil, errors.New("JSON exceeds the supported nesting depth")
	}
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		m := doc{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			name, ok := k.(string)
			if !ok {
				return nil, errors.New("object key is not a string")
			}
			if _, ok = m[name]; ok {
				return nil, fmt.Errorf("duplicate JSON key: %s", name)
			}
			m[name], e = value(d, depth+1)
			if e != nil {
				return nil, e
			}
		}
		_, err = d.Token()
		return m, err
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := value(d, depth+1)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, err = d.Token()
		return a, err
	default:
		return tok, nil
	}
}

func text(v any) string   { s, _ := v.(string); return s }
func obj(v any) doc       { m, _ := v.(doc); return m }
func list(v any) []any    { a, _ := v.([]any); return a }
func nonempty(v any) bool { s, ok := v.(string); return ok && s != "" }
func boolean(v any) bool  { _, ok := v.(bool); return ok }
func has(s string, items ...string) bool {
	for _, x := range items {
		if s == x {
			return true
		}
	}
	return false
}
func numberEq(v any, n int) bool { return v == json.Number(strconv.Itoa(n)) }
func copyDoc(v doc) doc {
	r := doc{}
	for k, x := range v {
		r[k] = x
	}
	return r
}

func canonical(v any) ([]byte, error) {
	// Convert locally-constructed integer and slice types to the same tree
	// as decoded documents. json.Number keeps historical numeric spelling.
	data, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	item, e := decode(data)
	if e != nil {
		return nil, e
	}
	var b bytes.Buffer
	e = encode(&b, item)
	return b.Bytes(), e
}
func encode(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case doc:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, k)
			b.WriteByte(':')
			if err := encode(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, a := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encode(b, a); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case string:
		writeString(b, x)
	case json.Number:
		raw := string(x)
		if strings.ContainsAny(raw, ".Ee") {
			f, e := strconv.ParseFloat(raw, 64)
			if e != nil || math.IsInf(f, 0) {
				return errors.New("invalid frozen floating-point number")
			}
			mag := math.Abs(f)
			if mag == 0 || mag >= 1e-4 && mag < 1e16 {
				raw = strconv.FormatFloat(f, 'f', -1, 64)
				if !strings.Contains(raw, ".") {
					raw += ".0"
				}
			} else {
				raw = strconv.FormatFloat(f, 'e', -1, 64)
			}
		} else if raw == "-0" {
			raw = "0"
		}
		b.WriteString(raw)
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case nil:
		b.WriteString("null")
	default:
		return fmt.Errorf("unsupported JSON value %T", x)
	}
	return nil
}
func writeString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\b':
			b.WriteString("\\b")
		case '\t':
			b.WriteString("\\t")
		case '\r':
			b.WriteString("\\r")
		case '\f':
			b.WriteString("\\f")
		case '\n':
			b.WriteString("\\n")
		default:
			if r < 32 {
				fmt.Fprintf(b, "\\u%04x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
func digest(m doc, omit string) (string, error) {
	data := copyDoc(m)
	delete(data, omit)
	raw, e := canonical(data)
	if e != nil {
		return "", e
	}
	return hashBytes(raw), nil
}
func hashOK(m doc, key string) bool { h, e := digest(m, key); return e == nil && text(m[key]) == h }

// CanonicalJSON uses the historical Python UTF-8 string and numeric representations.
func CanonicalJSON(value any) ([]byte, error) { return canonical(value) }
