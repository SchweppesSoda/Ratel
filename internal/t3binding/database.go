package t3binding

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	_ "modernc.org/sqlite"
)

const maxDB = 512 << 20
const maxRows = 20000
const v2 = "orchestration_v2_projection_"

type object = map[string]any

var unverified = errors.New("unverified local evidence")

type problem string

func (p problem) Error() string { return string(p) }

type fileStamp struct {
	Device uint64
	File   string
	Size   int64
	Time   time.Time
	Digest string
}

func observe(path, kind string) (os.FileInfo, error) {
	view := hostfs.NewProbe().Inspect(path, "t3 binding", kind)
	if view.Status == "missing" {
		return nil, os.ErrNotExist
	}
	if view.Info == nil {
		return nil, unverified
	}
	return view.Info, nil
}
func proof(path string, info os.FileInfo) (fileStamp, error) {
	id, ok := hostfs.Identity(path, info)
	if !ok || (!info.IsDir() && id.Links != 1) {
		return fileStamp{}, unverified
	}
	return fileStamp{Device: id.Device, File: id.File, Time: info.ModTime(), Size: info.Size()}, nil
}
func ordinary(path string) (string, error) {
	p := hostfs.Local(path)
	if p == "" {
		return "", unverified
	}
	_, e := observe(p, "dir")
	return p, e
}

func members(path, dest string, hash bool) (map[string]fileStamp, error) {
	result := map[string]fileStamp{}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		file := path + suffix
		info, e := observe(file, "file")
		if suffix != "" && errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || info.Size() > maxDB {
			return nil, unverified
		}
		stamp, e := proof(file, info)
		if e != nil {
			return nil, e
		}
		if suffix != "-shm" && hash {
			h := sha256.New()
			var dst io.Writer = h
			var output *os.File
			if dest != "" {
				output, e = os.OpenFile(dest+suffix, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
				if e != nil {
					return nil, e
				}
				dst = io.MultiWriter(h, output)
			}
			e = hostfs.CopyVerified(file, info, maxDB, dst)
			if output != nil {
				closeErr := output.Close()
				if e == nil {
					e = closeErr
				}
			}
			if e != nil {
				return nil, e
			}
			stamp.Digest = fmt.Sprintf("%x", h.Sum(nil))
		}
		result[suffix] = stamp
	}
	return result, nil
}

type reader struct {
	ctx context.Context
	tx  *sql.Tx
}

func (r reader) rows(query string, consume func(object) error, args ...any) error {
	rs, e := r.tx.QueryContext(r.ctx, query, args...)
	if e != nil {
		return e
	}
	defer rs.Close()
	keys, e := rs.Columns()
	if e != nil {
		return e
	}
	for n := 0; rs.Next(); n++ {
		if n >= maxRows {
			return unverified
		}
		values := make([]any, len(keys))
		ptr := make([]any, len(keys))
		for i := range values {
			ptr[i] = &values[i]
		}
		if e = rs.Scan(ptr...); e != nil {
			return e
		}
		row := object{}
		for i, k := range keys {
			if s, ok := values[i].(string); ok && len(s) > 1<<20 {
				return unverified
			}
			row[k] = values[i]
		}
		if e = consume(row); e != nil {
			return e
		}
	}
	return rs.Err()
}

func (r reader) schemaDigest() (string, error) {
	h := sha256.New()
	e := r.rows("SELECT type,name,tbl_name,sql FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,name", func(row object) error {
		for _, k := range []string{"type", "name", "tbl_name", "sql"} {
			if row[k] == nil {
				_, _ = io.WriteString(h, "-1:")
				continue
			}
			value, ok := row[k].(string)
			if !ok {
				return unverified
			}
			fmt.Fprintf(h, "%d:%s", len(value), value)
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (r reader) schema() error {
	digest, e := r.schemaDigest()
	if e != nil || schemaVersions[digest] == "" {
		return unverified
	}
	return nil
}

// Read cold databases immutable. Recover nonempty WALs or journals only in a private copy.
// The on-disk namespace and the complete copied members are checked again before publication.
func inSnapshot(root string, work func(reader) error) error {
	return databaseSnapshot(filepath.Join(root, "userdata", "statev2.sqlite"), func(r reader) error {
		if e := r.schema(); e != nil {
			return e
		}
		return work(r)
	})
}

func databaseSnapshot(source string, work func(reader) error) error {
	before, e := members(source, "", false)
	if e != nil {
		return e
	}
	path := source
	_, wal := before["-wal"]
	_, journal := before["-journal"]
	copied := wal || journal
	params := url.Values{"mode": {"ro"}, "immutable": {"1"}, "_pragma": {"trusted_schema=off", "query_only=on", "busy_timeout=5000"}}
	if copied {
		dir, e := os.MkdirTemp("", "ratel-t3-read-*")
		if e != nil {
			return e
		}
		path = filepath.Join(dir, "snapshot.sqlite")
		defer func() {
			for _, s := range []string{"-shm", "-wal", "-journal", ""} {
				_ = os.Remove(path + s)
			}
			_ = os.Remove(dir)
		}()
		before, e = members(source, path, true)
		if e != nil {
			return e
		}
		params.Del("immutable")
		params.Set("mode", "rw")
	}
	dbPath := filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		dbPath = "/" + dbPath
	}
	loc := url.URL{Scheme: "file", Path: dbPath, RawQuery: params.Encode()}
	db, e := sql.Open("sqlite", loc.String())
	if e != nil {
		return e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r := reader{ctx, tx}
	if e = work(r); e != nil {
		return e
	}
	after, e := members(source, "", copied)
	if e != nil || !reflect.DeepEqual(after, before) {
		return unverified
	}
	return nil
}
