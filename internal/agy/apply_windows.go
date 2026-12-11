package agy

import (
	"path/filepath"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
	"golang.org/x/sys/windows"
)

func applyNative(a approved, o map[string][]string, mark func(string, bool) error) error {
	if err := a.qualified(); err != nil {
		return err
	}
	if err := a.guards(o); err != nil {
		return err
	}
	if err := windowsClosed(a); err != nil {
		return err
	}
	pin, e := hostfs.FenceDirectory(a.root)
	if e != nil {
		return failure("root_replaced")
	}
	defer pin()
	// Reconstruct the entire native authorization from live physical evidence.
	// No filesystem path supplied only by the serialized change list reaches a writer.
	fresh, e := fileEvidence(a.root, a.runtime, a.requested)
	if e != nil {
		return e
	}
	if !equal(fresh, a.evidence) {
		return failure("profile_changed_before_mutation")
	}
	view, e := prepareSummary(a.root, a.requested, true)
	if e != nil {
		return e
	}
	if view.before != asText(a.evidence["summary_before"]) || view.after != asText(a.evidence["summary_after"]) || !slices.Equal(view.ids, a.ids) {
		return failure("summary_transform_changed")
	}
	runtime, e := openLease(filepath.Dir(a.runtime), obj(obj(a.evidence["runtime"])["file"]), 0, 0)
	if e != nil {
		return e
	}
	defer runtime.close()
	var durable, targets, kept []*fileLease
	defer func() { dropAll(kept); dropAll(durable); dropAll(targets) }()
	refs, _ := objectsIn(a.evidence["summary_files"])
	sum, e := openLease(a.root, refs[0], windows.GENERIC_WRITE, 0)
	if e != nil {
		return e
	}
	durable = append(durable, sum)
	old, e := readLease(sum.f, maxFile)
	if e != nil {
		return e
	}
	shared := []sharedFile{{sum, old, view.replacement}}
	if c := obj(a.evidence["cache"]); c != nil {
		cache, e := openLease(a.root, obj(c["before"]), windows.GENERIC_WRITE, 0)
		if e != nil {
			return e
		}
		durable = append(durable, cache)
		raw, e := readLease(cache.f, maxText)
		if e != nil {
			return e
		}
		replacement, e := cacheProjection(raw, a.ids)
		if e != nil || contentTag(replacement) != asText(c["after_sha256"]) || !equal(len(replacement), c["after_size"]) {
			return failure("resume_cache_changed")
		}
		shared = append(shared, sharedFile{cache, raw, replacement})
	}
	units, _ := objectsIn(a.evidence["changes"])
	for _, unit := range units {
		files, _ := objectsIn(unit["files"])
		for _, f := range files {
			l, err := openLease(a.root, f, windows.DELETE, 0)
			if err != nil {
				return err
			}
			targets = append(targets, l)
		}
	}
	preserved, _ := objectsIn(a.evidence["preserved"])
	for _, unit := range preserved {
		files, _ := objectsIn(unit["files"])
		for _, f := range files {
			l, err := openLease(a.root, f, 0, windows.FILE_SHARE_READ)
			if err != nil {
				return err
			}
			kept = append(kept, l)
		}
	}
	if e = a.guards(o); e != nil {
		return e
	}
	if e = windowsClosed(a); e != nil {
		return e
	}
	if e = a.checkNamespace(nil); e != nil {
		return e
	}
	if e = a.retained(); e != nil {
		return e
	}
	for _, unit := range units {
		dirs, _ := objectsIn(unit["directories"])
		for _, d := range dirs {
			info, _, err := namesIn(a.root, asText(d["path"]))
			if err != nil || !equal(info, d) {
				return failure("artifact_directory_changed")
			}
		}
	}
	closeImages, e := makeRecovery(a, shared)
	if e != nil {
		return e
	}
	defer func() {
		if closeImages != nil {
			closeImages()
		}
	}()
	if e = mark("mutation_started", false); e != nil {
		return e
	}
	// The write can be short. Keep preimages and the same handles until a
	// complete restore has been checked. A dispatched operation never retries.
	for i, s := range shared {
		var observed func() error
		if i == 0 {
			observed = func() error { return mark("mutation_observed", true) }
		}
		if e = writeObserved(s.lease.f, s.after, observed); e != nil {
			for j := 0; j <= i; j++ {
				if err := writeLease(shared[j].lease.f, shared[j].before); err != nil {
					return failure("shared_rollback_unverified")
				}
			}
			return failure("shared_write_unverified")
		}
	}
	for _, l := range targets {
		if e = maintenance.DisposeHeldFile(l.f, l.proof); e != nil {
			return failure("session_file_disposition_failed")
		}
	}
	if e = dropAll(targets); e != nil {
		return e
	}
	for _, unit := range units {
		dirs, _ := objectsIn(unit["directories"])
		for i := len(dirs) - 1; i >= 0; i-- {
			if e = removeEmpty(a.root, dirs[i]); e != nil {
				return e
			}
		}
	}
	for _, s := range shared {
		b, err := readLease(s.lease.f, maxFile)
		if err != nil || contentTag(b) != contentTag(s.after) {
			return failure("shared_write_unverified")
		}
	}
	if e = dropAll(durable); e != nil {
		return e
	}
	if e = runtime.close(); e != nil {
		return e
	}
	if e = a.guards(o); e != nil {
		return e
	}
	if e = windowsClosed(a); e != nil {
		return e
	}
	n, e := a.physicalRemaining()
	if e != nil {
		return e
	}
	if n != 0 {
		return failure("delete_unverified")
	}
	closeImages()
	closeImages = nil
	if e = discardRecovery(a); e != nil {
		return e
	}
	return mark("verified", false)
}
