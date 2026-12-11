// Package agy inventories the qualified Antigravity CLI summary projection.
package agy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	_ "modernc.org/sqlite"
)

const rowLimit = 20000

type schemaObject struct{ kind, name, table, sql string }
type member struct {
	device       uint64
	file, digest string
}

func failure(k string) error { return errors.New("antigravity_cli_" + k) }

var tokens = regexp.MustCompile("--[^\\r\\n]*|/\\*[\\s\\S]*?\\*/|'(?:''|[^'])*'|\"(?:\"\"|[^\"])*\"|`(?:``|[^`])*`|\\[[^\\]]*\\]|[\\pL\\pN_]+|[^\\s]")

func objects(ctx context.Context, db *sql.DB) ([]schemaObject, error) {
	r, e := db.QueryContext(ctx, "SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type,name LIMIT 20001")
	if e != nil {
		return nil, failure("database_corrupt")
	}
	defer r.Close()
	out := []schemaObject{}
	for r.Next() {
		var o schemaObject
		if e = r.Scan(&o.kind, &o.name, &o.table, &o.sql); e != nil {
			return nil, e
		}
		out = append(out, o)
		if len(out) > rowLimit {
			return nil, failure("database_schema_budget_exceeded")
		}
	}
	return out, r.Err()
}
func validateDatabase(ctx context.Context, db *sql.DB) (bool, error) {
	actual, e := objects(ctx, db)
	if e != nil {
		return false, e
	}
	byName := map[string]schemaObject{}
	for _, o := range actual {
		byName[o.name] = o
	}
	search := byName["search_schema_version"].name != "" || byName["conversations_fts"].name != ""
	expect := append([]schemaObject{}, requiredSchema...)
	if search {
		scratch, e := sql.Open("sqlite", ":memory:")
		if e != nil {
			return false, e
		}
		defer scratch.Close()
		scratch.SetMaxOpenConns(1)
		for _, ddl := range []string{searchVersionSQL, searchSQL} {
			if _, e = scratch.ExecContext(ctx, ddl); e != nil {
				return false, failure("database_schema_unqualified")
			}
		}
		shadow, e := objects(ctx, scratch)
		if e != nil {
			return false, e
		}
		expect = append(expect, shadow...)
	}
	withParents := byName["conversation_parents"].name != ""
	if withParents {
		expect = append(expect, schemaObject{"table", "conversation_parents", "conversation_parents", parentSQL})
	}
	required := map[string]bool{}
	for _, o := range expect {
		seen, ok := byName[o.name]
		if !ok || seen.kind != o.kind || seen.table != o.table || !reflect.DeepEqual(tokens.FindAllString(seen.sql, -1), tokens.FindAllString(o.sql, -1)) {
			return false, failure("database_schema_unqualified")
		}
		required[o.name] = true
	}
	for _, o := range actual {
		if !required[o.name] && o.kind != "index" {
			return false, failure("database_schema_unqualified")
		}
	}
	check, e := db.QueryContext(ctx, "PRAGMA quick_check")
	if e != nil {
		return false, failure("database_corrupt")
	}
	var key string
	good := check.Next() && check.Scan(&key) == nil && key == "ok" && !check.Next() && check.Err() == nil
	check.Close()
	if !good {
		return false, failure("database_corrupt")
	}
	if search {
		var n int
		var version int64
		if e = db.QueryRowContext(ctx, "SELECT count(*),coalesce(max(version),-1) FROM search_schema_version").Scan(&n, &version); e != nil || n != 1 || version < 0 {
			return false, failure("search_schema_version_unqualified")
		}
		rows, e := db.QueryContext(ctx, "SELECT DISTINCT conversation_id FROM conversations_fts LIMIT 20001")
		if e != nil {
			return false, failure("search_index_corrupt")
		}
		n = 0
		for rows.Next() {
			var id string
			n++
			if n > rowLimit {
				rows.Close()
				return false, failure("search_index_budget_exceeded")
			}
			if e = rows.Scan(&id); e != nil || !validID.MatchString(id) {
				rows.Close()
				return false, failure("session_id_invalid")
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return false, failure("search_index_corrupt")
		}
		// FTS integrity-check is permitted only inside the private replica.
		if _, e = db.ExecContext(ctx, "INSERT INTO conversations_fts(conversations_fts) VALUES('integrity-check')"); e != nil {
			return false, failure("search_index_corrupt")
		}
	}
	return withParents, nil
}
func databaseFiles(source, dst string) (map[string]member, error) {
	out := map[string]member{}
	remaining := int64(512 << 20)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		p := source + suffix
		obs := hostfs.NewProbe().Inspect(p, "antigravity", "file")
		if obs.Status == "missing" && suffix != "" {
			continue
		}
		if obs.Status != "present" || obs.Info == nil {
			return nil, failure("database_unavailable")
		}
		id, ok := hostfs.Identity(p, obs.Info)
		if !ok || id.Links != 1 || obs.Info.Size() > remaining {
			return nil, failure("database_identity_unqualified")
		}
		if suffix == "-journal" && obs.Info.Size() > 0 {
			return nil, failure("database_recovery_pending")
		}
		h := sha256.New()
		var w io.Writer = h
		var f *os.File
		var e error
		if dst != "" && suffix != "-shm" {
			f, e = os.OpenFile(dst+suffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return nil, e
			}
			w = io.MultiWriter(h, f)
		}
		e = hostfs.CopyVerified(p, obs.Info, remaining, w)
		if f != nil {
			closeErr := f.Close()
			if e == nil {
				e = closeErr
			}
		}
		if e != nil {
			return nil, failure("database_changed")
		}
		end := hostfs.NewProbe().Inspect(p, "antigravity", "file")
		if end.Info == nil {
			return nil, failure("database_changed")
		}
		after, ok := hostfs.Identity(p, end.Info)
		if !ok || id != after || !os.SameFile(obs.Info, end.Info) {
			return nil, failure("database_changed")
		}
		out[suffix] = member{id.Device, id.File, hex.EncodeToString(h.Sum(nil))}
		remaining -= obs.Info.Size()
	}
	return out, nil
}

// ReplicaIdentity binds name, inode and content for a group of independently read SQLite stores.
func ReplicaIdentity(source string) (string, error) {
	members, err := databaseFiles(source, "")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if m, ok := members[suffix]; ok {
			fmt.Fprintf(h, "%d:%s|%d|%d:%s|%s\n", len(suffix), suffix, m.device, len(m.file), m.file, m.digest)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReadReplica inspects an isolated copy, then rechecks the source SQLite and sidecar identities.
func ReadReplica(source string, work func(context.Context, *sql.DB) error) error {
	return withReplica(source, func(ctx context.Context, db *sql.DB, _ string) error { return work(ctx, db) })
}

func withReplica(source string, work func(context.Context, *sql.DB, string) error) error {
	temporary := filepath.Clean(os.TempDir())
	if rel, err := filepath.Rel(filepath.Dir(source), temporary); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return failure("temporary_root_overlaps_native_scope")
	}
	temp, release, e := newReplicaSpace(temporary)
	if e != nil {
		return e
	}
	defer release()
	copyPath := filepath.Join(temp, "copy.db")
	before, e := databaseFiles(source, copyPath)
	if e != nil {
		return e
	}
	p := filepath.ToSlash(copyPath)
	if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: url.Values{"mode": {"rw"}, "_pragma": {"trusted_schema=off", "busy_timeout=1000", "temp_store=memory"}}.Encode()}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if e = work(ctx, db, copyPath); e != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return failure("database_replica_timeout")
		}
		return e
	}
	if e = db.Close(); e != nil {
		return e
	}
	after, e := databaseFiles(source, "")
	if e != nil || !reflect.DeepEqual(before, after) {
		return failure("database_changed")
	}
	return nil
}

func privateRows(root string, instance bool) ([]map[string]any, error) {
	var rows []map[string]any
	err := ReadReplica(filepath.Join(root, "conversation_summaries.db"), func(ctx context.Context, db *sql.DB) error {
		parents, err := validateDatabase(ctx, db)
		if err != nil {
			return err
		}
		rows, err = readRows(ctx, db, root, instance, parents)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}
