# Findings, observations and candidate actions

A finding records an adapter's evidence of an inconsistent state. The planner groups findings by physical store and full thread ID into an observation. It evaluates known catalog rows, rollouts, descendants, active references and scan coverage before proposing a candidate action. Approval covers only the frozen scope. Other physical stores and undiscovered aliases have their own boundaries.

## Frontend residue

A Cindy soft-deletion finding requires `sessions.agent_kind='codex'`, `status='deleted'`, a nonempty `sdk_session_id`, a compatible rollout originator, and an observed native index entry or rollout. A qualified operation can freeze the tombstone, messages, indexes and supported session-specific dependencies in one SQLite batch. Active, archived and unknown-schema rows are protected. Removing a native reference is a separate action. It clears the exact current `sdk_session_id` or removes `fromSdkSessionId` from a structured `agent_switch` message bound by message ID, row fingerprint and content hash.

## Native integrity

| Finding | Required evidence and available action |
|---|---|
| `index_missing_rollout` | `state_5.sqlite` contains the thread but its configured file and same-ID active/archived rollouts are absent. Whole-thread deletion usually has low risk. A synthetic Codex 0.144.6 rehearsal converged through the official API. |
| `rollout_missing_index` | The native rollout has a valid `session_meta` and no index row. Codex 0.144.6 removed an isolated synthetic instance. Require a verified unique identity, absence of conflicts and explicit selection of the high-risk delete. |
| `index_rollout_path_mismatch` | The index path and observed same-ID rollout disagree. An interrupted move, archive or duplicate can cause this. Keep the record or explicitly approve high-risk whole-thread deletion with every verified copy. Any known residual yields a partial result. |
| `orphaned_subagent_thread` | Native evidence identifies a spawned child and both the parent row and rollout are absent. Paths, names and shared working directories alone do not establish parentage. Offer deletion only after ruling out an open edge and freezing all descendants. Refresh the precise closure before execution. |
| `residual_spawn_edge` | An endpoint of a recorded relationship is missing. A `remove_broken_relation` action needs a unique, non-open row with exact parent, child, status, schema fingerprint and complete row fingerprint. A surviving verified child may have a separately selectable high-risk `delete_conversation`. |
| `legacy_index_only` | A complete `session_index.jsonl` can contain stale lines. Match each selected UUID against SQLite and active and archived rollouts. Freeze its exact lines, the retained bytes and the original file identity. Unrelated malformed lines remain byte-for-byte intact. An unreadable source, unsafe path or changed membership blocks repair. Run `repair_legacy_index` separately under the home lock. The Windows writer updates the same file in an NTFS transaction, verifies the result and removes the temporary rollback copy on success. |
| `desktop_state_orphan` | The local Desktop `host_id='local'` catalog still has an ID with no native row or active/archived rollout. This can leave an item in the sidebar after native deletion. Private Desktop schema requires a supported probe. Multiple catalogs, nonlocal hosts, incompatible schema, newly present native evidence or drift block the write. `remove_desktop_state` requires explicit high-risk approval, closed clients, the full snapshot hash and a consistent temporary rollback copy. It removes exact rows and structured ID references, then rereads the result. |

Duplicate rollouts support retention or an individually approved whole-thread deletion once identities and scope are verified. Ratel offers no path-guessing repair or quarantine action for duplicates and mismatches. A soft-deleted frontend entry can lead to separate `delete_conversation` and `remove_frontend_reference` approvals. Each finding also permits keeping the record.

## Compatibility fields

| Field | Meaning |
|---|---|
| `platform` | `cindy`, `native` or `codex-desktop` |
| `platform_session_id` | Frontend session ID or native identity for certain native findings |
| `thread_id` | Full Codex conversation ID |
| `reason` | Human-readable explanation |
| `platform_db` | Source DB, possibly empty or the native state DB |
| `codex_home` | Physical native store root |
| `rollout` | First-line metadata and the observed path, without chat content |
| `codex_indexed` | Whether a current index entry exists |
| `details.finding_type` | Native integrity classification |
| `details.thread_delete_supported` | Legacy adapter opinion about the official API |
| `details.cleanable` | Adapter-specific qualification |
| `details.cleanup_blocked_reason` | Specific blocker |
| `details.needs_quarantine` | Legacy manual-review flag |

The JSON candidate includes a stable action ID, risk, availability, blocking reason, impact and snapshot fingerprint. Use the full action ID in automation. Interactive row numbers can change between previews.
