# Local agent management and safety boundaries

Ratel records how local runtimes, frontends and physical stores relate, verifies Skill sources and client evidence, and cleans explicitly selected records through qualified adapters. Each domain has its own evidence and authorization.

| Domain | Entry points | Scope |
|---|---|---|
| Environment inventory and diagnosis | `environment inventory`, `environment doctor` | Bounded, read-only installation, runtime, selection and storage metadata |
| Configuration and lifecycle | `agent-management` Skill and the dedicated Claude connection/import and Cindy memory commands | Verified package channel or client interface with its own plan |
| Skill sources and deployment | [Skillshare](skillshare-integration.md) and [Ratel diagnostics](manager-integration.md) | One writer per target, independent sources, static policy, client evidence and historical recovery |
| Record operations | `records`, `delete`, `operation` | Exact engine, physical store, record and mutation family |
| Runtime files | `maintenance space/inventory/plan/apply/status/verify` | Physical accounting, qualified categories, frozen file handles and recovery |

`environment doctor` diagnoses installation evidence. `agent doctor` inspects record-operation targets and ownership. An environment report confers no record deletion authority.

## Connection and discovery

`claude-connect` binds an existing configuration and target paths to a SHA-256 before updating a Paseo custom provider or T3 default `claudeAgent` binary and home. Offline `--clients-closed` records the caller's assertion. `claude-import` creates frontend entries through the client's interface. Paseo accepts a complete Claude UUID. T3's qualified import operates on recent project history across engines and requires authorization for that scope. A positive acknowledgement and a verified native reference are separate observations. Verify uncertain imports before retrying.

`cindy-memory inspect` reads project ownership and file attributes. An explicit export reads the selected shards into a new snapshot. Source memory and loader instructions have separate ownership and verification. Direct reads can reuse the project check, then follow the existing project instructions and `MEMORY.md` to the required shards. [Claude connections](../skills/agent-management/references/claude-connections.md)

Inventory distinguishes installation, frontend selection and data roots for standalone, desktop-bundled, Cindy-managed and T3 ACP runtimes. The `larj.environment-inventory.v1` schema records declared and executed versions separately, physical aliases separately from equal copies, and absent candidates separately from failures and uncovered scope. The default inventory reads allowlisted metadata without running discovered programs or reading chat bodies or authentication secrets. Login status, model availability and successful generation need their own evidence.

A custom T3 `agy acp` binding belongs to the `antigravity-acp` protocol family, with an `antigravity-cli` executable candidate and `launch_mode_hint=cli_acp`. Its native root remains unresolved and its cleanup status is `unsupported_cli_acp`. Managed runtimes and historical per-instance paths remain separate. Cindy discovery recognizes both `codex/<version>/codex` and `codex-package/<version>/bin/codex` (with `.exe` on Windows). Explicit runtime paths take precedence.

### Windows launch environments

An application launched by a persistent tray program or another desktop application can inherit an older PATH. A launcher can also supply a separate environment. Diagnose installation source, persistent machine/user PATH, the inspecting shell, the actual frontend/server process and explicit `binaryPath` separately. Use PID, start time and executable path for a specific process observation. The inventory's `process_executables` input describes external observations. It reads the caller's or explicitly supplied PATH. Other processes' environments and persistent values require separate inspection. [Windows environment variables](https://learn.microsoft.com/en-us/windows/win32/procthread/environment-variables)

Check active tasks and close the actual launcher chain normally before restarting under the intended user. Verify actual command selection, provider handshake, authentication, model discovery and task execution separately. Remove temporary absolute path overrides when restoring default lookup. Windows package identity and AppData redirection can expose different physical files at the same apparent path. A handle from the inspecting process describes that process's view. Verify the actual consumer. [Windows PATH inheritance](../skills/agent-management/references/runtime-and-migration.md#windows-path-inheritance) and [file visibility](../skills/agent-management/references/runtime-and-migration.md#windows-file-visibility-and-appdata-redirection)

### Maintenance and deployment

Identify install channel, stable command, active consumers and existing stores before changing an installation. Equal runtime bytes or a global installation do not establish that a managed copy is unused. Select migration, retention and cleanup scope per task. Runtime removal, extracted cache disposal, complete instance retirement and individual record deletion each require their own proof. For example, switching T3 to CLI ACP can leave credentials, settings and records in a previous instance. Inspect linked shared Skills separately. Ratel has no universal profile-retirement writer. [Retired instances](../skills/agent-management/references/antigravity.md#distinguish-uninstall-results-from-discarded-instance-data)

Discover each host independently. Device-specific paths, consumers, credentials and approvals are bound to that host. Tests inject home, AppData, PATH and client selections. They cover both runtime layouts, explicit selection, redirects, hard links, denied reads, budgets, missing runtimes, uncertain bindings and isolated profiles. Environment routing precedes record adapters.

## Shared execution

`internal/cli` owns parsing, the command catalog and routing. `internal/environment` inspects installation metadata. `internal/skillmgr` compares sources and records client evidence. `internal/records`, `internal/native` and the frontend packages qualify store-specific operations. `internal/legacy` reads historical approvals and coordinates durable state. `internal/hostfs` provides file identity and Windows transaction primitives. `internal/remote` routes requests to the selected execution host.

A plan binds stable IDs, physical stores, dependencies, expected changes and fingerprints. Writers recheck the frozen observations under lock. Results carry counts, blockers and verification. The operation contract preserves historical JSON action names such as `delete_conversation` and `repair_legacy_index`.

A UI session can contain current and historical engine bindings. Different databases can reuse the same UI ID. Bind a selection to the host, physical database, engine, native target and historical boundary. Codex keys include `CODEX_HOME` and thread ID. Pi and Claude require their own session/config roots. Credentials and account IDs are diagnostic evidence. Read failures and per-record blockers stay attached through filtering, grouping and planning.

Normal standalone records need no frontend reference. In a proven third-party store, `orphan_native` describes an unbound root or a Codex child with a proven missing parent. Unknown engines or unresolved ownership yield `unverified`. Candidate display, reference state and available writer are independent. Codex descendants follow native parent edges. Pi `parentSession` identifies fork provenance. Claude subagents are files in a session's qualified manifest. Local `native`/`codex-native` targets cover the official Codex store and qualified Desktop coding state. Cloud conversations, projects and remote history are outside that scope. [Adapter contracts](adapters.md)

## Frozen scope and exact writers

A snapshot can contain native SQLite catalog metadata, active and archived rollout headers, legacy index entries, relation edges and complete descendant closures, local Desktop catalog/UI references, current or historical Cindy references, Pi/Claude manifests, process ownership and source failures. Each action freezes the exact target, impact, row/file/schema fingerprint and blockers. A top-level operation may approve several child batches. Each child writes one physical store and one mutation family, and each committed batch survives later failure. A new target requires a new plan.

| Evidence | Available action |
|---|---|
| Frontend tombstone and retained native history | Plan separate native and frontend batches |
| Qualified index-only or rollout-only record | Delete the complete thread |
| Duplicate rollout or mismatched catalog path | Keep or explicitly delete all verified copies in the frozen scope |
| Orphaned spawned thread | Display and freeze its complete required descendants |
| Broken relation, residual index or local Desktop entry | Select the exact row, file repair or structured local state |
| Cindy mapping | Remove the exact current or historical reference, or approve an eligible session batch |
| Pi or Claude session | Remove only its proved file or complete manifest |
| Same ID in independent stores | Select each storage-qualified record independently |
| Active reference, failed source or identity conflict | Return a scoped blocker |

Legacy enum values `repair_index_path` and `quarantine_artifacts` remain readable in historical JSON.

**Codex.** One app-server per native batch calls the official `thread/delete` in the correct home. If the API leaves an approved rollout, the residual writer requires its full fingerprint, thread ID, an ordinary single-link file under the store and absence of index and active references. A relation repair matches one `thread_spawn_edges` row by parent, child, status, full row and schema fingerprints. Open edges, duplicate rows and uncertain schema block execution.

**Cindy.** A tombstone batch binds `status='deleted'`, the precise rows and supported session dependencies in a single database transaction. Active or archived rows require their own explicitly qualified scope. Current-reference cleanup clears exactly one `sdk_session_id`. Historical cleanup removes `fromSdkSessionId` from a selected `agent_switch` JSON value bound to its message ID, row fingerprint and content hash. It preserves all other fields. Duplicate keys or drift block publication.

**Legacy index and Desktop state.** The legacy index writer removes complete approved stale lines. The Desktop writer requires `host_id='local'` and deletes exact catalog rows and structured ID references. Shared SQLite and JSON changes require closure, qualified schema, a transaction or atomic replacement, the expected impact, a temporary rollback copy and post-write reads.

**Orca.** Journal schema 4 and record schema 2 contribute inventory and protection independently of writer eligibility. Protection sources cannot add selectable records. Operation v2 freezes profile locators and refreshes known sources. For the qualified Windows/Codex managed-account path, v3 freezes the binary, configuration and startup effects. Child v2 coordinates startup across the physical root and persists execution state. Historical v1/v2 hashes remain bound to original evidence.

**Herdr.** A schema 3 saved snapshot exposes current and restore references. Its default reader lacks native roots. Explicit `--inspect-clients` can add bounded protocol 22 metadata without mapping a public live pane ID onto a persisted object. Probe and writer coverage remain separate. A complete requested inventory can coexist with blocked deletion. A separate Windows path with explicit native and runtime bindings has its own writer and acceptance requirements. [Adapter matrix](adapters.md) and [operation CLI](operation-cli.md)

## Ownership, verification and recovery

On Windows, `hostfs.InspectProcessImages` supplies PIDs and image names. The Desktop census uses `records.FrontendImage` to recognize possible writers. It cannot establish profile independence. During provider dispatch only a bound, held child process can be excluded. A running client with an unresolved profile or a failed census prevents closure.

Joint routing pairs one frontend with its engine. Source discovery records a path, role and configuration origin. It retains conflicts when roles overlap. A Desktop review partitions roots into absent names, bounded layouts and unresolved sources. The first two need runtime leases. Inspection reports coverage and candidate fields separately. Only the writer can issue a frozen proof. A blocking review ends planning before Desktop images or native row proofs are built. A passing review is discarded and the writer must requalify the sources.

SQLite family checks bind identity, size, modification time and content for the database, WAL, SHM and journal. Private copies rebuild SHM. Native and Antigravity readers reject a nonempty rollback journal. T3 binding can recover it privately within a 512 MiB family budget. These observations detect drift at comparison points. They cannot exclude another writer.

Joint child results validate each fresh outcome before carrying forward historical mutations. A contradictory completion or malformed blocker leaves the outcome unknown. A previous completion survives failed verification as historical evidence only. Use the same operation ID for [recovery](agent-operation-contract.md). Never replay an unknown request.

Native session and standalone rollout deletions are permanent. Temporary rollback copies for shared SQLite, legacy index and Desktop JSON survive until a verified write, a successful rollback or reconciliation of an uncertain result. Journals preserve in-flight evidence. Eligible completed operations can be compacted to a receipt containing plan hash, action status, blocker codes, counts and timestamps under the recorder's retention rules. The receipt records the outcome and cannot restore deleted content. `--yes` leaves target selection, client closure and plan binding in force. An uncertain writer is never automatically sent again. [State maintenance](state-maintenance.md)
