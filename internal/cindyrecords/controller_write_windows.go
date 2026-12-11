package cindyrecords

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"golang.org/x/sys/windows"
)

func cindyClosed() error {
	snap, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return bad("cindy_controller_client_census_unavailable")
	}
	defer windows.CloseHandle(snap)
	var ent windows.ProcessEntry32
	ent.Size = uint32(unsafe.Sizeof(ent))
	n := 0
	for e = windows.Process32First(snap, &ent); e == nil; e = windows.Process32Next(snap, &ent) {
		n++
		if n > 20000 {
			return bad("cindy_controller_client_census_unavailable")
		}
		name := strings.ToLower(windows.UTF16ToString(ent.ExeFile[:]))
		if name == "cindy.exe" || name == "cindydev.exe" || name == "xdt-maker.exe" {
			return bad("cindy_controller_frontend_running_or_profile_unqualified")
		}
	}
	if n == 0 || !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return bad("cindy_controller_client_census_unavailable")
	}
	return nil
}

type controllerBackup struct{ dir, file, manifest *os.File }

func (b *controllerBackup) close() {
	for _, f := range []*os.File{b.manifest, b.file, b.dir} {
		if f != nil {
			f.Close()
		}
	}
}
func (b *controllerBackup) discard() error {
	for _, f := range []*os.File{b.manifest, b.file, b.dir} {
		if f != nil {
			if e := agy.DiscardRecoveryHandle(f); e != nil {
				return e
			}
			if e := f.Close(); e != nil {
				return e
			}
		}
	}
	return nil
}
func verifiedBackupFile(path string, data []byte) (*os.File, error) {
	f, e := agy.NewRecoveryImage(path)
	if e != nil {
		return nil, e
	}
	clean := func(err error) (*os.File, error) { agy.DiscardRecoveryHandle(f); f.Close(); return nil, err }
	if n, e := f.Write(data); e != nil || n != len(data) {
		return clean(bad("cindy_controller_backup_write_failed"))
	}
	if e = f.Sync(); e != nil {
		return clean(e)
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return clean(e)
	}
	read, e := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
	if e != nil || !bytes.Equal(read, data) {
		return clean(bad("cindy_controller_backup_verification_failed"))
	}
	return f, nil
}
func cindyBackup(f cindyFrozen, img controllerImage) (*controllerBackup, error) {
	folder := filepath.Join(f.profile, ".larj-cindy-session-"+str(f.plan["plan_sha256"])[:18])
	b := &controllerBackup{}
	var e error
	b.dir, e = agy.PinRecoveryDirectory(folder, false)
	if e != nil {
		return nil, bad("cindy_controller_private_recovery_unavailable")
	}
	b.file, e = verifiedBackupFile(filepath.Join(folder, "database.sqlite"), img.old)
	if e == nil {
		meta := doc{"schema": "ratel.cindy-controller-backup.v1", "operation_id": f.op, "plan_sha256": f.plan["plan_sha256"], "database": f.database, "database_id": f.proof["database_id"], "original_sha256": sum(img.old), "expected_sha256": sum(img.new), "expected_rows_sha256": img.witness["expected_rows_sha256"]}
		data, err := legacy.CanonicalJSON(meta)
		if err != nil {
			e = err
		} else {
			b.manifest, e = verifiedBackupFile(filepath.Join(folder, "manifest.json"), data)
		}
	}
	if e != nil {
		b.discard()
		b.close()
		return nil, e
	}
	return b, nil
}
func controllerWrite(f cindyFrozen, expected doc, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "unknown", Details: doc{"cindy_controller_witness": expected}}
	if f.proof["backup"] != nil {
		return r, bad("cindy_controller_cross_store_checkpoint_unqualified")
	}
	if e := cindyClosed(); e != nil {
		return r, e
	}
	release, e := hostfs.FenceDirectory(f.profile)
	if e != nil {
		return r, e
	}
	defer release()
	img, e := transformController(f, expected)
	if e != nil {
		return r, e
	}
	// One profile directory and one file must keep their physical identities
	// from the first read until the NTFS transaction has enlisted the stream.
	file, e := cindyID(f.database, "file")
	if e != nil {
		return r, e
	}
	dbid, pid, e := controllerIDs(f.database, f.profile)
	if e != nil || dbid != f.proof["database_id"] || pid != f.proof["profile_id"] {
		return r, bad("cindy_controller_database_or_profile_changed")
	}
	backup, e := cindyBackup(f, img)
	if e != nil {
		return r, e
	}
	defer backup.close()
	attempted := false
	defer func() {
		if !attempted {
			backup.discard()
		}
	}()
	action := str(f.action["action_id"])
	e = native.CommitCindySQLiteImage(f.database, doc{"device": file[0], "inode": file[1]}, img.old, img.new, func() error {
		if err := cindyClosed(); err != nil {
			return err
		}
		if err := mark(action, "mutation_started", false); err != nil {
			return err
		}
		attempted = true
		return nil
	})
	if e != nil {
		return r, e
	}
	r.Modified = true
	if e = mark(action, "mutation_observed", true); e != nil {
		return r, e
	}
	fresh, e := f.physical(true)
	if e != nil {
		return r, e
	}
	if fresh.present || fresh.witness["schema_sha256"] != expected["schema_sha256"] || fresh.witness["original_rows_sha256"] != expected["expected_rows_sha256"] {
		return r, bad("cindy_controller_committed_state_changed")
	}
	if e = mark(action, "verified", true); e != nil {
		return r, e
	}
	if e = backup.discard(); e != nil {
		return r, e
	}
	r.Goal, r.ScanComplete, r.Verified = "complete", true, []string{action}
	return r, nil
}
