package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/chromium"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

// Plugin sources may be external. Restrict the accepted v1 configuration
// to documented inert flags. Stop at an unknown key before requesting its
// value (e.g. daemon authentication, provider overrides or a resume prompt).
func workspaceSettings(r io.Reader) error {
	dec := json.NewDecoder(r)
	start, e := dec.Token()
	if e != nil || start != json.Delim('{') {
		return unproven
	}
	seen := map[string]bool{}
	for dec.More() {
		key, e := dec.Token()
		name, ok := key.(string)
		if e != nil || !ok || seen[name] {
			return unproven
		}
		seen[name] = true
		switch name {
		case "version":
			if v, e := dec.Token(); e != nil || v != float64(1) {
				return unproven
			}
		case "pluginsEnabled":
			if v, e := dec.Token(); e != nil || v != false {
				return unproven
			}
		default:
			return unproven
		}
	}
	if end, e := dec.Token(); !seen["version"] || e != nil || end != json.Delim('}') {
		return unproven
	}
	if _, e = dec.Token(); e != io.EOF {
		return unproven
	}
	return nil
}

// Reject nonempty worker records and incomplete creation generations.
func (p *businessProfile) workspace() error {
	path := filepath.Join(p.root, "server-id")
	receipts := p.listing[filepath.Join(p.root, "creations")]
	if len(receipts) == 0 || len(receipts) > maxProfileFiles {
		return unproven
	}
	if _, ok := p.files[path]; !ok {
		return unproven
	}
	id, b, e := fileImage(path, 17)
	if e != nil || !paseoServerID.Match(b) {
		return unproven
	}
	p.files[path] = id
	config := filepath.Join(p.root, "config.json")
	if _, ok := p.files[config]; ok {
		if p.files[config], e = inspectedImage(config, p.layout.member(p.root, config), workspaceSettings); e != nil {
			return e
		}
	}
	return scanCreations(receipts, nil, p.files)
}

// Inspect exactly the family pinned in the proof. A WAL is replayed only
// in the private replica. An unpaired, empty or partial sidecar is not a
// substitute for a clean closed database.
func (p *businessProfile) database(path string, check func(context.Context, *sql.Tx) error) error {
	if _, ok := p.files[path]; !ok {
		return unproven
	}
	tmp, release, err := sqliteScratch(p.root)
	if err != nil {
		return err
	}
	defer release()
	family, err := hostfs.SQLiteFamily(path, tmp, 32<<20)
	if err != nil || family[""].Size == 0 {
		return unproven
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		file, ok := family[suffix]
		if _, expected := p.files[path+suffix]; ok != expected {
			return changed
		}
		if !ok {
			continue
		}
		p.files[path+suffix] = doc{"file_id": file.File, "device": file.Device, "sha256": file.Digest}
	}
	wal, hasWAL := family["-wal"]
	shm, hasSHM := family["-shm"]
	// A stopped T3 service consumes SQLite's committed snapshot, not
	// stale frames left behind by WAL reuse. Bind all sidecar bytes and
	// replay only in the private replica.
	if p.scoped && p.layout == t3Service && hasWAL != hasSHM {
		return unproven
	}
	if !p.scoped && (hasWAL || hasSHM) {
		if !hasWAL || !hasSHM || shm.Size < 32768 || shm.Size%32768 != 0 || wal.Size <= 32 || len(family) != 3 {
			return unproven
		}
		// SQLite silently stops replay on the first torn or uncommitted
		// frame. Require its validated, committed prefix to span the file.
		if err = openSQLiteReplica(tmp, false, func(ctx context.Context, db *sql.DB) error {
			var page, busy, frames, done int64
			if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&page); err != nil {
				return err
			}
			if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &done); err != nil {
				return err
			}
			if busy != 0 || frames <= 0 || frames != done || page < 512 || page > 65536 || 32+frames*(page+24) != wal.Size {
				return unproven
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if err = projectSQLiteReplica(tmp, readTransaction(check)); err != nil {
		return err
	}
	after, err := hostfs.SQLiteFamily(path, "", 32<<20)
	if err != nil || !same(family, after) {
		return changed
	}
	return nil
}

func (p *businessProfile) projects() error {
	dir := filepath.Join(p.root, "userdata")
	owner, e := idleOwner(dir)
	if e != nil {
		return e
	}
	for _, suffix := range []string{"", "-journal"} {
		path := filepath.Join(dir, "server-owner.sqlite") + suffix
		_, listed := p.files[path]
		if listed != (owner[path] != nil) {
			return changed
		}
		if listed {
			p.files[path] = owner[path]
		}
	}
	return p.database(filepath.Join(dir, "statev2.sqlite"), t3schema.ProjectHistory)
}

// IndexedDB snapshots and UI state are not the server's execution log.
// T3 replay needs a matching live shell and a server-side thread. Paseo
// resumes agents from daemon registrations and queues, never replica rows.
// No browser value (including credentials, drafts and bundles) is decoded.
// Check the selected physical families, without claiming logical recovery.
func (p *businessProfile) replica() error {
	for _, dir := range []string{
		filepath.Join(p.root, "IndexedDB", p.layout.origin()+".indexeddb.leveldb"),
		filepath.Join(p.root, "Local Storage", "leveldb"),
	} {
		image := map[string][]byte{}
		var total int64 = 32 << 20
		for _, file := range p.listing[dir] {
			meta, b, e := fileImage(file, total)
			if e != nil {
				return e
			}
			total -= int64(len(b))
			image[filepath.Base(file)] = b
			p.files[file] = meta
		}
		if !chromium.ReplicaGeneration(image, strings.HasSuffix(dir, ".indexeddb.leveldb")) {
			return unproven
		}
	}
	session := filepath.Join(p.root, "Session Storage")
	result, e := sessionEvidence(session, p.listing[session])
	if e != nil {
		return e
	}
	for file, proof := range result.files {
		p.files[file] = proof
	}
	return p.database(filepath.Join(p.root, "WebStorage", "QuotaManager"), func(ctx context.Context, tx *sql.Tx) error {
		ok, err := plainTable(ctx, tx, "buckets")
		if err != nil || !ok {
			return unproven
		}
		var valid bool
		origin := strings.SplitN(p.layout.origin(), "_", 2)[0] + "://app/"
		if err = tx.QueryRowContext(ctx, "SELECT count(*)=1 AND count(*) FILTER (WHERE name='_default' AND storage_key=?)=1 FROM buckets", origin).Scan(&valid); err != nil || !valid {
			return unproven
		}
		return nil
	})
}
