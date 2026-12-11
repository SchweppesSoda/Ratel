package native

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"golang.org/x/sys/windows"
)

// Missing rollout directories, native tables/sidecars and desktop ownership names
// are reserved together. An existing tree needs a qualified membership fence.
var aggregateReserved = append(desktopSources(), "sessions", "archived_sessions", "state_5.sqlite-wal", "state_5.sqlite-shm", "state_5.sqlite-journal", "sqlite", ".orca-managed-home")

func aggregateDatabaseLease(root string) (*os.File, error) {
	path := filepath.Join(root, "state_5.sqlite")
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, fmt.Errorf("the original database cannot exclude other writers: %w", e)
	}
	f := os.NewFile(uintptr(h), path)
	if _, e = aggregateHeldID(f); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

func aggregateWritable(root string, trees map[string]doc) error {
	for _, n := range aggregateReserved {
		path := filepath.Join(root, n)
		if trees[path] != nil && (n == "sessions" || n == "archived_sessions") {
			continue
		}
		if hostfs.NewProbe().Entry(path).Status != "missing" {
			return fmt.Errorf("cannot reserve existing native or desktop membership path %s", n)
		}
	}
	return nil
}

func aggregateHeldID(f *os.File) (doc, error) {
	id, ok := hostfs.OpenIdentity(f)
	info, err := f.Stat()
	if !ok || id.Links != 1 || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0200 == 0 {
		return nil, unproven
	}
	return doc{"device": id.Device, "inode": json.Number(id.File)}, nil
}

func aggregateDirectory(tx *hostfs.FileTransaction, path string, expected doc) (*os.File, error) {
	dir, err := tx.OpenDirectory(path)
	if err != nil {
		return nil, err
	}
	id, ok := hostfs.OpenIdentity(dir)
	st, err := dir.Stat()
	current := doc{"device": id.Device, "inode": json.Number(id.File)}
	if !ok || err != nil || !st.IsDir() || canonical(current) != canonical(expected) || hostfs.CheckStreams(dir, true) != nil {
		dir.Close()
		return nil, errors.New("approved rollout directory changed")
	}
	return dir, nil
}

func aggregateReadHeld(f *os.File, want []byte) error {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	got, e := io.ReadAll(io.LimitReader(f, int64(len(want))+1))
	if e != nil {
		return e
	}
	if !bytes.Equal(got, want) {
		return errors.New("held bytes differ from the frozen image")
	}
	return nil
}
func aggregateHeldMetadata(f *os.File, want doc) error {
	var st windows.ByHandleFileInformation
	h := windows.Handle(f.Fd())
	if e := windows.GetFileInformationByHandle(h, &st); e != nil {
		return e
	}
	seen := doc{}
	if e := aggregateFstat(f, seen); e != nil {
		return e
	}
	for k, v := range (doc{"ctime_ns": seen["ctime_ns"], "mtime_ns": st.LastWriteTime.Nanoseconds(), "file_attributes": st.FileAttributes, "size": int64(st.FileSizeHigh)<<32 | int64(st.FileSizeLow)}) {
		if canonical(v) != canonical(want[k]) {
			return fmt.Errorf("enlisted aggregate %s differs from the approved original", k)
		}
	}
	return nil
}
func aggregateWriteHeld(f *os.File, b []byte) error {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	if e := f.Truncate(0); e != nil {
		return e
	}
	if n, e := f.Write(b); e != nil {
		return e
	} else if n != len(b) {
		return io.ErrShortWrite
	}
	if e := f.Sync(); e != nil {
		return e
	}
	return aggregateReadHeld(f, b)
}
