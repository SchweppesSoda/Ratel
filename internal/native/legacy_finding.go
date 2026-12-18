package native

import (
	"path/filepath"
	"strings"
)

// The legacy index is an aggregate finding. Its leftover IDs never become
// independently deletable native sessions.
func (c *catalog) legacyFinding(o options) doc {
	const id = "legacy-session-index"
	if len(o["thread_id"]) > 0 {
		selected := false
		for _, s := range o["thread_id"] {
			if strings.HasPrefix(id, s) {
				selected = true
				break
			}
		}
		if !selected {
			return nil
		}
	}
	residual := []string{}
	for _, sid := range keys(c.legacy) {
		if c.rows[sid] == nil && len(c.rollouts[sid]) == 0 {
			residual = append(residual, sid)
		}
	}
	if len(residual) == 0 {
		return nil
	}
	sample := residual
	if len(sample) > 25 {
		sample = sample[:25]
	}
	details := doc{"finding_type": "legacy_index_only", "legacy_index_path": filepath.Join(c.root, "session_index.jsonl"), "entry_count": c.legacyRows, "unique_thread_count": len(c.legacy), "duplicate_entry_count": c.legacyRows - len(c.legacy), "residual_thread_count": len(residual), "residual_thread_ids_sample": sample, "sample_truncated": len(sample) != len(residual), "malformed_line_count": c.legacyMalformed, "thread_delete_supported": false, "needs_quarantine": false, "cleanable": false, "cleanup_blocked_reason": "Legacy index entries are not thread/delete targets.", "cleanup_blocker_codes": []string{"legacy_index_not_thread_target"}, "manual_review_required": true, "direct_legacy_index_edit_supported": false, "logs_2_direct_cleanup_supported": false, "diagnostic_artifact_present": true}
	return doc{"platform": "native", "platform_session_id": "session_index.jsonl", "thread_id": id, "reason": "Legacy session_index.jsonl contains entries with no thread index row or rollout", "platform_updated_at_ms": nil, "codex_indexed": false, "codex_archived": nil, "has_codex_artifacts": false, "rollout": nil, "details": details, "platform_db": filepath.Join(c.root, "state_5.sqlite"), "codex_home": c.root, "codex_bin_hint": nil}
}
