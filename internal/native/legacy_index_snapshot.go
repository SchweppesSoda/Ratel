package native

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

const aggregateName = "session_index.jsonl"
const aggregateKind = "repair_legacy_index"
const aggregateThread = "legacy-session-index"
const aggregateLimit = 64 << 20

type aggregateSnapshot struct {
	root, path, originalSHA, expectedSHA, liveSHA, fingerprint string
	databaseSHA, frontendRootsSHA                              string
	trees                                                      map[string]doc
	treeSHA                                                    string
	hasObservedResidual                                        bool
	original, desired                                          []byte
	owner, identity                                            doc
	removed                                                    []doc
	residual                                                   []string
}

func aggregateStat(path string, info os.FileInfo) (doc, error) {
	id, ok := hostfs.Identity(path, info)
	if !ok || (!info.IsDir() && id.Links != 1) {
		return nil, unproven
	}
	mode, ctime, attr, ok := aggregateSystemStat(info)
	if !ok {
		return nil, unproven
	}
	return doc{"device": id.Device, "inode": json.Number(id.File), "mode": mode, "link_count": id.Links, "size": info.Size(), "mtime_ns": info.ModTime().UnixNano(), "ctime_ns": ctime, "file_attributes": attr}, nil
}
func aggregateMember(path string, before os.FileInfo, digest io.Writer) ([]byte, doc, error) {
	id, e := aggregateStat(path, before)
	if e != nil {
		return nil, nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, nil, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(before, opened) {
		return nil, nil, changed
	}
	original := canonical(id)
	if e = aggregateFstat(f, id); e != nil {
		return nil, nil, e
	}
	limit := &io.LimitedReader{R: f, N: before.Size() + 1}
	stream := io.TeeReader(limit, digest)
	var line []byte
	if strings.EqualFold(filepath.Ext(path), ".jsonl") {
		reader := bufio.NewReader(io.LimitReader(stream, (4<<20)+1))
		line, e = reader.ReadBytes('\n')
		if e != nil && e != io.EOF || len(line) == 0 || len(line) > 4<<20 {
			return nil, nil, errors.New("rollout first line is incomplete")
		}
	}
	if _, e = io.Copy(io.Discard, stream); e != nil || limit.N != 1 {
		return nil, nil, changed
	}
	after := hostfs.NewProbe().Inspect(path, "rollout", "file")
	if after.Info == nil || !os.SameFile(before, after.Info) {
		return nil, nil, changed
	}
	next, e := aggregateStat(path, after.Info)
	if e != nil || canonical(next) != original {
		return nil, nil, changed
	}
	if e = aggregateFstat(f, next); e != nil || canonical(next) != canonical(id) {
		return nil, nil, changed
	}
	return line, id, nil
}
func (s *aggregateSnapshot) rollouts() ([]doc, error) {
	root := s.root
	s.trees = map[string]doc{}
	members := doc{}
	var total int64
	results := []doc{}
	visited := 0
	var walk func(string, int, bool) error
	walk = func(path string, depth int, archived bool) error {
		visited++
		if depth > 48 || visited > 8192 {
			return errors.New("rollout tree exceeds its verified inventory bound")
		}
		dir := hostfs.NewProbe().Inspect(path, "rollout", "dir")
		if dir.Info == nil {
			return changed
		}
		before, e := aggregateStat(path, dir.Info)
		if e != nil {
			return e
		}
		if depth == 0 {
			s.trees[path] = aggregateObject(before)
		}
		// Directory membership includes empty directories. Only the two
		// enlisted roots can acquire a new NT change time at commit.
		member := shallow(before)
		if depth > 0 {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			err = aggregateFstat(f, member)
			f.Close()
			if err != nil {
				return err
			}
		}
		members[path] = member
		entries, e := os.ReadDir(path)
		if e != nil || len(entries) > 8192 {
			return errors.New("rollout directory inventory is incomplete")
		}
		for _, item := range entries {
			child := filepath.Join(path, item.Name())
			entry := hostfs.NewProbe().Entry(child)
			if entry.Info == nil || hostfs.Local(child) != child {
				return changed
			}
			if entry.Info.IsDir() {
				if e = walk(child, depth+1, archived); e != nil {
					return e
				}
				continue
			}
			if !entry.Info.Mode().IsRegular() {
				return unproven
			}
			if entry.Info.Size() > maxDBBytes-total {
				return errors.New("native rollout proof budget exceeded")
			}
			h := sha256.New()
			line, id, e := aggregateMember(child, entry.Info, h)
			if e != nil {
				return e
			}
			total += entry.Info.Size()
			members[child] = doc{"identity": id, "sha256": hex.EncodeToString(h.Sum(nil))}
			if line == nil {
				continue
			}
			if bytes.HasPrefix(line, []byte{0xef, 0xbb, 0xbf}) {
				return errors.New("rollout metadata is not plain UTF-8")
			}
			value, e := hostfs.DecodeJSON(line)
			d, ok := value.(doc)
			if e != nil || !ok || d["type"] != "session_meta" {
				return errors.New("rollout session metadata is unqualified")
			}
			payload, _ := d["payload"].(doc)
			sid := str(payload["id"])
			if sid == "" {
				sid = str(payload["session_id"])
			}
			if !validID(sid) {
				return errors.New("rollout identity is unqualified")
			}
			rel, e := filepath.Rel(root, child)
			if e != nil || !filepath.IsLocal(rel) {
				return unproven
			}
			results = append(results, doc{"relative_path": filepath.ToSlash(rel), "archived": archived, "thread_id": sid, "first_line_sha256": sha(line), "identity": id})
		}
		end := hostfs.NewProbe().Inspect(path, "rollout", "dir")
		if end.Info == nil {
			return changed
		}
		after, e := aggregateStat(path, end.Info)
		if e != nil || canonical(before) != canonical(after) {
			return changed
		}
		return nil
	}
	for _, n := range []string{"sessions", "archived_sessions"} {
		p := filepath.Join(root, n)
		if hostfs.NewProbe().Entry(p).Status == "missing" {
			continue
		}
		if e := walk(p, 0, n == "archived_sessions"); e != nil {
			return nil, e
		}
	}
	sort.Slice(results, func(i, j int) bool { return str(results[i]["relative_path"]) < str(results[j]["relative_path"]) })
	if len(s.trees) > 0 {
		s.treeSHA = hash(members)
	}
	return results, nil
}
func aggregateDatabase(root string) (doc, []string, error) {
	src := filepath.Join(root, "state_5.sqlite")
	s := hostfs.NewProbe().Inspect(src, "native index", "file")
	if s.Status == "missing" {
		return doc{"present": false}, []string{}, nil
	}
	if s.Info == nil {
		return nil, nil, unproven
	}
	before, e := aggregateStat(src, s.Info)
	if e != nil {
		return nil, nil, e
	}
	sides := doc{}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		q := hostfs.NewProbe().Entry(src + suffix)
		if q.Status != "missing" {
			return nil, nil, errors.New("active SQLite sidecars are outside the frozen legacy-index repair scope")
		}
		sides[filepath.Base(src)+suffix] = nil
	}
	ids := map[string]bool{}
	e = ReadOnlySQLite(root, src, func(ctx context.Context, tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, "SELECT id FROM threads ORDER BY id")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var value any
			if e = rows.Scan(&value); e != nil {
				return e
			}
			s, ok := value.(string)
			if !ok || !validID(s) || len(ids) >= 131072 {
				return errors.New("SQLite thread identity or inventory bound is unqualified")
			}
			ids[s] = true
		}
		return rows.Err()
	})
	if e != nil {
		return nil, nil, e
	}
	end := hostfs.NewProbe().Inspect(src, "native index", "file")
	if end.Info == nil {
		return nil, nil, changed
	}
	after, e := aggregateStat(src, end.Info)
	if e != nil || canonical(before) != canonical(after) {
		return nil, nil, changed
	}
	for name := range sides {
		if hostfs.NewProbe().Entry(filepath.Join(root, name)).Status != "missing" {
			return nil, nil, changed
		}
	}
	return doc{"present": true, "identity": after, "sidecars": sides}, keys(ids), nil
}
func splitAggregate(data []byte) (chunk, tail, content []byte, newline string) {
	n := bytes.IndexAny(data, "\r\n")
	if n < 0 {
		return data, nil, data, "none"
	}
	end := n + 1
	kind := "lf"
	if data[n] == '\r' {
		kind = "cr"
		if end < len(data) && data[end] == '\n' {
			end++
			kind = "crlf"
		}
	}
	return data[:end], data[end:], data[:n], kind
}
func freezeAggregate(rawRoot string) (*aggregateSnapshot, error) {
	root, e := legacy.PhysicalPath(rawRoot)
	if e != nil || hostfs.Local(root) == "" {
		return nil, unproven
	}
	dir := hostfs.NewProbe().Inspect(root, "native home", "dir")
	if dir.Info == nil {
		return nil, unproven
	}
	owner, e := aggregateStat(root, dir.Info)
	if e != nil {
		return nil, e
	}
	path := filepath.Join(root, aggregateName)
	entry := hostfs.NewProbe().Inspect(path, "legacy index", "file")
	if entry.Info == nil {
		return nil, unproven
	}
	ident, e := aggregateStat(path, entry.Info)
	if e != nil {
		return nil, e
	}
	data, e := hostfs.ReadMetadata(path, entry.Info, aggregateLimit)
	if e != nil {
		return nil, e
	}
	if !utf8.Valid(data) {
		return nil, errors.New("legacy aggregate index is not entirely UTF-8")
	}
	originalLstat := canonical(ident)
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil || !os.SameFile(entry.Info, st) {
		f.Close()
		return nil, changed
	}
	e = aggregateFstat(f, ident)
	f.Close()
	if e != nil {
		return nil, e
	}
	sqlite, ids, e := aggregateDatabase(root)
	if e != nil {
		return nil, e
	}
	s := &aggregateSnapshot{root: root, path: path, owner: owner, identity: ident, original: data, originalSHA: sha(data), removed: []doc{}}
	rollouts, e := s.rollouts()
	if e != nil {
		return nil, e
	}
	live := map[string]bool{}
	for _, id := range ids {
		live[id] = true
	}
	for _, r := range rollouts {
		live[str(r["thread_id"])] = true
	}
	if sqlite["present"] == true {
		dbPath := filepath.Join(root, "state_5.sqlite")
		st := hostfs.NewProbe().Inspect(dbPath, "native database", "file").Info
		if st == nil {
			return nil, unproven
		}
		dbID, err := aggregateStat(dbPath, st)
		if err != nil || canonical(dbID) != canonical(sqlite["identity"]) {
			return nil, changed
		}
		h := sha256.New()
		if err = hostfs.CopyVerified(dbPath, st, maxDBBytes, h); err != nil {
			return nil, err
		}
		s.databaseSHA = hex.EncodeToString(h.Sum(nil))
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	front, e := records.FreezeFrontendRoots(options{}, home)
	if e != nil {
		return nil, e
	}
	s.frontendRootsSHA = hash(front)
	s.liveSHA = hash(doc{"sqlite": sqlite, "indexed_thread_ids": ids, "rollouts": rollouts})
	lines := []doc{}
	residual := map[string]bool{}
	var desired bytes.Buffer
	for tail := data; len(tail) > 0; {
		row, next, content, kind := splitAggregate(tail)
		tail = next
		no := len(lines) + 1
		if no > 262144 {
			return nil, errors.New("the legacy line inventory exceeds its qualification bound")
		}
		bom := no == 1 && bytes.HasPrefix(content, []byte{0xef, 0xbb, 0xbf})
		if bom {
			content = content[3:]
		}
		rec := doc{"line_number": no, "sha256": sha(row), "byte_length": len(row), "newline": kind, "has_bom": bom, "thread_id": nil, "thread_name": nil, "parse_status": "invalid_json", "residual": false}
		if json.Valid(content) {
			value, e := hostfs.DecodeJSON(content)
			if e != nil {
				return nil, errors.New("legacy JSON has ambiguous or invalid field encoding")
			}
			obj, ok := value.(doc)
			if !ok {
				rec["parse_status"] = "not_object"
			} else if sid := str(obj["id"]); sid != "" {
				if !validID(sid) {
					return nil, errors.New("legacy text ID is not qualified")
				}
				rec["parse_status"] = "entry"
				rec["thread_id"] = sid
				if name, ok := obj["thread_name"].(string); ok {
					rec["thread_name"] = name
				}
				if !live[sid] {
					// The Python diagnostic decodes text with utf-8, while its
					// strict approved inventory also accepts a first UTF-8 BOM.
					if !bom {
						s.hasObservedResidual = true
					}
					rec["residual"] = true
					residual[sid] = true
					s.removed = append(s.removed, doc{"line_number": no, "sha256": rec["sha256"], "thread_id": sid, "thread_name": rec["thread_name"]})
				}
			} else {
				rec["parse_status"] = "missing_id"
			}
		}
		if rec["residual"] != true {
			desired.Write(row)
		}
		lines = append(lines, rec)
	}
	s.residual = keys(residual)
	s.desired = desired.Bytes()
	s.expectedSHA = sha(s.desired)
	s.fingerprint = "v1:" + hash(doc{"schema": "legacy-index-inventory-v1", "codex_home": legacy.PathSpelling(root), "index_identity": ident, "original_sha256": s.originalSHA, "expected_sha256": s.expectedSHA, "live_evidence_sha256": s.liveSHA, "lines": lines, "residual_thread_ids": s.residual})
	end := hostfs.NewProbe().Inspect(path, "legacy index", "file")
	if end.Info == nil {
		return nil, changed
	}
	got, e := aggregateStat(path, end.Info)
	if e != nil || canonical(got) != originalLstat {
		return nil, fmt.Errorf("legacy aggregate index changed during qualification")
	}
	return s, nil
}
