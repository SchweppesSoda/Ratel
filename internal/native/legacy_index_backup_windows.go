package native

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const aggregateRaw = "session_index.jsonl.before"
const aggregateManifest = "manifest.json"

type aggregateBackup struct {
	parent, leaf, raw, manifest *os.File
	id, dir                     string
}

func (b *aggregateBackup) close() {
	if b == nil {
		return
	}
	for _, f := range []*os.File{b.manifest, b.raw, b.leaf, b.parent} {
		if f != nil {
			f.Close()
		}
	}
}
func (b *aggregateBackup) discard() error {
	entries, e := b.leaf.ReadDir(-1)
	if e != nil {
		return e
	}
	names := make([]string, 0, len(entries))
	for _, d := range entries {
		names = append(names, d.Name())
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{aggregateManifest, aggregateRaw}) {
		return errors.New("recovery directory contains an unapproved object")
	}
	for _, f := range []*os.File{b.raw, b.manifest, b.leaf} {
		if e = agy.DiscardRecoveryHandle(f); e != nil {
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
	}
	if _, e = os.Lstat(b.dir); !errors.Is(e, os.ErrNotExist) {
		return errors.New("disposal of verified rollback files was not confirmed")
	}
	return nil
}
func createAggregateBackup(control string, p, a doc, s *aggregateSnapshot) (*aggregateBackup, error) {
	stamp, e := time.Parse(time.RFC3339Nano, str(p["created_at"]))
	if e != nil {
		return nil, e
	}
	id := strings.Replace(stamp.UTC().Format("20060102T150405.000000Z"), ".", "", 1) + "-" + str(p["plan_sha256"])[:16]
	parent := filepath.Join(control, "legacy-index-backups")
	b := &aggregateBackup{id: id, dir: filepath.Join(parent, id)}
	fail := func(e error) (*aggregateBackup, error) {
		b.close()
		return nil, fmt.Errorf("private rollback image %s: %w", id, e)
	}
	if b.parent, e = agy.PinRecoveryDirectory(parent, true); e != nil {
		return fail(e)
	}
	if b.leaf, e = agy.PinRecoveryDirectory(b.dir, false); e != nil {
		return fail(e)
	}
	if b.raw, e = agy.NewRecoveryImage(filepath.Join(b.dir, aggregateRaw)); e != nil {
		return fail(e)
	}
	if e = aggregateWriteHeld(b.raw, s.original); e != nil {
		return fail(e)
	}
	core := doc{"schema_version": 1, "state": "prepared", "operation": "repair", "backup_id": id, "created_at": time.Now().UTC().Format(time.RFC3339Nano), "storage_path": legacy.PathSpelling(s.root), "storage_identity": s.owner, "index_relative_path": aggregateName, "backup_file": aggregateRaw, "original_sha256": s.originalSHA, "original_size": len(s.original), "new_sha256": s.expectedSHA, "new_size": len(s.desired), "target_identity": s.identity, "approved_snapshot_fingerprint": s.fingerprint, "source_backup_id": nil, "operation_details": doc{"residual_thread_ids": s.residual, "removed_lines": s.removed}}
	core["manifest_core_sha256"] = hash(core)
	if b.manifest, e = agy.NewRecoveryImage(filepath.Join(b.dir, aggregateManifest)); e != nil {
		return fail(e)
	}
	if e = aggregateWriteHeld(b.manifest, append([]byte(canonical(core)), '\n')); e != nil {
		return fail(e)
	}
	return b, nil
}
