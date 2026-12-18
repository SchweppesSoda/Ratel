package hostfs

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// SQLite reserves the literal sqlite_ prefix. LIKE would also hide
// application objects such as sqliteHistory from a schema fingerprint.
const SQLiteApplicationSchema = "SELECT type,name,tbl_name,sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*' ORDER BY type,name"

// SQLiteMember includes volatile evidence for same-run comparisons. Persisted
// adapter fingerprints choose their own fields and stable ordering.
type SQLiteMember struct {
	IdentityInfo
	Size, Modified int64
	Digest         string
}

type SQLiteIssue string

func (e SQLiteIssue) Error() string { return string(e) }

// SQLiteFamily observes a whole source family without opening it with SQLite.
// When dst names a fresh private replica, copy committed pages and let SQLite
// rebuild its own shared-memory index. Never replay a possible hot journal.
// Callers must compare a second observation before using a projection.
func SQLiteFamily(source, dst string, remaining int64) (map[string]SQLiteMember, error) {
	return sqliteFamily(source, dst, remaining, false)
}

// SQLiteRecoveryFamily also captures a rollback journal for recovery on
// a private copy. Never open the source database for recovery.
func SQLiteRecoveryFamily(source, dst string, limit int64) (map[string]SQLiteMember, error) {
	return sqliteFamily(source, dst, limit, true)
}

func sqliteFamily(source, dst string, remaining int64, recoverCopy bool) (map[string]SQLiteMember, error) {
	out := map[string]SQLiteMember{}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		p := source + suffix
		obs := NewProbe().Inspect(p, "sqlite", "file")
		if obs.Status == "missing" {
			continue
		}
		if obs.Info == nil || obs.Status != "present" {
			return nil, SQLiteIssue("database_unavailable")
		}
		if suffix != "" && len(out) == 0 {
			return nil, SQLiteIssue("database_unavailable")
		}
		id, ok := Identity(p, obs.Info)
		if !ok || id.Links != 1 || obs.Info.Size() > remaining {
			return nil, SQLiteIssue("database_identity_unqualified")
		}
		if !recoverCopy && suffix == "-journal" && obs.Info.Size() > 0 {
			return nil, SQLiteIssue("database_recovery_pending")
		}
		h := sha256.New()
		var w io.Writer = h
		var file *os.File
		if dst != "" && suffix != "-shm" {
			var err error
			file, err = os.OpenFile(dst+suffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, err
			}
			w = io.MultiWriter(h, file)
		}
		err := CopyVerified(p, obs.Info, remaining, w)
		if file != nil {
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
		}
		if err != nil {
			return nil, SQLiteIssue("database_changed")
		}
		end := NewProbe().Inspect(p, "sqlite", "file")
		if end.Info == nil || !os.SameFile(obs.Info, end.Info) {
			return nil, SQLiteIssue("database_changed")
		}
		after, ok := Identity(p, end.Info)
		if !ok || after != id {
			return nil, SQLiteIssue("database_changed")
		}
		out[suffix] = SQLiteMember{id, obs.Info.Size(), obs.Info.ModTime().UnixNano(), hex.EncodeToString(h.Sum(nil))}
		remaining -= obs.Info.Size()
	}
	return out, nil
}
