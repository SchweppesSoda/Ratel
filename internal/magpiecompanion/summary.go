package magpiecompanion

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"path/filepath"
	"regexp"
	"unicode/utf8"
)

// SummaryIndex projects only the routing fields needed by the native binding.
// MGPSC values are individually framed. Retain every unselected frame literally.
type SummaryIndex struct {
	Files    obj
	document obj
	header   []byte
	frames   []summaryFrame
}
type summaryFrame struct {
	path string
	raw  []byte
}

var summaryMagic = []byte("MGPSC\x01\x1e")
var codexRolloutName = regexp.MustCompile(`^(?:rollout-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-)?([a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12})\.jsonl$`)

type indexReader []byte

func (r *indexReader) number() (uint64, bool) {
	v, n := binary.Uvarint(*r)
	if n <= 0 || n > 1 && (*r)[n-1] == 0 {
		return 0, false
	}
	*r = (*r)[n:]
	return v, true
}
func (r *indexReader) field() ([]byte, bool) {
	n, ok := r.number()
	if !ok || n > uint64(len(*r)) {
		return nil, false
	}
	b := (*r)[:n]
	*r = (*r)[n:]
	return b, true
}
func (r *indexReader) label() (string, bool) {
	b, ok := r.field()
	if !ok || len(b) == 0 || len(b) > 32767 || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", false
	}
	return string(b), true
}

// ReadSummary is shared by prepare, plan, apply and cold verification.
func ReadSummary(raw []byte) (*SummaryIndex, error) {
	bad := fail("summary_cache_schema_unqualified")
	if !bytes.HasPrefix(raw, summaryMagic) {
		v, e := decode(raw)
		if e != nil {
			return nil, e
		}
		d := asMap(v)
		files := asMap(d["files"])
		if !hasOnly(d, "version", "zone", "parsers", "files") || d["version"] != json.Number("29") || files == nil {
			return nil, bad
		}
		return &SummaryIndex{Files: files, document: d}, nil
	}
	r := indexReader(raw[len(summaryMagic):])
	if _, ok := r.label(); !ok {
		return nil, bad
	}
	parsers, ok := r.number()
	if !ok || parsers > 1024 {
		return nil, bad
	}
	seen := map[string]bool{}
	for range parsers {
		name, ok := r.label()
		if !ok || seen[name] {
			return nil, bad
		}
		seen[name] = true
		if _, ok = r.number(); !ok {
			return nil, bad
		}
	}
	if len(r) < 2 || r[0] != 1 {
		return nil, bad
	}
	r = r[1:]
	idx := &SummaryIndex{Files: obj{}, header: raw[:len(raw)-len(r)]}
	count, ok := r.number()
	if !ok || count > maxEntries {
		return nil, bad
	}
	for range count {
		begin := len(raw) - len(r)
		path, ok := r.label()
		if !ok || idx.Files[path] != nil {
			return nil, bad
		}
		// MGPSC distinguishes nil from an empty record. Unlike the path
		// prefix, the stored length of a present record is its size plus one.
		size, ok := r.number()
		if !ok || size < 3 || size-1 > uint64(len(r)) {
			return nil, bad
		}
		payload := r[:size-1]
		r = r[size-1:]
		if payload[0] != 0x03 && payload[0] != 0x23 {
			return nil, bad
		}
		body := indexReader(payload[1:])
		agent, ok := body.label()
		if !ok || !seen[agent] || len(body) < 32 {
			return nil, bad
		}
		// The two fingerprints and three file observations precede the
		// length-prefixed session ID. The rest is an opaque summary.
		body = body[16:]
		if _, ok = body.number(); !ok || len(body) < 16 {
			return nil, bad
		}
		body = body[16:]
		for range 3 {
			if _, ok = body.number(); !ok {
				return nil, bad
			}
		}
		identity, ok := body.field()
		if !ok || !utf8.Valid(identity) || len(identity) > 4096 || len(body) < 17 {
			return nil, bad
		}
		id := string(identity)
		if agent == "codex" {
			match := codexRolloutName.FindStringSubmatch(filepath.Base(path))
			if match != nil {
				if id != "" && id != match[1] {
					return nil, fail("native_source_conflict")
				}
				// Empty summaries have no parsed identity. The complete
				// rollout path is still required in the frozen provider scope.
				if id == "" && payload[0] == 0x03 {
					id = match[1]
				}
			}
		}
		row := obj{"agent": agent, "id": id}
		idx.Files[path] = row
		idx.frames = append(idx.frames, summaryFrame{path: path, raw: raw[begin : len(raw)-len(r)]})
	}
	if len(r) != 0 {
		return nil, bad
	}
	return idx, nil
}

func (s *SummaryIndex) encode() ([]byte, error) {
	if s.document != nil {
		return json.Marshal(s.document)
	}
	b := binary.AppendUvarint(bytes.Clone(s.header), uint64(len(s.Files)))
	for _, entry := range s.frames {
		if s.Files[entry.path] != nil {
			b = append(b, entry.raw...)
		}
	}
	return b, nil
}
