# Multi-client record cleanup acceptance

Use the [Windows matrix](go-migration-roadmap.md#离线联合删除的实施与验收) for supported combinations and the [operation contract](agent-operation-contract.md) for live work. Evaluate each frontend, engine, host and storage format separately.

## Architecture and invariants

| Question | Evidence required | Regression in the source checkout |
|---|---|---|
| Which record did the user select? | Execution host, physical store, historical owner and exact ID. Expand native descendants only within approval. | `internal/native/family_test.go`, `internal/cindyrecords/records_location_windows_test.go` |
| Can another owner resume it? | Separate current bindings, switches, imported handles, recovery copies and browser projections. A healthy inventory can coexist with blocked planning. | `internal/native/frontend_inspect_windows_test.go`, `internal/chromium/testdata/idb_metadata_test.cjs` |
| What can change before commit? | Bind the binary, database family, sidecars, directory identities, registration names and necessary leases. Recheck after acquisition and on cold reads. | `internal/native/frontend_protection_windows_test.go`, `internal/cli/desktop_windows_test.go` |
| When may a frontend commit? | Its frozen closure must still hold and the native result must independently verify. Retain references on mixed outcomes. | `internal/native/joint_provider_windows_test.go`, `internal/native/desktop_joint_windows_test.go` |
| What survives interruption? | Original plan, hash, journal admission, completed batches, cumulative mutation and unknown outcomes. | `internal/legacy/writer_test.go`, `internal/native/joint_operation_windows_test.go` |

Physical aliases require protection even across logical stores. A failed probe cannot establish absence. The permanent root mutex serializes cooperating writers in one checkout. Existing operation locks and unresolved journals still constrain admission. See [state maintenance](state-maintenance.md).

The Desktop provider rehearsal (`internal/native/desktop_provider_windows_test.go`)
uses `RATEL_TEST_CODEX_BIN` with synthetic owners, two catalogs, a spawn
edge, two Guardian leaves, a standalone index-only Guardian, a retained
thread and five occupied sources. Selecting the family must preserve the
standalone Guardian. Selecting that Guardian must preserve the entire
family. Both paths must keep the unselected thread, title lines and remote
catalog entries intact. The rehearsal checks the stored plan, namespace
leases and cold outcome after success or interruption. Its client lifecycle
is simulated. It covers only [closed metadata layouts](operation-cli.md#official-desktop-inventory-and-completion).
For a profile with active history, backups, imports or browser replicas,
first demonstrate which operations can restore a native handle. Keep
unexplained members and unresolved devices in scope. A positive test
must bind every protected generation for the duration of the joint write.

The larger synthetic rehearsal (`internal/native/desktop_scope_windows_test.go`)
generates three projects, complete trees, independent Guardians, retained
records and overlapping Desktop owners. It checks each plan against the
same initial store and then adds two historical Cindy account namespaces,
backups, a split Home, a T3 resume handle and opaque browser and queue data.
All previous approvals must lose readiness. Each new refusal must bind the
exact selection and leave both the native and Desktop images intact. The
separate write rehearsal also checks that changing a peer plan's retained
records invalidates it even when its own target survives unchanged.

For the sequential rehearsal, use a separate synthetic store with the same
population. Replan each remaining tree after the preceding commit. Check
the published plan and both child results, every survivor digest, the
Desktop after-image and the final retained title bytes. End the rehearsal
immediately on an uncertain result. This exercises the provider and storage
transactions with simulated client closure, without interacting with a
running Desktop instance.

## Mixed independent history

Run `TestDesktopProviderMixedHistory` in addition to both original sequential rehearsals. The independent profiles include active and backed-up session databases, a previous provider home, a switch, private rollouts with overlapping native IDs, stale locators, project baselines, workspace records, an opaque authentication object and browser replicas. Compare every protected file with its preflight identity and digest after the last batch. The digest of synthetic authentication data is a test assertion only. Production uses outer evidence for private objects.

`TestHistoricalOwnersAndRepair`, `TestPrivateWALMustCoverEntireFile`, `TestIndependentServiceAndReplicaRisks`, `TestIndependentOpaqueFileAliases` and `TestMixedApprovalIdentityAndWriters` challenge those proofs with restoration paths, torn writes, changes visible only in WAL, another device, aliases, alternate streams and a live writer. `TestMixedReplicaReadback` uses the optional isolated reader to demonstrate that the browser fixtures contain real logical records. See [consumer boundaries](native-desktop-boundary.md). Production approval never runs a plugin or asks the diagnostic reader to authorize a deletion.

## Orca startup evidence

The initial Windows Orca slice bound journal 4/record 2 to one explicit Codex managed account. The target and required native descendants were approved separately from runtime homes, other accounts, frontend rows, bridges and remote writes. The close check used Toolhelp process metadata, explicit client closure, relevant lease owners with PID/host/start time, processes and descendants. A released lease with `deathEvidence=null` still needs current closure evidence.

Freeze the plain managed home and markers, account/journal sources, rollout identity and link count, aliases, `state_5.sqlite` and applicable WAL/SHM/journal, `session_index.jsonl`, configuration boundaries, the API binary, schema/migrations and complete backfill. A shared DB with unknown hard links, external SQLite storage, a path or binary change, unknown bridge/restore state, unknown startup writes or an unqualified configuration blocks that target. Inventory alias observations describe only their measured scope.

The conditional `larj.operation-plan.v3` includes versioned safety evidence in the approval hash. Startup uses a root-wide child-v2 scope and persists its checkpoint and original named Job/machine/session before launching. Every descendant must exit and the original Job's absence must be established before verifying. Rebind and recheck references, alias, config, binary and closure before mutation. Legacy v1/v2 evidence stays readable without synthesizing a new approval. A previously unstarted operation missing newly required proof must be replanned. New capability policy cannot remove recovery from an already started old operation.

The Windows lab copied a pinned 0.160.0 Codex binary into an isolated profile with temporary cwd, home, temp, AppData and XDG paths, ephemeral authentication and isolated Git configuration. It validated actual startup effects, native cascade, atomic index replacement, retained row/file identity, cold Job completion and recovery after a parent crash. The later runtime-policy v2 rehearsal added an explicitly hashed official binary, allowlisted configuration, synthetic invalid credentials, startup-generated schema/Skills and unselected sentinels through `tests.orca_configured_acceptance`. Unsupported startup artifacts, additional databases, compressed rollouts, temporary indexes or nonempty logs remain unqualified. [Lease schema](https://github.com/stablyai/orca/blob/efbf651c7bb2eec778daf1844f8228e70809ec9f/src/shared/agent-session-record.ts), [closure checks](https://github.com/stablyai/orca/blob/efbf651c7bb2eec778daf1844f8228e70809ec9f/src/main/runtime/structured-agent-session-close.ts) and [bridge storage](https://github.com/stablyai/orca/blob/efbf651c7bb2eec778daf1844f8228e70809ec9f/src/main/codex/codex-account-session-bridge.ts)

## Upgrade and recovery acceptance

A parent operation may contain multiple preapproved physical-store/mutation-family batches. New actions require a new plan. Additive inventory fields can remain separate from frozen decisions. Any new authorization evidence belongs in the approved plan hash. Changes to identity, hash or approval semantics need a versioned schema, reader and compatibility tests. A started operation retains its original evidence and can only be reconciled until its outcome is known. A still-authorized, known residual can enter a separate operation with its own ID and hash. Temporary rollback copies and compacted receipts keep their documented lifetimes.

Regression cases cover equal IDs across profiles, normal children and independent forks, unselected restore references, unreadable catalogs, unknown schema and backend, active detached writers, actual independent stores, new references or links after planning, replaced files and crashes after mutation begins. All outputs remain metadata-only. Old receipts remain diagnosable after product upgrades. A deployment or private client combination outside the tested paths requires separate evidence. [Agent result contract](agent-automation.md#result-contract)
