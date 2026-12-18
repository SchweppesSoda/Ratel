package native

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func titleIndexBytes(root string) ([]byte, fileID, error) {
	var raw []byte
	id, err := readFile(filepath.Join(root, aggregateName), func(r io.Reader) error {
		var e error
		raw, e = io.ReadAll(io.LimitReader(r, (32<<20)+1))
		if len(raw) > 32<<20 {
			return unproven
		}
		return e
	})
	return raw, id, err
}

func titleStamp(file fileID, raw []byte) string {
	return hash([]any{file, sha(raw)})
}

// The catalog and the rewrite must describe the same physical generation.
// A new file with identical bytes is also a different observation.
func (c *catalog) observedTitleIndex() ([]byte, fileID, error) {
	raw, id, err := titleIndexBytes(c.root)
	if err == nil && c.legacyStamp != titleStamp(id, raw) {
		return nil, fileID{}, changed
	}
	return raw, id, err
}

// The native writer removes matching IDs and emits retained lines with LF.
// Bind the entire image, including repeated names, timestamps and row order.
func freezeTitleIndex(c *catalog, roots []string) (doc, error) {
	selected := map[string]bool{}
	indexed := false
	for _, root := range roots {
		for _, id := range append([]string{root}, c.descendants(root)...) {
			selected[id] = true
			if c.legacy[id] != nil {
				indexed = true
			}
		}
	}
	if !indexed {
		return nil, nil
	}
	if len(roots) != 1 {
		return nil, errors.New("select one titled native family per operation")
	}
	raw, id, err := c.observedTitleIndex()
	if err != nil {
		return nil, err
	}
	var after bytes.Buffer
	count := 0
	for tail := raw; len(tail) > 0; {
		chunk, rest, line, kind := splitAggregate(tail)
		tail = rest
		v, e := hostfs.DecodeJSON(line)
		m, ok := v.(doc)
		if e != nil || !ok || !rolloutUUID.MatchString(str(m["id"])) || kind == "cr" {
			return nil, errors.New("unqualified session index line")
		}
		if selected[str(m["id"])] {
			count++
			continue
		}
		if kind != "lf" {
			return nil, errors.New("native index rewrite would change a retained line ending")
		}
		after.Write(chunk)
	}
	if count == 0 {
		return nil, changed
	}
	return doc{"before": sha(raw), "after": sha(after.Bytes()), "file_id": id.Inode, "device": id.Device, "lines": count}, nil
}

func (z writeProof) checkTitleIndex(after bool) error {
	if z.titleIndex == nil {
		return nil
	}
	raw, id, err := titleIndexBytes(z.root)
	if err != nil {
		return err
	}
	want := str(z.titleIndex["before"])
	if after {
		want = str(z.titleIndex["after"])
	} else if id.Inode != z.titleIndex["file_id"] || canonical(id.Device) != canonical(z.titleIndex["device"]) {
		return changed
	}
	if sha(raw) != want {
		return errors.New("session index differs from the approved image")
	}
	return nil
}

// Keep optional inspection separate from the inventory hash and writer proof.
// Only IDs in the selected inventory may appear as keys in the report.
func (c *catalog) selectionEvidence(targets []doc) doc {
	entries := doc{}
	report := doc{"records": entries, "authorizes_delete": false, "title_index_verified": false}
	root, e := ownerID(c.root)
	db, err := plainID(filepath.Join(c.root, "state_5.sqlite"))
	if e != nil || err != nil {
		return report
	}
	report["store_identity"] = root
	report["database_identity"] = db
	for _, target := range targets {
		id := str(target["native_thread_id"])
		entries[id] = doc{"sqlite": c.rows[id] != nil, "rollouts": len(c.rollouts[id]), "missing_guardian": c.missingGuardian(id), "title_lines": 0}
	}
	raw, _, err := c.observedTitleIndex()
	if err != nil {
		return report
	}
	lines, lf := 0, 0
	for tail := raw; len(tail) > 0; {
		_, rest, line, kind := splitAggregate(tail)
		tail = rest
		v, e := hostfs.DecodeJSON(line)
		m, ok := v.(doc)
		id := str(m["id"])
		if e != nil || !ok || !IsThreadID(id) {
			return report
		}
		if entry, ok := entries[id].(doc); ok {
			entry["title_lines"] = entry["title_lines"].(int) + 1
		}
		lines++
		if kind == "lf" {
			lf++
		}
	}
	report["title_lines"] = lines
	report["lf_lines"] = lf
	report["title_index_verified"] = lines == c.legacyRows && c.legacyMalformed == 0
	if report["title_index_verified"] == true {
		report["title_index_fingerprint"] = c.legacyStamp
	}
	return report
}
