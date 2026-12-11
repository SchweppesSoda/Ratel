package native

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	_ "modernc.org/sqlite"
)

const rowLimit = 50000
const maxDBBytes int64 = 1 << 30

var columns = []string{"id", "parent_thread_id", "rollout_path", "archived", "source", "thread_source", "name", "title", "cwd", "git_origin_url", "agent_nickname", "agent_role", "agent_path", "originator"}

type catalog struct {
	desktop                     *desktopCatalog
	indexTimes                  map[string]doc
	fullRows                    bool
	writeSchemaIssue            string
	root                        string
	rows                        map[string]doc
	rollouts                    map[string][]doc
	legacy                      map[string]map[string]bool
	legacyRows, legacyMalformed int
	parents, children           map[string]map[string]bool
	edgeStatus                  map[[2]string]string
	claims                      *rolloutClaims
	failures                    []doc
	hasDB                       bool
}

func (c *catalog) fail(source, file, kind, msg string) {
	c.failures = append(c.failures, doc{"source": source, "codex_home": c.root, "database": file, "error_type": kind, "message": msg, "blocks_delete": true})
}
func newCatalog(root string) *catalog {
	return &catalog{root: root, rows: map[string]doc{}, rollouts: map[string][]doc{}, legacy: map[string]map[string]bool{}, parents: map[string]map[string]bool{}, children: map[string]map[string]bool{}, failures: []doc{}}
}
func validID(x any) bool {
	s, ok := x.(string)
	return ok && strings.TrimSpace(s) != "" && len(s) <= 4096 && strings.IndexFunc(s, func(r rune) bool { return r < 32 }) < 0
}
func nullable(s string) any {
	if s != "" {
		return s
	}
	return nil
}
func (c *catalog) edge(parent, child string) {
	if c.parents[child] == nil {
		c.parents[child] = map[string]bool{}
	}
	c.parents[child][parent] = true
	if c.children[parent] == nil {
		c.children[parent] = map[string]bool{}
	}
	c.children[parent][child] = true
}

type member struct {
	id     fileID
	digest string
}

func dbFiles(path, dest string) (map[string]member, error) {
	proof := map[string]member{}
	var used int64
	for _, suffix := range []string{"", "-wal", "-journal", "-shm"} {
		item := path + suffix
		if _, _, e := identity(item); errors.Is(e, os.ErrNotExist) {
			continue
		} else if e != nil {
			return nil, e
		}
		if suffix == "-shm" {
			id, _, e := identity(item)
			if e != nil {
				return nil, e
			}
			proof[suffix] = member{id: id}
			continue
		}
		h := sha256.New()
		var target io.Writer = h
		var out *os.File
		if dest != "" {
			var e error
			out, e = os.OpenFile(dest+suffix, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
			if e != nil {
				return nil, e
			}
			target = io.MultiWriter(h, out)
		}
		id, e := readFile(item, func(r io.Reader) error {
			n, e := io.Copy(target, io.LimitReader(r, maxDBBytes-used+1))
			used += n
			if used > maxDBBytes {
				return errors.New("native SQLite copy budget exceeded")
			}
			return e
		})
		if out != nil {
			ce := out.Close()
			if e == nil {
				e = ce
			}
		}
		if e != nil {
			return nil, e
		}
		proof[suffix] = member{id: id, digest: hex.EncodeToString(h.Sum(nil))}
	}
	if _, exists := proof[""]; !exists && len(proof) > 0 {
		return nil, unproven
	}
	return proof, nil
}
func plainTable(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var kind string
	var spec string
	e := tx.QueryRowContext(ctx, "SELECT type,sql FROM sqlite_schema WHERE name=?", name).Scan(&kind, &spec)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	if e != nil || kind != "table" || strings.Contains(strings.ToUpper(spec), "VIRTUAL TABLE") {
		return false, errors.New("unverified SQLite table")
	}
	return true, nil
}
func safeCols(ctx context.Context, tx *sql.Tx, table string, full bool) ([]string, error) {
	rs, e := tx.QueryContext(ctx, "SELECT name,hidden FROM pragma_table_xinfo(?)", table)
	if e != nil {
		return nil, e
	}
	defer rs.Close()
	have := map[string]bool{}
	for rs.Next() {
		var n string
		var hidden int
		if e = rs.Scan(&n, &hidden); e != nil {
			return nil, e
		}
		if hidden == 0 {
			have[n] = true
		} else if full {
			return nil, errors.New("native approval requires ordinary stored columns")
		}
	}
	if e = rs.Err(); e != nil {
		return nil, e
	}
	if !have["id"] || !have["rollout_path"] {
		return nil, errors.New("threads missing id or rollout_path")
	}
	var use []string
	if full {
		if len(have) > 256 {
			return nil, errors.New("native approval column budget exceeded")
		}
		return keys(have), nil
	}
	for _, name := range append(append([]string{}, columns...), "created_at", "updated_at") {
		if have[name] {
			use = append(use, name)
		}
	}
	return use, nil
}
func nativeRows(ctx context.Context, tx *sql.Tx, c *catalog, database string) error {
	if c.fullRows {
		issue, e := checkWriteTriggers(ctx, tx)
		if e != nil {
			return e
		}
		c.writeSchemaIssue = issue
	}
	ok, e := plainTable(ctx, tx, "threads")
	if e != nil {
		return e
	}
	if !ok {
		return errors.New("required table 'threads' is missing")
	}
	cols, e := safeCols(ctx, tx, "threads", c.fullRows)
	if e != nil {
		return e
	}
	quoted := make([]string, len(cols))
	for i, name := range cols {
		quoted[i] = `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	rows, e := tx.QueryContext(ctx, "SELECT "+strings.Join(quoted, ",")+" FROM threads ORDER BY id LIMIT 50001")
	if e != nil {
		return e
	}
	n := 0
	totalBytes := 0
	for rows.Next() {
		n++
		if n > rowLimit {
			rows.Close()
			return errors.New("native thread budget exceeded")
		}
		data, ptr := make([]any, len(cols)), make([]any, len(cols))
		for i := range ptr {
			ptr[i] = &data[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			rows.Close()
			return e
		}
		d := doc{}
		for i, k := range cols {
			totalBytes += len(str(data[i]))
			if totalBytes > 128<<20 {
				rows.Close()
				return errors.New("native thread metadata budget exceeded")
			}
			if _, bad := data[i].([]byte); bad || len(str(data[i])) > 1<<20 {
				rows.Close()
				return errors.New("native metadata value unqualified")
			}
			d[k] = data[i]
		}
		id := str(d["id"])
		if !validID(id) || c.rows[id] != nil {
			rows.Close()
			return errors.New("invalid or duplicate threads.id")
		}
		if !c.fullRows {
			if c.indexTimes == nil {
				c.indexTimes = map[string]doc{}
			}
			t := doc{}
			for _, k := range []string{"created_at", "updated_at"} {
				if v, ok := d[k]; ok {
					t[k] = v
					delete(d, k)
				}
			}
			c.indexTimes[id] = t
		}
		c.rows[id] = d
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	ok, e = plainTable(ctx, tx, "thread_spawn_edges")
	if e != nil {
		return e
	}
	if !ok {
		c.fail("codex-cascade", database, "InventorySchemaError", "Cascade inventory is incomplete because "+database+" has no thread_spawn_edges table")
		return nil
	}
	edgeValue := "NULL"
	var statusColumn int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('thread_spawn_edges') WHERE lower(name)='status'").Scan(&statusColumn); e != nil {
		return e
	}
	if statusColumn == 1 {
		edgeValue = "status"
	}
	c.edgeStatus = map[[2]string]string{}
	edges, e := tx.QueryContext(ctx, "SELECT parent_thread_id,child_thread_id,"+edgeValue+" FROM thread_spawn_edges LIMIT 50001")
	if e != nil {
		return e
	}
	defer edges.Close()
	n = 0
	for edges.Next() {
		n++
		var p, k string
		if n > rowLimit {
			return errors.New("native lineage budget exceeded")
		}
		var status sql.NullString
		if e = edges.Scan(&p, &k, &status); e != nil {
			return e
		}
		if !validID(p) || !validID(k) {
			return errors.New("invalid spawn relationship")
		}
		pair := [2]string{p, k}
		if _, duplicate := c.edgeStatus[pair]; duplicate {
			return errors.New("duplicate native spawn edge")
		}
		c.edgeStatus[pair] = status.String
		c.edge(p, k)
	}
	return edges.Err()
}
func sqliteRead(c *catalog) error {
	src := filepath.Join(c.root, "state_5.sqlite")
	_, e := observed(src, "file")
	if errors.Is(e, os.ErrNotExist) {
		_, e = dbFiles(src, "")
		return e
	}
	if e != nil {
		return e
	}
	c.hasDB = true
	e = ReadOnlySQLite(c.root, src, func(ctx context.Context, tx *sql.Tx) error { return nativeRows(ctx, tx, c, src) })
	if errors.Is(e, changed) {
		c.rows = map[string]doc{}
		c.parents = map[string]map[string]bool{}
		c.children = map[string]map[string]bool{}
	}
	return e
}
func (c *catalog) readRollouts() {
	for _, tree := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(c.root, tree)
		if _, e := observed(root, "dir"); errors.Is(e, os.ErrNotExist) {
			continue
		} else if e != nil {
			c.fail("codex-rollouts", root, "InventoryPathError", e.Error())
			continue
		}
		count := 0
		var walk func(string, int) error
		walk = func(dir string, depth int) error {
			if depth > 64 {
				return errors.New("rollout directory depth exceeded")
			}
			entries, e := names(dir, 65536)
			if e != nil {
				return e
			}
			for _, path := range entries {
				count++
				if count > 65536 {
					return errors.New("rollout directory budget exceeded")
				}
				info, e := observed(path, "")
				if e != nil {
					return e
				}
				if info.IsDir() {
					if e = walk(path, depth+1); e != nil {
						return e
					}
					continue
				}
				if !strings.HasSuffix(filepath.Base(path), ".jsonl") {
					continue
				}
				meta, _, e := readHeader(path)
				if e == nil {
					id := str(meta["id"])
					if id == "" {
						id = str(meta["session_id"])
					}
					if validID(id) {
						row := doc{"thread_id": id, "path": path, "archived": tree == "archived_sessions", "source": safeSource(meta["source"])}
						for _, k := range []string{"originator", "cwd", "timestamp", "parent_thread_id", "thread_source"} {
							row[k] = nullable(trim(meta[k]))
						}
						c.rollouts[id] = append(c.rollouts[id], row)
						continue
					}
					e = errors.New("session_meta has no valid id/session_id")
				}
				c.fail("codex-rollouts", path, "InventoryPathError", "Could not read rollout identity from "+path+": "+e.Error())
			}
			after, e := names(dir, 65536)
			if e != nil || !same(entries, after) {
				return changed
			}
			return nil
		}
		if e := walk(root, 0); e != nil {
			c.fail("codex-rollouts", root, "InventoryPathError", e.Error())
		}
	}
	for _, list := range c.rollouts {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i]["archived"] != list[j]["archived"] {
				return list[i]["archived"] == false
			}
			return str(list[i]["path"]) < str(list[j]["path"])
		})
	}
}
func (c *catalog) readLegacy() {
	path := filepath.Join(c.root, "session_index.jsonl")
	raw, e := body(path, 32<<20)
	if errors.Is(e, os.ErrNotExist) {
		return
	}
	if e != nil {
		c.fail("legacy-index", path, "InventoryPathError", e.Error())
		return
	}
	scan := bufio.NewScanner(bytes.NewReader(raw))
	scan.Buffer(make([]byte, 4096), 1<<20)
	n := 0
	for scan.Scan() {
		n++
		v, e := hostfs.DecodeJSON(scan.Bytes())
		m, _ := v.(doc)
		id := str(m["id"])
		if e != nil || !validID(id) {
			c.legacyMalformed++
			c.fail("legacy-index", path, "ValueError", fmt.Sprintf("Could not parse %s line %d", path, n))
			continue
		}
		if c.legacy[id] == nil {
			c.legacy[id] = map[string]bool{}
		}
		c.legacyRows++
		if s := trim(m["thread_name"]); s != "" {
			c.legacy[id][s] = true
		}
	}
	if scan.Err() != nil {
		c.fail("legacy-index", path, "InventoryPathError", "legacy index record budget exceeded")
	}
}
func snapshot(root string) *catalog {
	return snapshotRows(root, false)
}
func snapshotRows(root string, full bool) *catalog {
	c := newCatalog(root)
	c.fullRows = full
	if _, e := localDir(root); e != nil {
		c.fail("codex-state", root, "InventoryPathError", e.Error())
		return c
	}
	if e := sqliteRead(c); e != nil {
		p := filepath.Join(root, "state_5.sqlite")
		c.fail("codex-state", p, "InventorySchemaError", "Could not completely read "+p+": "+e.Error())
	}
	c.readRollouts()
	c.readLegacy()
	return c
}
