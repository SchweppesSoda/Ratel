# Multi-client record cleanup implementation history

The work followed the 0.2.0 cleanup-core refactor. It qualified per-client inventory and storage boundaries first, then enabled exact writers on individual client/engine/schema/platform combinations. The [adapter reference](adapters.md), [design](design.md) and [operation CLI](operation-cli.md) describe current behavior.

## Shipped scope

- Cindy, standalone Codex, Pi and Claude use `CleanupService`, physical-store child batches, immutable approval and `status/verify`. Native records can be valid without a frontend row. Normal Codex children follow their actual parent chain, Pi forks remain independent and Claude subagents belong to a qualified manifest. Legacy fixes `5579e4f` and `2942843` addressed classification and inventory.
- Type-qualified `SourceFailure` survives selection. A known affected store can fail independently. Candidate adapters and read-only protection adapters stay separate across direct execution, planning, preflight and recovery. Historical v1 recovery remains read-only. Conditional v2 plans bind additional protection-source locators.
- Orca's qualified Windows/Codex structured-chat flow extends the original managed-account native slice to frontend and recovery records. Each combination needs independent evidence. Default discovery covers local runtime/account homes, not arbitrary remote or unbound storage.
- Herdr's schema 3 persisted reader produces current/restore metadata without guessing native roots. Its Windows flow with explicit native/runtime bindings can include pane, history and recovery copies. The optional protocol 22 inspector and the writer have separate completeness tests.
- QwenWork CN supports a qualified ordinary local conversation across its SQLite, SDK and Chromium roots. It binds main/child rows, per-session caches, LevelDB drafts, UI references and a cold verification. Shared SDK UUIDs and selected automation/import/fork/ACP dependencies can block the affected session. Generated documents, remote links and unknown formats remain outside approval.
- Paseo's bound Windows flow verifies native records, server copies, schedules, desktop IndexedDB, text drafts and layout state. It takes explicit native roots, runtime, server ID and desktop path. Archived and recovery copies retain separate profile identities. Remote/unbound plugin writers, blobs or external attachments, old caches and writes on other OS combinations need separate qualification.

## Architecture and invariants

Client discovery, native catalogs and runtime/file observations feed one evidence snapshot. Inventory and selection produce a frozen plan, an immediate guard admits the existing specific writer, and verification rereads its entire approved scope.

| Contract | Evidence and consumers |
|---|---|
| Adapter identity and capability | Client/profile, original backend, qualified engine, version/schema/runtime, independent inventory, native/frontend mutation, attribution and terminal verification. The factory, static adapter registrations and action registry constrain each writer. |
| Store and record | Local host, path namespace, storage-qualified record, identified file aliases, and completed probes. `record_identity.py`, `path_identity.py`, discovery and native catalogs own these fields. |
| References and relationships | Distinguish current, historical and restore evidence, location, typed edges, endpoints, lifecycle, conflicts and incomplete sources. Preserve those distinctions in frontend extractors and grouped catalogs. |
| Runtime and verification | Actual writer, owner root, process, server/session identity, authorized scope and drift reasons, from inspectors, guards, coordinator and specific writers. |

Presence, client ownership, reference lifecycle, relationship completeness and execution eligibility are independent facts. A compatible product version or familiar backend label cannot establish the rest. Unknown/remote locators stay opaque until their host and namespace qualify. A path alias to the same inode can require protection without merging logical stores or another client's approval.

## Delivery stages

### P0 — Contract fixtures

The baseline included separate profiles and same IDs across frontends, engines and homes, a shared Claude root, current and historical Cindy references, valid standalone roots, normal Codex children, Pi forks, complete Claude manifests, unknown backends and partial reads. The same temporary store through different entry points had to return equivalent identities, scoped failures and eligibility. Sanitized legacy fixtures retained unstarted, executing, partial, unknown and completed operation states.

### P1 — Common contracts

Typed inventory preserves each source's coverage and carries relationship evidence to its native classifier. Direct, manual and agent execution all enforce the most restrictive capability for the affected store before dispatch. A read-only selection returns a blocker even if its native engine is recognized. Unknown evidence never promotes a writer. Extra inventory projections leave old IDs and approved hashes intact.

### P2 — File aliases, process ownership and coordination

`file_aliases` and `shared_store_file_aliases` record known selected files and shared SQLite/index families, their device and file identity, link counts, symlink targets and errors. Optional missing files differ from unreadable files. Whole-machine alias search, unrelated configuration and guessed external `sqlite_home` are outside this scope. Runtime probes distinguish observed PIDs from completeness of writer coverage. The original inspector could identify Windows Codex, Desktop and Cindy processes; unknown owners, other servers and other platforms stayed unresolved until specifically qualified.

Per-root OS locks coordinate admission, durable `mutation_started`, the write, and publication. Acquire sorted roots, then the operation lock and writer exclusion. The permanent `.mutation.lock` stays in place. An unresolved journal blocks conflicting sibling operations on that root, even with a new operation ID or plan. Failed lock acquisition and an existing `apply.lock` remain blockers. Unknown outcomes have no automatic TTL or compaction. Existing legacy/child evidence retains its original hash and reader. Verify the previous operation before retrying a known residual. The original scope did not provide global exclusion across independent stores, legacy writers that ignore the lock or unproven bridges. Tests exercise real two-process contention and crash recovery.

### P3 — Orca inventory

The pinned local schema 4 journal supplies current/history references. Discover only proven runtime and managed account homes under the selected user data. Include known bridge aliases and scoped failures. Hardlink-first and symlink-fallback bridging can leave equal IDs in separate homes. Discovery must not create or synchronize them. Retain incomplete restore/hook coverage, remote references and unknown schema as such. Cover account switches, overlapping homes, hard links, independent copies, broken links, out-of-scope targets and partial reads.

### P4 — Herdr inventory

Treat persisted current/restore references separately from the optional, bounded local protocol 22 ping and `session.snapshot`. A detached daemon can remain active. An empty current layout can have useful restore state. Bound endpoint and process identity, deadline, payload size and reported protocol at both ends. Preserve server-active evidence after a successful ping followed by a failed snapshot. Keep live/persisted conflicts. The ordinary reader never starts a server or runs a pane command, restores a session or reads terminal contents. A known backend and a session ID alone cannot bind a native store. Real temporary Windows named pipes and macOS/Linux Unix sockets exercise transports, while frontend restart and writer shutdown require independent acceptance.

### P5 — Per-target writers

The initial Windows Orca slice bound journal 4/record 2 to one explicit Codex managed account. The target and required native descendants were approved separately from runtime homes, other accounts, frontend rows, bridges and remote writes. The close check used Toolhelp process metadata, explicit client closure, relevant lease owners with PID/host/start time, processes and descendants. A released lease with `deathEvidence=null` still needs current closure evidence.

Freeze the plain managed home and markers, account/journal sources, rollout identity and link count, aliases, `state_5.sqlite` and applicable WAL/SHM/journal, `session_index.jsonl`, configuration boundaries, the API binary, schema/migrations and complete backfill. A shared DB with unknown hard links, external SQLite storage, a path or binary change, unknown bridge/restore state, unknown startup writes or an unqualified configuration blocks that target. Inventory alias observations describe only their measured scope.

The conditional `larj.operation-plan.v3` includes versioned safety evidence in the approval hash. Startup uses a root-wide child-v2 scope and persists its checkpoint and original named Job/machine/session before launching. Every descendant must exit and the original Job's absence must be established before verifying. Rebind and recheck references, alias, config, binary and closure before mutation. Legacy v1/v2 evidence stays readable without synthesizing a new approval. A previously unstarted operation missing newly required proof must be replanned. New capability policy cannot remove recovery from an already started old operation.

The Windows lab copied a pinned 0.160.0 Codex binary into an isolated profile with temporary cwd, home, temp, AppData and XDG paths, ephemeral authentication and isolated Git configuration. It validated actual startup effects, native cascade, atomic index replacement, retained row/file identity, cold Job completion and recovery after a parent crash. The later runtime-policy v2 rehearsal added an explicitly hashed official binary, allowlisted configuration, synthetic invalid credentials, startup-generated schema/Skills and unselected sentinels through `tests.orca_configured_acceptance`. Unsupported startup artifacts, additional databases, compressed rollouts, temporary indexes or nonempty logs remain unqualified. [Lease schema](https://github.com/stablyai/orca/blob/efbf651c7bb2eec778daf1844f8228e70809ec9f/src/shared/agent-session-record.ts), [closure checks](https://github.com/stablyai/orca/blob/efbf651c7bb2eec778daf1844f8228e70809ec9f/src/main/runtime/structured-agent-session-close.ts) and [bridge storage](https://github.com/stablyai/orca/blob/efbf651c7bb2eec778daf1844f8228e70809ec9f/src/main/codex/codex-account-session-bridge.ts)

Each additional writer needs exact frozen targets and sources, a qualified mutation interface, scoped closure or exclusion, drift checks, full postconditions and cross-process recovery. Retained frontend references after mixed native results can be correct. Opening another engine, OS or frontend path requires its own fixture and evidence.

### P6 — Platform and release checks

The original six Windows/macOS/Linux × Python 3.10/3.12 jobs passed. This fixed duplicate discovery across case aliases on macOS and physical temp path differences. The Windows wheel worked in isolated Python 3.10 and 3.12 installations, including runtime JSON resources. Those jobs exercised their historical implementation and synthetic stores. Platform skips and a successful inventory provide no evidence of a qualified destructive writer. [Historical CI run](https://github.com/SchweppesSoda/local-agent-record-janitor/actions/runs/37208590014)

Preserve one planner catalog pass per store and one server per native batch. Healthy native examples also use one full terminal pass. Additional anomaly-dependent evidence can require more reads. Performance regressions count lower-level operations as well as catalog calls.

## Upgrade and recovery acceptance

A parent operation may contain multiple preapproved physical-store/mutation-family batches. New actions require a new plan. Additive inventory fields can remain separate from frozen decisions. Any new authorization evidence belongs in the approved plan hash. Changes to identity, hash or approval semantics need a versioned schema, reader and compatibility tests. A started operation retains its original evidence and can only be reconciled until its outcome is known. A still-authorized, known residual can enter a separate operation with its own ID and hash. Temporary rollback copies and compacted receipts keep their documented lifetimes.

Regression cases cover equal IDs across profiles, normal children and independent forks, unselected restore references, unreadable catalogs, unknown schema and backend, active detached writers, actual independent stores, new references or links after planning, replaced files and crashes after mutation begins. All outputs remain metadata-only. Old receipts remain diagnosable after product upgrades. A deployment or private client combination outside the tested paths requires separate evidence. [Agent result contract](agent-automation.md#result-contract)
