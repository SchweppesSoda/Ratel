package hostfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"unicode/utf8"
)

// ReadMetadata pins and checks the observed ordinary file before reading.
// An approved metadata format must never reach content through a file alias.
func ReadMetadata(path string, before os.FileInfo, maxBytes int64) ([]byte, error) {
	var out bytes.Buffer
	if e := CopyVerified(path, before, maxBytes, &out); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}

// CopyVerified streams a bounded, pinned ordinary file to dst. Discard the
// projection on error, including a change detected after the last byte.
func CopyVerified(path string, before os.FileInfo, maxBytes int64, dst io.Writer) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	same := func(info os.FileInfo) bool {
		return info.Mode().IsRegular() && os.SameFile(before, info) && info.ModTime().Equal(before.ModTime()) && info.Size() == before.Size() && info.Size() <= maxBytes
	}
	info, e := f.Stat()
	if e != nil || !same(info) {
		return errors.New("metadata identity changed")
	}
	if id, ok := Identity(path, info); !ok || id.Links != 1 {
		return errors.New("metadata link identity unverified")
	}
	size, e := io.Copy(dst, io.LimitReader(f, maxBytes+1))
	if e != nil {
		return e
	}
	after, e := f.Stat()
	if e != nil || size != before.Size() || !same(after) {
		return errors.New("metadata changed during read")
	}
	end := NewProbe().Inspect(path, "metadata", "file")
	if end.Info == nil || !same(end.Info) {
		return errors.New("metadata namespace changed")
	}
	return nil
}

// DecodeJSON rejects duplicate keys, invalid UTF-8 and trailing documents.
func DecodeJSON(raw []byte) (any, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(raw) || !validSurrogates(raw) {
		return nil, errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) (any, error)
	value = func(depth int) (any, error) {
		if depth > 512 {
			return nil, errors.New("excessive JSON depth")
		}
		token, e := d.Token()
		if e != nil {
			return nil, e
		}
		switch token {
		case json.Delim('{'):
			m := map[string]any{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return nil, e
				}
				name, ok := k.(string)
				if !ok {
					return nil, errors.New("invalid key")
				}
				if _, dup := m[name]; dup {
					return nil, errors.New("duplicate key")
				}
				v, e := value(depth + 1)
				if e != nil {
					return nil, e
				}
				m[name] = v
			}
			_, e = d.Token()
			return m, e
		case json.Delim('['):
			list := []any{}
			for d.More() {
				v, e := value(depth + 1)
				if e != nil {
					return nil, e
				}
				list = append(list, v)
			}
			_, e = d.Token()
			return list, e
		default:
			return token, nil
		}
	}
	v, e := value(0)
	if e != nil {
		return nil, e
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, fmt.Errorf("trailing JSON")
	}
	return v, nil
}

// encoding/json replaces malformed UTF-16 pairs with U+FFFD. In locators
// and reviewed config this could collapse two distinct byte strings.
func validSurrogates(raw []byte) bool {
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
		v, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if v < 0xd800 || v > 0xdfff {
			continue
		}
		if v > 0xdbff || i+7 > len(raw) || string(raw[i+1:i+3]) != "\\u" {
			return false
		}
		w, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if e != nil || w < 0xdc00 || w > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
