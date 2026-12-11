package orcarecords

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var partDepth = map[string]int{"workspaceSession": 2, "workspaceSessionsByHostId": 3, "remoteLayoutSnapshots": 3,
	"worktreeMeta": 1, "worktreeMetaByIdentity": 1, "worktreeIdentityAliases": 1}

type documentPart struct{ key, payload string }

func documentParts(value any, depth int, path []string) []documentPart {
	m := asControllerDoc(value)
	if depth == 0 || len(m) == 0 {
		return []documentPart{{compact(path), compact(value)}}
	}
	var result []documentPart
	for _, key := range controllerKeys(m) {
		result = append(result, documentParts(m[key], depth-1, append(path, key))...)
	}
	return result
}

// Orca reconstructs the JSON bytes in ordinal order. Matching the leaf
// values alone would let a divergent recoverable generation through.
func checkParts(ctx context.Context, tx *sql.Tx, state doc, docs map[string]profileDocument, revision int64) error {
	invalid := errors.New("orca_joint_segmented_versions_diverged")
	rows, e := tx.QueryContext(ctx, `SELECT domain,domain_version,revision,updated_at,content_hash,legacy_revision
        FROM profile_state_document_parts_meta ORDER BY domain`)
	if e != nil {
		return e
	}
	defer rows.Close()
	expected := map[string]map[string]string{}
	for rows.Next() {
		var name, digest string
		var version, rev, updated, legacy int64
		if e = rows.Scan(&name, &version, &rev, &updated, &digest, &legacy); e != nil {
			return invalid
		}
		d, ok := docs[name]
		if !ok || partDepth[name] == 0 || version != 1 || rev < 1 || rev > revision || updated < 0 || digest != d.digest || legacy != d.revision {
			return invalid
		}
		d.split = true
		docs[name] = d
		expected[name] = map[string]string{}
		for _, part := range documentParts(state[name], partDepth[name], []string{}) {
			expected[name][part.key] = part.payload
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	parts, e := tx.QueryContext(ctx, "SELECT domain,part_key,ordinal,payload,content_hash FROM profile_state_document_parts ORDER BY domain,ordinal")
	if e != nil {
		return e
	}
	defer parts.Close()
	var domain string
	var previous []string
	var ordinal int64
	var entire strings.Builder
	finish := func() bool {
		if domain == "" {
			return true
		}
		entire.WriteString(strings.Repeat("}", len(previous)))
		return hashController([]byte(entire.String())) == docs[domain].digest
	}
	for parts.Next() {
		var name, key, payload, digest string
		var n int64
		if e = parts.Scan(&name, &key, &n, &payload, &digest); e != nil {
			return e
		}
		if name != domain {
			if !finish() {
				return invalid
			}
			domain, ordinal, previous = name, -1, nil
			entire.Reset()
		}
		value, e := hostfs.DecodeJSON([]byte(payload))
		if e != nil || n <= ordinal || digest != hashController([]byte(payload)) || expected[name][key] == "" || expected[name][key] != compact(value) {
			return invalid
		}
		ordinal = n
		delete(expected[name], key)
		keys, e := hostfs.DecodeJSON([]byte(key))
		if e != nil {
			return invalid
		}
		var path []string
		for _, part := range controllerItems(keys) {
			path = append(path, text(part))
		}
		common := 0
		for common < min(len(path), len(previous)) && path[common] == previous[common] {
			common++
		}
		if len(previous) > 0 {
			if common >= len(previous) {
				return invalid
			}
			entire.WriteString(strings.Repeat("}", len(previous)-common-1))
			entire.WriteByte(',')
		}
		for i, k := range path[common:] {
			if i > 0 || len(previous) == 0 {
				entire.WriteByte('{')
			}
			entire.WriteString(compact(k))
			entire.WriteByte(':')
		}
		entire.WriteString(payload)
		previous = path
	}
	if e = parts.Err(); e != nil {
		return e
	}
	if !finish() {
		return invalid
	}
	for _, remaining := range expected {
		if len(remaining) > 0 {
			return invalid
		}
	}
	return nil
}

func writeParts(ctx context.Context, tx *sql.Tx, domain string, value any, digest string, revision, updated int64) error {
	parts := documentParts(value, partDepth[domain], []string{})
	rows, e := tx.QueryContext(ctx, "SELECT part_key FROM profile_state_document_parts WHERE domain=?", domain)
	if e != nil {
		return e
	}
	defer rows.Close()
	var existing []string
	for rows.Next() {
		var key string
		if e = rows.Scan(&key); e != nil {
			return e
		}
		existing = append(existing, key)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for _, key := range existing {
		if !slices.ContainsFunc(parts, func(p documentPart) bool { return p.key == key }) {
			if _, e = tx.ExecContext(ctx, "DELETE FROM profile_state_document_parts WHERE domain=? AND part_key=?", domain, key); e != nil {
				return e
			}
		}
	}
	for i, part := range parts {
		_, e = tx.ExecContext(ctx, `INSERT INTO profile_state_document_parts(domain,part_key,ordinal,payload,content_hash)
          VALUES(?,?,?,?,?) ON CONFLICT(domain,part_key) DO UPDATE SET ordinal=excluded.ordinal,payload=excluded.payload,content_hash=excluded.content_hash`,
			domain, part.key, i, part.payload, hashController([]byte(part.payload)))
		if e != nil {
			return e
		}
	}
	_, e = tx.ExecContext(ctx, `UPDATE profile_state_document_parts_meta SET revision=?,legacy_revision=?,updated_at=?,content_hash=? WHERE domain=?`, revision, revision, updated, digest, domain)
	return e
}
