# Cindy storage contract

## Windows qualification, 2026-12-14

Local joint deletion qualifies the stored definitions independently of the application version.
The core tables, indexes and triggers must match the packaged schema. The adapter also accepts
empty ordinary rowid tables with no hidden columns, foreign keys, partial or expression indexes,
or added triggers or views. It checks the 0178 settlement table and indexes separately.
A settlement referencing the target blocks deletion. Daily session usage, auxiliary usage
receipts and plugin usage events remain in the retained-row fingerprint, including historical
session IDs. Other populated additions require review. The plan binds the entire schema.

### Dated recovery copies

For an exact local Codex tree, separately authorize `--cindy-migration-backups` on
`delete plan`. Cindy may automatically restore an older database after corruption.
Each dated copy must belong to the selected database. The reader checks its digest and
inventory schema even when the session is absent. A match requires the same session ID,
creation time, local engine and native root, with no competing history binding.
Every changed image must also pass full write qualification and retained-row checks.
The reader limits data-bearing copies to 16 files, 128 MiB each and 256 MiB combined.
Unrecognized recovery sources, including a populated `.bak.clean`, block this operation.

The writer holds unchanged copies and stages matching copies, the live database and
selected location removals in one NTFS transaction. Only confirmed native completion
permits publication. Verification checks the original file set, identities, expected
digests and retained rows. An unconfirmed native or frontend result requires the
original operation ID and preserved journals. Never replay it or manually restore a
shared copy. Verify each operation before planning another change to the same files.

### Orphan checks

An orphan selection freezes the current database, account registry, locations and
all dated recovery images. Current or historical handles in the live database
protect their threads. A dated reference requires separate approval by exact
Cindy session ID and native tree. The same ID or its messages in the live
database block this route. The writer holds the unchanged live file and
reserves its SQLite companion names. A recovery-only schema with six earlier
column omissions is qualified by its full DDL digest and uses the same row
and FTS checks as current images. See [schema evidence](upstream-benchmarks.md).

Without a native binary, only existing location files for absent native UUIDs
can be selected. The reader checks the native index, titles, lineage, rollout
names, headers, paths and all recovery references. The transaction reserves
each location and its lock, watches the selected Home for changes and repeats
the absence check before commit. The single frontend child has no native
delete request. Verification rechecks absence, retained files and location
removal. Never replay an unknown result. See [operation commands](operation-cli.md#commands).

### Core schema and account evidence

The Windows Go adapter recognizes Cindy 0.1.172 migration 0177 by its complete SQLite schema digest. The regression fixture rebuilds the 315 definitions from migration 0176 with zero user rows, replays the packaged migration and matches all 320 definitions from the installed product. Tests use synthetic conversations and reopen the resulting database in a fresh process. The source checkout records the digests, provenance and license in `internal/cindyrecords/testdata/README.md`. [Migration SQL](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/drizzle/0177_review_start_receipts.sql) · [Trigger definitions](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/drizzle/scripts/0177_review_start_receipts.ts)

For an approved local session, the joint writer checks the review receipts, both directions of review projections, stable message-to-FTS row IDs and all retained rows. A receipt whose source is selected can cascade with that session. A child reference crossing the selection boundary, altered trigger or incomplete schema blocks the operation before native dispatch. Crash tests interrupt the process after native dispatch, after the native callback returns and after the frontend commit. The original ID preserves a verified frontend observation or reports an uncertain result. The cases are in `internal/cindyrecords/joint_review_windows_test.go` in the source checkout.

With an explicit local Codex or Claude store, `records` reports the historical account evidence and any mapping failure with the frontend row. Codex joins the native SQLite row and the rollout to the owner’s per-thread location if one exists. A split SQLite/history home, another account with the same UUID, an unfinished index write or an unverified location remains unmapped. Only a verified local Codex mapping supplies `codex_home` in either the session list or the database snapshot. Claude configuration directories and plugin defaults cannot establish this mapping. Remote references retain their execution-host locator. [Account and location routing](adapters.md#binding-each-native-codex-record)

Independent Desktop inspection captures the volume and file ID of each
home when observed. A later directory at the same path cannot inherit
that identity. An ID in a separate catalog is still reported. Only an
account-specific location, row and rollout join counts as a historical
mapping, and the mapping alone grants no deletion authority.

For an independent CindyGlobal profile, a closed 0176 or 0177 database
can qualify with only local project aliases, recent working directories
and the initial search and vector bookkeeping. The check covers every
physical table of the active database and each matching backup. The
shared schema reader retains the original ordered definition digest.
Unresolved session history, a device binding, an unpaired backup,
a sidecar or a populated account directory prevents this approval.
No extension or migration runs. See [independent source protection](operation-cli.md#official-desktop-inventory-and-completion).

A new Codex plan freezes the selected index names, bytes, physical identities and any extra directory whose timestamp can change. After confirmed native completion, one NTFS transaction publishes the frontend change, those index removals and the observed checkpoint. Other threads’ location files stay in place. When an old approval has no location witness, status and verification check that the selected locations are absent. A newly encountered location or a required directory outside the original write scope calls for a fresh plan. Verification of a committed operation compares the originally approved registry file with its frozen identity and digest. [Original-ID recovery](operation-cli.md)

## Independent history during official Desktop deletion

The official Windows operation retains Cindy's private history, backups and
display references. For each selected UUID it checks the active SDK binding
against its account's location metadata. Both the rollout and SQLite
destination must be demonstrably separate. An unbound active SDK session
can invoke external lookup. A split location can repair an official index.
Either risk blocks that selection. Pin existing location identities and
reserve missing names during dispatch. An unrelated session, backup or
updater file gives no authority to edit that data. Current login does not
prove historical ownership. See [consumer evidence](upstream-benchmarks.md#联合操作的实际消费者)
and [independent storage rules](native-desktop-boundary.md).

## Historical evidence

The following sections describe the earlier Python implementation on `python-dev`. Its record-cleanup behavior was checked against [makecindy/cindy at
8b512ba5396f83a242838d172dbd7afb19183265](https://github.com/makecindy/cindy/tree/8b512ba5396f83a242838d172dbd7afb19183265).
It does not infer compatibility from the installed application version alone.

Project-memory export is a separate, explicitly selected content operation.
It uses the local `owners/<owner>/maker-memory/<scope>/meta.json.absPath` layout
and curated shard names checked at [b6b6685](https://github.com/makecindy/cindy/tree/b6b668550e2cd276e047e666640ea3d727dac027).
The lossy scope directory name locates a candidate; it does not prove project
identity. `environment cindy-memory inspect/export` never changes Cindy's
memory store or record references. See the [Claude connection workflow](../skills/agent-management/references/claude-connections.md)
for selection and downstream instruction loading.

## Storage and selection

`cindy_isolation_plan.py` prepares an existing-default split using the product's
`legacyCodexDefault` discriminator and the verified physical `codex-home`.
Registration and an auth file do not prove authentication. Its field patches
preserve unrelated bindings and reject concurrent changes; recovery retains
completed batches and target increments instead of restoring a whole database.

`cindy_isolation_merge.py` supplies a transaction-only native-row merge from an
attached, frozen `incoming` snapshot. It rejects primary-key conflicts, unknown
triggers and schema differences, rewrites only frozen rollout paths and compares
complete inserted rows inside SQLite without returning chat payloads. The caller
still owns mutation admission, lifecycle confirmation, durable checkpoints and
cross-database consistency. These internal preparation primitives are not a live
migration CLI or deletion authority; source cleanup requires a fresh verified
record-operation plan after runtime acceptance.

Cindy's frontend SQLite database and each resolved native home remain separate
physical stores. The default Codex subscription account can select the official
`~/.codex` or the dedicated `codex-home` according to `legacyCodexDefault`; an
unresolved dedicated home must never silently fall back to the official one.
See [default-account and legacy routing](adapters.md#codex-default-account-and-legacy-routing)
for the version-qualified product branches and the manager's parsing limits.
The native catalog supplies project and parent/descendant evidence
to both inventory and planning, including records without frontend references.
Existing Windows normal/extended path aliases match only after the shared path
identity helper proves they refer to the same object. A full path is not a prefix
selector; unique display-name prefixes remain a convenience.

Native parent/descendant deletions are coalesced into non-overlapping frozen
cascades. Frontend references are released only for their own positively verified
native outcome. An unknown native result still requires status/verify and never
permits a repeated request. A failure to capture the native scope before any
request is classified as blocked by the operation API, with the actual metadata
error propagated to its result and child checkpoint. The legacy verifier retains
its `unknown` classification for an unprovable scope; `preflight_blocked=true`
distinguishes that from an ambiguous mutation.

## Frontend schema proof

The [upstream schema](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/src/main/localDb/schema.ts)
uses a standalone FTS5 index and, in newer migrations, stable message-to-FTS row
IDs. `cindy_schema.py` owns the supported complete trigger definitions and index
shape checks shared by reference cleanup and session cleanup.

Supported persistent trigger generations:

| Migration | Index behavior |
| --- | --- |
| [0017](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/drizzle/0017_add_messages_fts.sql) | Index non-rewound messages by message ID |
| [0066](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/drizzle/scripts/0066_slim_messages_fts.ts) | Restrict indexed message roles |
| [0095](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/drizzle/scripts/0095_scope_messages_fts_update_trigger.ts) | Restrict update-trigger execution |
| [0096](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/drizzle/scripts/0096_stabilize_messages_fts_rows.ts) | Stable `messages_fts_rows` mapping |
| [0100](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/drizzle/scripts/0100_segment_messages_fts_cjk.ts) | Persistent fallback for connections without Cindy's temporary CJK triggers |

The CJK tokenizer and temporary triggers belong to Cindy's connection. Janitor
does not install or simulate them. The closed-client operation uses the upstream
persistent fallback, changes only `agent_switch` reference metadata, and deletes
selected rows. Unrelated indexed message content is preserved.

The optional [0034 rewind trigger](https://github.com/makecindy/cindy/blob/8b512ba5396f83a242838d172dbd7afb19183265/apps/desktop/drizzle/0034_add_chat_embedding_vec.sql)
is also matched by its complete definition. It only runs on `UPDATE OF rewind_at`,
which neither content-reference cleanup nor session deletion performs. Its
presence does not require activating vector cleanup during reference updates.

Whole-session deletion also supports migration `0122_auto_review_projections`
as shipped in Cindy 0.1.99. Its installed SQL and script excerpts, with source
hashes, are pinned in `tests/fixtures/cindy/auto_review_0122.sql`. All four
auto-review triggers and the complete projection-table definition must match;
additional triggers on that table remain blocked. Message deletion invalidates
only projections whose session or lead is selected, and both foreign keys cascade
when those sessions are deleted. The plan fingerprints the affected cache rows,
checks them again before writing, and verifies both reference columns are empty
after deletion. Unrelated projections remain unchanged. Reference-only cleanup
also qualifies the complete generation: current references update only
`sdk_session_id`, and history references update only `content` on an unchanged
`agent_switch` row belonging to the approved session. Neither update activates
the auto-review triggers; projection revisions and payloads remain unchanged.

Cindy 0.1.166 also installs the task-history guards from migration 0163 and the
pending-model trigger from 0169. The installed SQL excerpts (`python-dev:tests/fixtures/cindy/deleted_task_history_0163.sql`)
pin their complete definitions and source digests. Hard deletion recognizes
the exact trigger families because they run only on inserts or updates.
Partial or modified families remain blocked. This does not qualify reference
updates, where the late-preview trigger could purge history after an SDK ID
change on a soft-deleted row.
An unbound, soft-deleted Claude task stays visible to Cindy cleanup but is not
a Claude native reference. Historical bindings still participate in protection.

On Windows, session cleanup discovers Cindy's bundled SQLite vector extension
under the per-user installation or the standard Program Files installation roots.
An explicit extension path takes precedence; missing or non-file candidates do
not bypass the schema checks.

Trigger names alone are insufficient: complete normalized SQL fingerprints must
match one supported generation. Unknown triggers, altered index layouts, or
triggers on the index dependencies block deletion. Reference plans run a set
guard once per database before returning ready. Apply repeats its exact guards
under the write transaction. Each business statement must affect exactly one
approved row; FTS shadow writes do not count as extra business rows.
The collection guard includes exact authorized soft-deleted rows together with
all retained references to the selected native IDs. A mixed selection therefore
keeps both sets under fingerprint checks while still rejecting new live references.

Whole-session deletion still requires `status=deleted` or the exact explicit
frontend session ID authorization described in [operation-cli.md](operation-cli.md).
Project/all-projects selection does not silently add retained frontend rows.
Session deletion validates its trigger contract while freezing evidence and
again before execution. A guard failure before mutation does not restore a
backup over an unchanged database.

Schedule-run deletion supports the original run schema and the generation with
the nullable `trigger_source TEXT` column observed on 2026-11-11. The complete
schedule trigger and dependency checks apply to both generations. When present,
`trigger_source` participates in the frozen row metadata and before/after hashes,
including drift checks for unselected runs. Existing plans for the original schema
retain their original metadata representation.

## Regression evidence

`tests/fixtures/cindy/fts_*.sql` contains attributed SQL excerpts from the pinned
upstream migrations. Tests instantiate temporary SQLite databases, exercise
history-reference removal and complete session deletion, and check neighboring
sessions, messages, search results and stable FTS rows. Modified same-name
triggers and index dependency triggers must fail before the first write.

Additional operation tests cover normal/extended Windows paths, project records
without frontend rows, visible subagent lineage, frontend preflight blockers,
native startup drift, and mixed native outcomes. Live cleanup is never a test.
