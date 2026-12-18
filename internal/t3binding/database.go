package t3binding

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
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

func (r reader) schema() error {
	if !t3schema.BindingSupported(r.ctx, r.tx) {
		return unverified
	}
	return nil
}

// Bind cold and WAL databases through the same private projection. T3
// can replay a journal only inside this private space.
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
	dir := filepath.Dir(source)
	if _, err := ordinary(dir); err != nil {
		return err
	}
	scratch := filepath.Clean(os.TempDir())
	if rel, err := filepath.Rel(dir, scratch); err == nil && filepath.IsLocal(rel) {
		return unverified
	}
	releaseSource, e := hostfs.FenceDirectory(dir)
	if e != nil {
		return e
	}
	defer releaseSource()
	path, release, e := agy.PrivateReplicaFile(scratch)
	if e != nil {
		return e
	}
	defer release()
	before, e := hostfs.SQLiteRecoveryFamily(source, path, maxDB)
	if e != nil || len(before) == 0 {
		return unverified
	}
	params := url.Values{"mode": {"rw"}, "_pragma": {"trusted_schema=off", "query_only=on", "busy_timeout=5000"}}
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
	after, e := hostfs.SQLiteRecoveryFamily(source, "", maxDB)
	if e != nil || !reflect.DeepEqual(after, before) {
		return unverified
	}
	return nil
}
