// Package native inventories a local Codex store without starting a client.
package native

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type doc = map[string]any
type options = map[string][]string

var unproven = errors.New("native file ownership unverified")
var changed = errors.New("native source changed during inventory")

func val(o options, key string) string {
	v := o[key]
	if len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}
func str(v any) string { s, _ := v.(string); return s }
func canonical(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return ""
	}
	r := bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	var out bytes.Buffer
	for i := 0; i < len(r); i++ {
		if r[i] == '\\' && i+1 < len(r) {
			if i+6 <= len(r) && (string(r[i:i+6]) == "\\u2028" || string(r[i:i+6]) == "\\u2029") {
				if r[i+5] == '8' {
					out.WriteRune('\u2028')
				} else {
					out.WriteRune('\u2029')
				}
				i += 5
				continue
			}
			out.Write(r[i : i+2])
			i++
			continue
		}
		out.WriteByte(r[i])
	}
	return out.String()
}
func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func hash(v any) string   { return sha([]byte(canonical(v))) }
func keys[T any](m map[string]T) []string {
	v := make([]string, 0, len(m))
	for k := range m {
		v = append(v, k)
	}
	sort.Strings(v)
	return v
}
func observed(path, kind string) (os.FileInfo, error) {
	p := hostfs.NewProbe().Inspect(path, "native", kind)
	if p.Status == "missing" {
		return nil, os.ErrNotExist
	}
	if p.Info == nil {
		return nil, unproven
	}
	return p.Info, nil
}
func body(path string, max int64) ([]byte, error) {
	s, e := observed(path, "file")
	if e != nil {
		return nil, e
	}
	return hostfs.ReadMetadata(path, s, max)
}

type fileID struct {
	Device         uint64
	Inode          string
	Size, Modified int64
}

func identity(path string) (fileID, os.FileInfo, error) {
	s, e := observed(path, "file")
	if e != nil {
		return fileID{}, nil, e
	}
	id, ok := hostfs.Identity(path, s)
	if !ok || id.Links != 1 {
		return fileID{}, nil, unproven
	}
	return fileID{id.Device, id.File, s.Size(), s.ModTime().UnixNano()}, s, nil
}

// Pin both the source handle and its name while reading. The callback may
// read just a JSONL header, or stream a whole SQLite family member.
func readFile(path string, read func(io.Reader) error) (fileID, error) {
	id, s, e := identity(path)
	if e != nil {
		return id, e
	}
	f, e := os.Open(path)
	if e != nil {
		return id, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(s, opened) {
		return id, changed
	}
	e = read(f)
	if e != nil {
		return id, e
	}
	end, _, e := identity(path)
	if e != nil || end != id {
		return id, changed
	}
	return id, nil
}
func readHeader(path string) (doc, fileID, error) {
	var meta doc
	id, e := readFile(path, func(r io.Reader) error { return decodeHeader(r, &meta) })
	return meta, id, e
}

func decodeHeader(r io.Reader, meta *doc) error {
	b := bufio.NewReaderSize(r, 1<<16)
	var line []byte
	for {
		piece, e := b.ReadSlice('\n')
		if len(line)+len(piece) > 1<<20 {
			return errors.New("rollout header budget exceeded")
		}
		line = append(line, piece...)
		if !errors.Is(e, bufio.ErrBufferFull) {
			if e != nil && e != io.EOF {
				return e
			}
			break
		}
	}
	value, e := hostfs.DecodeJSON(line)
	if e != nil {
		return errors.New("rollout header is invalid")
	}
	row, ok := value.(doc)
	if !ok || row["type"] != "session_meta" {
		return errors.New("first record is not session_meta")
	}
	*meta, ok = row["payload"].(doc)
	if !ok {
		return errors.New("session_meta payload is not an object")
	}
	return nil
}
func localDir(raw string) (string, error) {
	if hostfs.Local(raw) == "" {
		return "", unproven
	}
	p := filepath.Clean(raw)
	_, e := observed(p, "dir")
	return p, e
}
func names(dir string, limit int) ([]string, error) {
	p := hostfs.NewProbe()
	if p.Inspect(dir, "native", "dir").Info == nil {
		return nil, unproven
	}
	entries := p.Children(dir, "native", limit)
	if len(p.Issues) > 0 {
		return nil, unproven
	}
	return entries, nil
}
func same(a, b any) bool { return reflect.DeepEqual(a, b) }
func trim(v any) string  { return strings.TrimSpace(str(v)) }
func fileImage(path string, max int64) (doc, []byte, error) {
	var raw []byte
	id, err := readFile(path, func(r io.Reader) error {
		var e error
		raw, e = io.ReadAll(io.LimitReader(r, max+1))
		return e
	})
	if err != nil {
		return nil, nil, err
	}
	if int64(len(raw)) > max {
		return nil, nil, unproven
	}
	return doc{"file_id": id.Inode, "device": id.Device, "sha256": sha(raw)}, raw, nil
}
