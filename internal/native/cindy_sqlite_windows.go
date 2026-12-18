package native

import (
	"errors"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

// CommitCindySQLiteImage publishes a verified SQLite transaction image on the
// original NTFS file. Exclusive enlistment excludes readers with stale page
// caches. The three ordinary SQLite sidecar names remain absent through commit.
func CommitCindySQLiteImage(path string, physical map[string]any, before, after []byte, beforeCommit func() error) error {
	if !filepath.IsAbs(path) || len(before) < 100 || len(after) < 100 {
		return errors.New("invalid singleton SQLite image")
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return e
	}
	defer tx.Close()
	if err := StageCindySQLiteImage(tx, path, physical, before, after); err != nil {
		return err
	}
	if e = beforeCommit(); e != nil {
		return e
	}
	return tx.Commit()
}

// StageCindySQLiteImage enlists the exact original image and all sidecar
// names in the caller's transaction, including the joint commit checkpoint.
func StageCindySQLiteImage(tx *hostfs.FileTransaction, path string, physical map[string]any, before, after []byte) error {
	if tx == nil || !filepath.IsAbs(path) || len(before) < 100 || len(after) < 100 {
		return errors.New("invalid Cindy SQLite transaction image")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := tx.Reserve(path + suffix); err != nil {
			return err
		}
	}
	file, e := tx.Open(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
	if e != nil {
		return e
	}
	defer file.Close()
	id, e := aggregateHeldID(file)
	if e != nil {
		return e
	}
	if canonical(id) != canonical(physical) || hostfs.CheckStreams(file, false) != nil {
		return errors.New("qualified Cindy database identity changed")
	}
	if e = aggregateReadHeld(file, before); e != nil {
		return e
	}
	if e = aggregateWriteHeld(file, after); e != nil {
		return e
	}
	return file.Close()
}
