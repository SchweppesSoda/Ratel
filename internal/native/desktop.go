package native

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type desktopThread struct {
	sessions    []doc
	rawTitles   []string
	locations   []string
	refCount    int
	fingerprint string
}
type desktopCatalog struct {
	databases []string
	threads   map[string]desktopThread
	bindings  []map[string]doc
}
type desktopInputs struct {
	dir      string
	catalogs map[string]string
	global   map[string]fileID
	ns       []string
}

var desktopStates = []string{".codex-global-state.json", ".codex-global-state.json.bak"}

// Desktop can switch the active settings store between JSON and SQLite.
// The worker retires SQLite by renaming it to .previous. Protect both names
// and their possible journals even on machines that currently use JSON.
var desktopSettings = []string{".codex-global-state.sqlite", ".codex-global-state.sqlite.previous"}

func desktopSources() []string {
	names := append([]string{}, desktopStates...)
	for _, db := range desktopSettings {
		names = append(names, db, db+"-wal", db+"-shm", db+"-journal")
	}
	return names
}

func observeDesktop(root string) (desktopInputs, error) {
	d := desktopInputs{catalogs: map[string]string{}, global: map[string]fileID{}}
	dir := filepath.Join(root, "sqlite")
	o := hostfs.NewProbe().Inspect(dir, "Codex Desktop", "dir")
	if o.Status != "missing" {
		if o.Info == nil {
			return d, fmt.Errorf("Codex Desktop sqlite path is not a directory: %s", dir)
		}
		id, ok := hostfs.Identity(dir, o.Info)
		if !ok {
			return d, errors.New("Could not establish the physical Codex Desktop sqlite directory")
		}
		d.dir = fmt.Sprintf("%d:%s", id.Device, id.File)
		p := hostfs.NewProbe()
		paths := p.Children(dir, "Codex Desktop", 4096)
		if len(p.Issues) > 0 {
			return d, errors.New("Could not inspect Codex Desktop sqlite directory")
		}
		d.ns = make([]string, 0, len(paths))
		// Bound the whole directory before digesting any SQLite family.
		var totalBytes int64
		var candidates int
		for _, path := range paths {
			if filepath.Ext(path) == ".db" {
				candidates++
			}
			name := filepath.Base(path)
			if filepath.Ext(name) != ".db" && !strings.HasSuffix(name, ".db-wal") && !strings.HasSuffix(name, ".db-shm") && !strings.HasSuffix(name, ".db-journal") {
				continue
			}
			meta, e := observed(path, "file")
			if e != nil || meta.Size() < 0 || meta.Size() > (512<<20)-totalBytes || candidates > 64 {
				return d, errors.New("Codex Desktop SQLite namespace is unqualified or exceeds the inventory budget")
			}
			totalBytes += meta.Size()
		}
		for _, path := range paths {
			d.ns = append(d.ns, filepath.Base(path))
			if filepath.Ext(path) != ".db" {
				continue
			}
			physical, e := legacy.PhysicalPath(path)
			if e != nil {
				return d, errors.New("Could not determine Codex Desktop catalog identity")
			}
			proof, e := agy.ReplicaIdentity(path)
			if e != nil {
				return d, fmt.Errorf("Could not inspect the Codex Desktop catalog candidate: %s", path)
			}
			d.catalogs[physical] = proof
		}
		sort.Strings(d.ns)
	}
	for _, n := range desktopStates {
		path := filepath.Join(root, n)
		id, _, err := identity(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return d, fmt.Errorf("Could not inspect Codex Desktop state path %s", path)
		}
		real, e := legacy.PhysicalPath(path)
		if e != nil {
			return d, e
		}
		d.global[real] = id
	}
	return d, nil
}
func knownCatalog(p string) bool {
	v := strings.ToLower(filepath.Base(p))
	return v == "codex.db" || v == "codex-dev.db"
}
func readDesktop(root string) (*desktopCatalog, error) {
	before, e := observeDesktop(root)
	if e != nil {
		return nil, e
	}
	out := &desktopCatalog{threads: map[string]desktopThread{}}
	if before.dir == "" && len(before.global) == 0 {
		return out, nil
	}
	records := map[string][]desktopRow{}
	revisions := doc{}
	extra := []string{}
	for _, p := range keys(before.catalogs) {
		db, e := readDesktopDatabase(p)
		if e != nil {
			return nil, e
		}
		if !db.matched {
			if knownCatalog(p) {
				extra = append(extra, p)
			}
			continue
		}
		out.databases = append(out.databases, p)
		revisions[p] = db.revision
		for _, r := range db.rows {
			records[r.id] = append(records[r.id], r)
		}
	}
	if len(extra) > 0 {
		return nil, errors.New("Codex Desktop catalog candidate is present but the required local_thread_catalog table is missing: " + strings.Join(extra, ", "))
	}
	if len(out.databases) > 1 && (len(out.databases) != 2 || !knownCatalog(out.databases[0]) || !knownCatalog(out.databases[1]) || strings.EqualFold(filepath.Base(out.databases[0]), filepath.Base(out.databases[1]))) {
		return nil, errors.New("Multiple Codex Desktop catalogs have unproven storage identity: " + strings.Join(out.databases, ", "))
	}
	globals := map[string]*desktopValue{}
	hashes := map[string]string{}
	for _, p := range keys(before.global) {
		var raw []byte
		id, err := readFile(p, func(r io.Reader) error { var e error; raw, e = io.ReadAll(io.LimitReader(r, 16<<20+1)); return e })
		if err != nil || id != before.global[p] || len(raw) > 16<<20 {
			return nil, fmt.Errorf("Could not read Codex Desktop JSON state %s", p)
		}
		value, e := parseDesktopJSON(raw)
		if e != nil {
			return nil, fmt.Errorf("Could not read Codex Desktop JSON state %s: invalid or unqualified JSON", p)
		}
		globals[p] = value
		out.bindings = append(out.bindings, ownerBindingFields(value))
		hashes[p] = sha(raw)
	}
	home, e := legacy.PhysicalPath(root)
	if e != nil {
		return nil, e
	}
	budget := 8000000
	for _, id := range keys(records) {
		rows := records[id]
		refs := map[string][]string{}
		locs := []string{}
		count := 0
		for _, p := range keys(globals) {
			found, e := desktopRefs(globals[p], id, &budget)
			if e != nil {
				return nil, e
			}
			if len(found) > 0 {
				refs[p] = found
				locs = append(locs, p)
				count += len(found)
			}
		}
		catalogRows := []doc{}
		for _, r := range rows {
			catalogRows = append(catalogRows, doc{"database": r.database, "host_id": "local", "thread_id": r.id, "title": r.rawTitle(), "row": r.raw})
		}
		payload := doc{"schema": "codex-desktop-thread-state-v1", "codex_home": home, "database": nil, "catalog_revision": nil, "catalog_records": catalogRows, "state_file_sha256": hashes, "global_state_references": refs}
		version := "desktop:v1:"
		if len(out.databases) == 1 {
			db := out.databases[0]
			payload["database"] = db
			payload["catalog_revision"] = revisions[db]
		} else {
			payload["schema"] = "codex-desktop-thread-state-v2"
			payload["databases"] = out.databases
			payload["catalog_revisions"] = revisions
			version = "desktop:v2:"
		}
		raw, e := legacy.CanonicalJSON(payload)
		if e != nil {
			return nil, errors.New("Codex Desktop snapshot contains unqualified metadata")
		}
		f := version + sha(raw)
		d := desktopThread{sessions: []doc{}, locations: locs, refCount: count, fingerprint: f}
		for _, r := range rows {
			if r.title != "" {
				d.rawTitles = append(d.rawTitles, r.title)
			}
			details := doc{"reference_kind": "desktop_host_catalog", "host_id": "local", "snapshot_fingerprint": f, "global_state_reference_count": count}
			s := doc{"schema_version": 1, "platform": "codex-desktop", "database": r.database, "platform_session_id": "local:" + id, "thread_id": id, "backend": "codex", "status": "cataloged", "is_live": false, "codex_home": home, "details": details}
			for k, v := range details {
				s[k] = v
			}
			if title := display(r.title); title != nil {
				s["title"] = title
			}
			d.sessions = append(d.sessions, s)
		}
		out.threads[id] = d
	}
	after, e := observeDesktop(root)
	if e != nil || !reflect.DeepEqual(before, after) {
		return nil, errors.New("Codex Desktop source identity or membership changed during inventory")
	}
	for p, digest := range hashes {
		b, err := body(p, 16<<20)
		if err != nil || sha(b) != digest {
			return nil, errors.New("Codex Desktop global state changed during inventory")
		}
	}
	return out, nil
}
func (r desktopRow) rawTitle() any {
	for _, k := range []string{"display_title", "title", "name"} {
		if v, ok := r.raw[k]; ok {
			return v
		}
	}
	return nil
}
func (c *catalog) desktopThread(id string) desktopThread {
	if c.desktop == nil {
		return desktopThread{}
	}
	return c.desktop.threads[id]
}
func (c *catalog) loadDesktop() {
	d, e := readDesktop(c.root)
	if e != nil {
		c.fail("frontend:native", filepath.Join(c.root, "state_5.sqlite"), "NativeIntegrityError", "Could not read Codex Desktop host state: "+e.Error())
		return
	}
	c.desktop = d
}
