package chromium

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// ReferenceEvidence reports selected IDs and bounded projection counts only.
// Unrecognized values and external blobs can still contain references.
type ReferenceEvidence struct {
	SourceDigest                                 string `json:"-"`
	Counts                                       map[string]int
	Records, Blobs, Binary, Trailers             int
	Matches                                      []string
	Projected, Fields, Compressed, OpaqueStrings int
	RecoveryVerified                             bool
}

// ReferenceReader shares one pinned helper within a single profile review.
// Results and database copies never survive an individual read.
type ReferenceReader struct {
	*privateHelper
	root string
	ids  []string
}

func OpenReferences(c Endpoints, root string, ids []string) (*ReferenceReader, error) {
	if len(ids) == 0 || len(ids) > 4096 || !filepath.IsAbs(root) {
		return nil, errLayout
	}
	h, err := openHelper(c, root)
	if err != nil {
		return nil, err
	}
	return &ReferenceReader{h, root, slices.Clone(ids)}, nil
}

func (r *ReferenceReader) IndexedDB(source string) (ReferenceEvidence, error) {
	return r.read(source, "")
}

func (r *ReferenceReader) WebStorage(source string, session bool) (ReferenceEvidence, error) {
	if session {
		return r.read(source, "session")
	}
	return r.read(source, "local")
}

func (r *ReferenceReader) read(source, mode string) (out ReferenceEvidence, err error) {
	var empty ReferenceEvidence
	if r.dir == "" || !within(source, r.root) {
		return empty, errLayout
	}
	ids := r.ids
	copyDir, err := os.MkdirTemp(r.dir, "leveldb-")
	if err != nil {
		return empty, err
	}
	defer func() {
		if e := os.RemoveAll(copyDir); e != nil {
			out, err = empty, errors.Join(err, e)
		}
	}()
	before, err := snapshot(source, copyDir)
	if err != nil {
		return empty, err
	}
	result := ReferenceEvidence{Records: -1, Blobs: -1, Binary: -1, Projected: -1, Fields: -1, Compressed: -1, OpaqueStrings: -1, Trailers: -1}
	args := []string{filepath.Join(r.dir, "idb_references.cjs"), copyDir}
	if mode != "" {
		args = append(args, mode)
		result = ReferenceEvidence{}
	}
	if err = invoke(r.dir, r.node, args, ids, "", &result); err != nil {
		return empty, err
	}
	if result.Matches == nil || result.Records < 0 || result.Blobs < 0 || result.Binary < 0 || len(result.Matches) > len(ids) ||
		result.OpaqueStrings < 0 || result.OpaqueStrings > result.Records-result.Projected ||
		result.Trailers < 0 || result.Trailers > result.Records-result.Projected-result.OpaqueStrings ||
		result.Projected < 0 || result.Projected > result.Records || result.Fields < 0 || result.Compressed < 0 || result.Compressed > result.Records {
		return empty, errLayout
	}
	if mode != "" {
		n := result.Counts
		fields := []string{"entries", "structured", "metadata", "unresolved", "paseo_ui", "t3_ui", "legacy_restore", "opaque_registry", "other_keys", "invalid_ui"}
		for _, field := range fields {
			if v, ok := n[field]; !ok || v < 0 || v > 200000 {
				return empty, errLayout
			}
		}
		if len(n) != len(fields) || n["entries"] != n["structured"]+n["metadata"]+n["unresolved"] ||
			n["structured"] != n["paseo_ui"]+n["t3_ui"] ||
			n["unresolved"] != n["legacy_restore"]+n["opaque_registry"]+n["other_keys"]+n["invalid_ui"] {
			return empty, errLayout
		}
	}
	allowed := map[string]bool{}
	for _, id := range ids {
		allowed[id] = true
	}
	for _, id := range result.Matches {
		if !allowed[id] {
			return empty, errLayout
		}
		delete(allowed, id)
	}
	if err = equalsSource(source, before); err != nil {
		return empty, err
	}
	raw, err := json.Marshal(before)
	if err != nil {
		return empty, err
	}
	sum := sha256.Sum256(raw)
	result.SourceDigest = hex.EncodeToString(sum[:])
	return result, nil
}
