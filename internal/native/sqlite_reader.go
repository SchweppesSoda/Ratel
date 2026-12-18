package native

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"modernc.org/sqlite"
)

// ReadOnlySQLite projects a single private SQLite snapshot and revalidates the
// source database and sidecars. An original WAL without shm is never opened
// by SQLite itself, which would otherwise be allowed to create -shm in place.
func ReadOnlySQLite(root, src string, project func(context.Context, *sql.Tx) error) error {
	if project == nil {
		return unproven
	}
	return withSQLiteCopy(root, src, readTransaction(project))
}

func readTransaction(project func(context.Context, *sql.Tx) error) func(context.Context, *sql.DB) error {
	return func(ctx context.Context, db *sql.DB) error {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		return project(ctx, tx)
	}
}

// SQLiteBackupImage uses SQLite's online backup into an empty database. A raw
// file copy does not reproduce the schema cookie or fold committed WAL pages.
func SQLiteBackupImage(root, src string, maxBytes int64) ([]byte, error) {
	var image []byte
	err := withSQLiteCopy(root, src, func(ctx context.Context, db *sql.DB) error {
		conn, err := db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		var pages, size int64
		if err = conn.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
			return err
		}
		if err = conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil {
			return err
		}
		if size <= 0 || pages <= 0 || maxBytes <= 0 || pages > maxBytes/size {
			return errors.New("SQLite backup exceeds observation budget")
		}
		path, release, err := agy.PrivateReplicaFile(os.TempDir())
		if err != nil {
			return err
		}
		defer release()
		err = conn.Raw(func(raw any) error {
			src, ok := raw.(interface {
				NewBackup(string) (*sqlite.Backup, error)
			})
			if !ok {
				return errors.New("SQLite backup unavailable")
			}
			b, e := src.NewBackup(path)
			if e != nil {
				return e
			}
			for {
				if e = ctx.Err(); e != nil {
					b.Finish()
					return e
				}
				more, stepErr := b.Step(256)
				if stepErr != nil {
					b.Finish()
					return stepErr
				}
				if !more {
					return b.Finish()
				}
			}
		})
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		image, err = hostfs.ReadMetadata(path, info, maxBytes)
		return err
	})
	if err != nil {
		return nil, err
	}
	return image, nil
}

func withSQLiteCopy(root, src string, project func(context.Context, *sql.DB) error) error {
	return inspectedMembers(nil).withSQLiteCopy(root, src, project)
}

func (m inspectedMembers) withSQLiteCopy(root, src string, project func(context.Context, *sql.DB) error) error {
	if hostfs.Local(root) == "" || hostfs.Local(src) == "" {
		return unproven
	}
	rel, e := filepath.Rel(root, src)
	if e != nil || rel == "." || !filepath.IsLocal(rel) {
		return unproven
	}
	srcFence, e := hostfs.FenceDirectory(filepath.Dir(src))
	if e != nil {
		return e
	}
	defer srcFence()
	rootInfo, e := hostfs.DirectoryIdentity(root)
	if e != nil {
		return e
	}
	path, release, e := sqliteScratch(root)
	if e != nil {
		return e
	}
	defer release()
	before, e := dbFiles(src, path)
	if e != nil {
		return e
	}
	if _, ok := before[""]; !ok {
		return os.ErrNotExist
	}
	if e = projectSQLiteReplica(path, project); e != nil {
		return e
	}
	after, e := dbFiles(src, "")
	if e != nil || !same(before, after) {
		return changed
	}
	end, e := hostfs.DirectoryIdentity(root)
	if e != nil || !rootInfo.SameObject(end) {
		return changed
	}
	if m != nil {
		for suffix, info := range before {
			_, role := sqliteMemberRole(src + suffix)
			m.track("sqlite_"+role, src+suffix, hash(info))
		}
	}
	return nil
}

func sqliteScratch(root string) (string, func(), error) {
	scratch, e := localDir(os.TempDir())
	if e != nil {
		return "", nil, e
	}
	if r, e := filepath.Rel(root, scratch); e == nil && (r == "." || filepath.IsLocal(r)) {
		return "", nil, errors.New("native private copy would be inside source")
	}
	return agy.PrivateReplicaFile(scratch)
}

// Closed profiles already require a complete directory listing and leases on
// every file. Inspect the very bytes bound in the proof, never a later copy.
func closedDatabase(path string, project func(context.Context, *sql.Tx) error) (doc, error) {
	proof, raw, err := fileImage(path, maxProfileDatabase)
	if err != nil {
		return nil, err
	}
	private, release, err := sqliteScratch(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer release()
	if err := os.WriteFile(private, raw, 0600); err != nil {
		return nil, err
	}
	return proof, projectSQLiteReplica(private, readTransaction(project))
}

func projectSQLiteReplica(path string, project func(context.Context, *sql.DB) error) error {
	return openSQLiteReplica(path, true, project)
}

// The writable mode is solely for checkpointing a newly created scratch
// copy. All projections reopen that copy in read-only mode.
func openSQLiteReplica(path string, readonly bool, project func(context.Context, *sql.DB) error) error {
	p := filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		p = "/" + p
	}
	params := url.Values{"mode": {"rw"}, "_pragma": {"trusted_schema=off", "busy_timeout=1000"}}
	if readonly {
		params.Set("mode", "ro")
		params.Add("_pragma", "query_only=on")
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: params.Encode()}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return project(ctx, db)
}
