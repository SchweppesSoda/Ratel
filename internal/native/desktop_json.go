package native

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Ownership paths participate in the original snapshot fingerprint in JSON
// insertion order. None of their names or values are returned by the facade.
type desktopField struct {
	key   string
	child *desktopValue
}
type desktopValue struct {
	text   string
	kind   byte
	fields []desktopField
	items  []*desktopValue
}

func parseDesktopJSON(raw []byte) (*desktopValue, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("invalid UTF-8 in Codex Desktop state")
	}
	// encoding/json replaces isolated UTF-16 surrogates. Reject them before
	// decoding ordered keys that contribute to the original approval digest.
	if bytes.Contains(raw, []byte(`\u`)) {
		if _, err := hostfs.DecodeJSON(raw); err != nil {
			return nil, err
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	count := 0
	var parse func(int) (*desktopValue, error)
	parse = func(depth int) (*desktopValue, error) {
		count++
		if depth > 96 || count > 200000 {
			return nil, errors.New("Codex Desktop global state exceeds inspection budget")
		}
		tok, e := dec.Token()
		if e != nil {
			return nil, e
		}
		v := &desktopValue{}
		switch x := tok.(type) {
		case string:
			v.kind = 's'
			v.text = x
		case json.Delim:
			v.kind = byte(x)
			switch x {
			case '{':
				seen := map[string]bool{}
				for dec.More() {
					key, e := dec.Token()
					if e != nil {
						return nil, e
					}
					k, ok := key.(string)
					if !ok || seen[k] {
						return nil, errors.New("duplicate or malformed Codex Desktop state key")
					}
					seen[k] = true
					child, e := parse(depth + 1)
					if e != nil {
						return nil, e
					}
					v.fields = append(v.fields, desktopField{k, child})
				}
			case '[':
				for dec.More() {
					child, e := parse(depth + 1)
					if e != nil {
						return nil, e
					}
					v.items = append(v.items, child)
				}
			default:
				return nil, errors.New("invalid Codex Desktop global state delimiter")
			}
			if _, e = dec.Token(); e != nil {
				return nil, e
			}
		}
		return v, nil
	}
	v, e := parse(0)
	if e != nil {
		return nil, e
	}
	if _, e = dec.Token(); e != io.EOF {
		return nil, errors.New("multiple Codex Desktop global state values")
	}
	return v, nil
}
func desktopRefs(v *desktopValue, id string, budget *int) ([]string, error) {
	refs := []string{}
	var scan func(*desktopValue, string) error
	scan = func(n *desktopValue, path string) error {
		*budget -= 1 + len(path)/128
		if *budget < 0 {
			return errors.New("Codex Desktop reference budget exceeded")
		}
		for _, f := range n.fields {
			p := path + "." + f.key
			if strings.Contains(f.key, id) {
				refs = append(refs, "key:"+p)
				continue
			}
			if f.child.kind == 's' && f.child.text == id {
				refs = append(refs, "value:"+p)
				continue
			}
			if e := scan(f.child, p); e != nil {
				return e
			}
		}
		for i, u := range n.items {
			p := fmt.Sprintf("%s[%d]", path, i)
			if u.kind == 's' && (u.text == id || u.text == "local:"+id || u.text == "codex:project:"+id || u.text == "chatgpt:project:"+id) {
				refs = append(refs, "value:"+p)
				continue
			}
			if e := scan(u, p); e != nil {
				return e
			}
		}
		return nil
	}
	err := scan(v, "$")
	return refs, err
}
