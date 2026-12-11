<a id="adapter-贡献指南"></a>

# Adapter contributor guide

For the Windows Go entry points see the [current operation matrix](go-migration-roadmap.md#离线联合删除的实施与验收). Paths marked `python-dev` document the earlier comparison implementation. Validate the active layout and the current plan before relying on a historical product observation.

An adapter establishes ownership for a particular frontend, engine and physical store. A frontend can run several engines or share a store with an independent CLI. Bind the frontend evidence and delegate writes to the qualified native or frontend writer for that combination.

<a id="bin-与数据目录的配置边界"></a>

## Executables and data directories

Resolve executable, engine home, frontend profile and session directory separately for each machine, account and provider instance. One executable can serve several homes. An observed T3 instance using a Cindy-managed Codex home establishes that instance’s configuration only. Rebuild bindings and plans when the configuration changes. For Pi, also identify the exact session file.

<a id="t3-与-paseo"></a>

### T3 and Paseo

For T3, read the thread’s `providerInstances[instanceId]` from the selected profile’s `userdata/settings.json`. For Paseo, read `agents.providers[provider]` from `config.json`. Per-agent `launchEnv` overrides the provider’s `env`. The manager’s environment is a separate observation.

| Frontend / engine | Executable evidence | Data root and limits |
| --- | --- | --- |
| T3 / Codex | `config.binaryPath` is captured as `codex_binary`. | Try `config.homePath`, instance `CODEX_HOME`, then verify the candidate `~/.codex`. |
| T3 / Claude | `config.binaryPath`. Session-file cleanup does not invoke Claude. | Try `config.homePath`, instance `CLAUDE_CONFIG_DIR`, then verify `~/.claude`. |
| T3 / Pi | The cleanup binding does not save a Pi binary. Nonempty `config.launchArgs` requires explicit binding. | `PI_CODING_AGENT_DIR` or `~/.pi/agent`. Use `PI_CODING_AGENT_SESSION_DIR` or `agentDir/sessions`. |
| T3 / agy CLI | Absolute instance `config.binaryPath`. | Check the session reference against the real user’s `.gemini/antigravity-cli` and the T3 instance’s `antigravity-acp`. Match the instance ID hash, summary `app_data_dir` and per-session database. Duplicate or mixed IDs across roots block cleanup. |
| Paseo / Codex | A single absolute `command[0]` becomes `codex_binary`. | Try `launchEnv.CODEX_HOME`, provider `env.CODEX_HOME`, then `~/.codex`. Verify the native ID. |
| Paseo / Claude | Provider `command`. Session-file cleanup does not invoke Claude. | Try `launchEnv.CLAUDE_CONFIG_DIR`, provider `env.CLAUDE_CONFIG_DIR`, then `~/.claude`. |
| Paseo / Pi | Provider `command`. The cleanup binding does not save the binary. | Resolve both Pi variables against the merged environment, with the same defaults as T3. |
| Paseo / agy CLI | Verified absolute `agy.exe`. Permitted arguments include `acp` and `acp --disable-telemetry`. | Resolve `USERPROFILE` from the merged environment, cross-check `HOME` and verify the CLI store layout. A bare `agy` leaves daemon PATH resolution unverified. |

The native adapter may try the manager’s PATH when Codex has no explicit executable. This establishes a candidate only. The engine-specific defaults for Codex, Claude and Pi use the manager’s `Path.home()` and require separate ownership checks. T3 migrates legacy `providers` defaults into its drivers, while an existing `providerInstances` entry takes precedence. Machine policy can override the executable, arguments or environment. A matching override or unreadable policy requires explicit bindings, and OpenCode location remains `unverified`.

Managed T3 Antigravity ACP uses a separate instance directory and runtime qualification. A different layout needs independent evidence. T3 and Paseo give Pi an explicit session root during discovery. A Pi install configured solely through `settings.json.sessionDir` may report `native_ids_not_in_configured_home` or `native_handle_not_in_configured_home`. Supply verified bindings or an explicit session environment. Paseo cleanup discovery does not expand arbitrary provider `extends`, and additional command arguments need qualification, including custom providers created by `claude-connect`.

References: [serverSettings.ts](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/apps/server/src/serverSettings.ts#L504-L562) · [managedPolicyFile.ts](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/packages/shared/src/managedPolicyFile.ts) · `python-dev:src/local_agent_manager/t3code_discovery.py` · `python-dev:src/local_agent_manager/paseo_discovery.py` · `python-dev:src/local_agent_manager/antigravity_cli_binding.py`

### Cindy

| Engine | Executable selection | Native store selection |
| --- | --- | --- |
| Codex | `--codex-bin`, then candidates under the profile’s managed installation. | An explicit `--cindy-codex-home` takes precedence. Otherwise resolve the owner registry’s exact `openai:native:<thread-id>`. Legacy rows with no binding use `<profile>/codex-home`. Select the frontend database separately. |
| Claude | Inventory lists candidates under `<profile>/claude-code`. Per-session deletion uses the transcript manifest. | Production CindyGlobal/Cindy uses the effective `CLAUDE_CONFIG_DIR` or `~/.claude`. Other supported profiles have a dedicated `claude-home`. Ambiguous custom roots block. Subscription-account binding has separate limits below. |
| Pi | Inventory lists candidates under `<profile>/pi`. Per-session cleanup reads the store. | The adapter resolves `<profile>/pi-agent-home/sessions`. Standalone Pi flags do not rebind Cindy per provider. |
| agy | Match the specific plugin, executable and mode. | Use the separately qualified [Cindy Agy ACP operation](operation-cli.md). Generic engine discovery alone cannot authorize a writer. |

These paths describe the adapter’s coverage. A candidate binary or highest installed version cannot establish which executable Cindy actually launched. The manager’s inherited environment cannot establish the frontend process environment.

<a id="原生订阅账号与旧独立账号"></a>

#### Native subscriptions and legacy accounts

The November 12, 2026 inspection of Cindy 0.1.133 used the installed `app.asar` version in `package.json` and `accountDirectory`, `accountOwnerPrefix`, `readAccountBinding` and `readBoundClaudeConfigDir` in `.vite/build/bootstrap-electron-BHNSmIC2.js`.

| Account kind | Observed mapping |
| --- | --- |
| Legacy independent Codex | The observed default was `<profile>/codex-accounts/<owner-key>/<provider-id>`. An `accountHome` callback can supply another path. |
| Non-default Codex subscription | `accountDirectory("openai", accountId)` maps to `~/.codex-<accountId>`. Generated IDs take the form `cindy-<owner-hash-prefix>-<uuid>`. Check old provider mappings. |
| Non-default Claude subscription | `accountDirectory("anthropic", accountId)` maps to `~/.claude-<accountId>`. `readBoundClaudeConfigDir` reads the binding. Evidence here covers source mapping only. |
| Native default | The low-level helper maps `default` to `~/.codex` or `~/.claude`. Higher-level routing determines the launch home. |

The home prefix comes from the Cindy process. Non-default IDs use the first twelve hexadecimal SHA-256 digits of the active owner. `ownerScopedUserDataPath("subscription-accounts.json")` locates `<profile>/owners/<owner-scope>/subscription-accounts.json` in the observed layout. `pools` lists accounts. Provider/target keys in `bindings` hold `providerId` and `accountId`. Directory names, email addresses and current account selections do not prove historical ownership.

A prior migration verified account reads and quota queries under an explicit Codex home. This qualifies credentials for that home only. Verify account registration, native history and frontend rows/messages/indexes separately. Removing a registration, removing a directory and migrating another frontend’s configured home each have independent effects.

<a id="codex-默认账号与旧版兼容路由"></a>

#### Codex default account and legacy routing

Cindy 0.1.136, inspected November 16, 2026, selects the effective `configDir`, therefore the subscription session’s `CODEX_HOME` and login directory, with `directoryFor`.

- An existing `pools.openai` with `legacyCodexDefault === true` uses `getCodexHome()` under `app.getPath("userData")/codex-home`.
- When an existing pool lacks true, use `os.homedir()/.codex`, even if a legacy directory exists.
- With no OpenAI pool, Cindy can infer legacy mode from bound native authentication and nonshared system credentials. `updatePool` retains established true values. First-time legacy provider migration can initialize `legacyDefault`. It does not backfill existing pools.
- Ordinary non-default accounts use `~/.codex-cindy-<owner-hash-prefix>-<uuid>`. `legacyCodexAccounts` aliases can select `legacyCodexAccountHome` independently of the default flag.

An observed pool without the flag used the official home. The date or cause of the original route change was unknown. Changing the flag selects a route. Sessions, indexes, credentials and bindings need separate migration. Recheck the owner, effective pool and each native association after upgrades, owner changes or resets. Owner-scoped registries can still point at a shared official home.

Version 0.1.136 could include `[UI language]` inside the native first user message even when hidden by Cindy. An official client sharing the home could derive its title from that message. PR 10678 stopped normal-mode injection. Check that the installed build includes the fix. Existing history, indexes and account routing have separate lifecycles.

References: [runtime.ts](https://github.com/makecindy/cindy/blob/v0.1.136/apps/desktop/src/main/subscription-accounts/runtime.ts) · [store.ts](https://github.com/makecindy/cindy/blob/v0.1.136/apps/desktop/src/main/subscription-accounts/store.ts) · [Source and version](https://github.com/makecindy/cindy/pull/10678)

<a id="cindy-订阅账号登记与登录状态"></a>

#### Cindy subscription registration and sign-in

Cindy 0.1.144 lists `pools.openai.accounts` in the active owner’s subscription registry. `subscription-account-placement.json` selects the provider. The built-in OpenAI provider is the default placement. On cancelled or failed first login, this version rolls back a newly added non-default account and its placement. Its native home and credentials can persist.

The selected Codex app-server runs `account/read` with `refreshToken: false` under the account’s `CODEX_HOME` to verify native sign-in. Verify provider registration separately after login.

References: [runtime.ts](https://github.com/makecindy/cindy/blob/v0.1.144/apps/desktop/src/main/subscription-accounts/runtime.ts#L3198-L3217) · [placement.ts](https://github.com/makecindy/cindy/blob/v0.1.144/apps/desktop/src/main/subscription-accounts/placement.ts#L91-L115) · [codex.md](../skills/agent-auth-management/references/codex.md#cindy-account-registration) · [nativeCli.ts](https://github.com/makecindy/cindy/blob/v0.1.144/apps/desktop/src/main/subscription-accounts/nativeCli.ts#L78-L130)

<a id="codex-逐条原生账号绑定"></a>

#### Binding each native Codex record

For the Windows Go source on `main`, both `cindy-<owner>.db` and `xdt-maker-<owner>.db` select `owners/<first 20 hex digits of SHA-256>/subscription-accounts.json`. A provider-qualified `native:<id>` binding, or an older unprefixed key with the matching provider, supplies the historical account. Conflicting entries block the join. Linked logins supply their directory, old Codex provider aliases use `codex-accounts/<full owner hash>/<provider>`, and removed Claude accounts may retain a history directory. An explicit home limits the search. With an OpenAI default binding and no persisted pool, the default home remains unverified. A task binding, current login or matching UUID in another home cannot establish ownership. [Legacy database naming](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/src/main/legacyUserDataMigration.ts) · [Cindy account store](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/src/main/subscription-accounts/store.ts)

For a local Codex thread with a named owner, read `codex-accounts/<full owner hash>/thread-index/locations/<thread-id>.json` without starting a repair. The account, indexed rollout and native SQLite store must agree before a join. A split store, a pending temporary or lock, a changed index, or a different retained reference appears as a mapping or planning blocker. `records` includes the available evidence on the frontend row and lists unresolved sessions in `unmapped_frontend_sessions`. [Thread storage](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/src/main/maker-host/codexThreadStorageCore.ts) · [Location writer](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/src/main/maker-host/codex-thread-locations.ts)

Scans, reference inventories and live-session guards use the record’s actual home. A guard-only frontend can protect a selected official home without adding its other homes to eligibility. Equal IDs in independent homes remain distinct. A known binding leaves unregistered paths outside the observed coverage.

The legacy-home isolation preparer freezes the exact spec, file inventory and a hash-bound `entry.py`. Its standard-user controller manages product settings, a fresh lifecycle confirmation, WM_CLOSE, normal restarts and observation after actions, while keeping T3 running. `execute --manifest-sha256 HASH --uac-authorized` requires independent authorization for elevation. The fixed supervisor imports the approved data, waits for ordinary-user acceptance, then prepares a new source-only cleanup plan. The default admission window is 2,400 seconds. The synchronous native writer settles under its own timeout and unknown-result contract. Each distinct closure and restart needs fresh authorization. Restore a temporarily changed tray-exit setting through the product UI.

On Windows, hold exclusion for the actual program and package, shared read leases on source files, source database transactions and separate `BEGIN IMMEDIATE` locks for the two target databases. Compare the complete closure after acquisition and every unselected row at commit. Atomic product-setting replacement needs a parent namespace lease, verified writer exclusion and a manager lock. Copy selected records, preserve other T3 history and subsequent increments. Give the independent credential file its original permissions before writing. Its initial refresh token is shared logically with the source. Never emit its content. Probe each executable using the actual homes against loopback and synthetic credentials in a temporary home. Verify that it waits on `auth.lock`, commits after release and retains newer credentials written while waiting. Freeze the verified hashes, recheck live processes and acquire source and target authentication locks before leasing the credentials or replacing the link.

Persist intent and hold the three journal/apply locks first. A missing empty native `auth.lock` can be created at the approved home and retained permanently. Preserve existing lock ACLs. Credential generation or permissions drift stops the import before copying history. Recovery retains refreshed credentials only after verifying identity and permissions. The elevated delayed loader holds read handles to the reviewed code, manifest and runtime, avoiding user-writable bytecode caches.

Publish complete same-directory temporary native files without overwriting names. The two WAL databases commit separately. Cross-database, credential, registry or location cutover interruptions retain completed batches and cumulative effects. `status/verify --manifest-sha256 HASH [--run RUN]` observes online and leaves the locks in place. Qualified recovery requires a new execution with the actual offline boundary: verify the prior writer exited, match journals, locks and physical scope, compare before/after evidence and prepare a new remaining operation. Preserve later target data. Reconcile another interruption through the remaining-operation chain. Keep ambiguous or diverged state blocked. Do not replay the original apply, clear unknown journals, change permanent lock ACLs or roll back a whole target database. Compare even originally empty attachment and live-message tables. A native ID count or an online sample cannot prove an unchanged dependency closure.

Releasing an exclusive Windows handle before `os.replace` opens a namespace race. Verify exclusion of all product writers separately. Recheck permissions and cold-start identity of ordinary credential files. Acceptance covers nonce continuation from the original task, long-history pagination, side chats, automation, new-task ownership and a second cold-start continuation. Preserve pool weights. A new task can legitimately select a second verified account. After product acceptance, freeze a new source-native plan and recheck the source under its leases/transactions. Release source retention only at handoff to the normal manager and retain the product fence through plan/apply/status/verify. Preserve same-ID target references by physical home. Unknown shared indexes or native outcomes stay unresolved. On timeout before acceptance, retain the source. After native dispatch, preserve evidence and query status/verify. Final normal startup and restored settings are part of completion. An isolated rehearsal or `completed_with_residuals` import alone cannot establish a live migration.

Claude subscription homes, per-provider legacy `codex-accounts` bindings, callback-selected directories and records with removed binding and missing dedicated home need explicit verifiable evidence.

References: `python-dev:src/local_agent_manager/cindy_codex_accounts.py` · `python-dev:tests/test_cindy_codex_accounts.py` · `python-dev:tools/prepare_cindy_legacy_execution.py` · `python-dev:src/local_agent_manager/cindy_isolation_entry.py` · `python-dev:src/local_agent_manager/cindy_isolation_controller.py` · `python-dev:src/local_agent_manager/cindy_isolation_windows.py` · `python-dev:src/local_agent_manager/cindy_auth_lock_probe.py` · [storage.rs](https://github.com/openai/codex/blob/rust-v0.170.0/codex-rs/login/src/auth/storage.rs) · `python-dev:src/local_agent_manager/cindy_isolation_resume.py` · `python-dev:src/local_agent_manager/discovery.py` · `python-dev:src/local_agent_manager/adapters/cindy.py` · `python-dev:src/local_agent_manager/session_catalog_factory.py`

<a id="其他已注册入口"></a>

### Other registered entry points

| Entry | Resolution and limits |
| --- | --- |
| Standalone Codex | Set `--codex-bin` and `--codex-home` independently. Fallback home is `CODEX_HOME` then `~/.codex`. PATH reflects the current process. |
| Standalone Claude | `--claude-config-dir`, `CLAUDE_CONFIG_DIR`, then `~/.claude`. File cleanup needs no running Claude binary. |
| Standalone Pi | Agent root: explicit flag, `PI_CODING_AGENT_DIR`, then `~/.pi/agent`. Session root: explicit flag, `PI_CODING_AGENT_SESSION_DIR`, project then global `sessionDir`, then `agentDir/sessions`. |
| Standalone agy | Independently verify `--antigravity-bin` and `--antigravity-root`. |
| Herdr | Explicit per-session `--herdr-bindings` supplies native stores, Codex executable, Pi home and related files. Default inventory stays rootless. agy has no full writer here. |
| Orca | Verified account/runtime homes and an optional explicit Codex executable. Structured Claude uses the actual launch account’s transcript. Pi and agy have separate coverage limits. |
| WorkBuddy and QwenWork | Each has its own integrated product/SDK adapter. |

Environment discovery has narrower coverage than record binding. T3 currently projects fixed Codex/Claude/Antigravity instance IDs and excludes custom instances and Pi. Paseo projects fixed provider commands without resolving home variables or `extends`. Cindy reports layout candidates. An unobserved item remains unknown.

Skill runtime binding is independent. `runtimeBinding.resolver=explicit` declares `binaryPath` and `homePath`. `t3-provider` reads the configured `instanceId` and presently qualifies Claude and Antigravity drivers. It validates `homePath/skillsSubdir` against the mount root. Record cleanup needs separate native ownership. Keep an agy Skill home distinct from its CLI session directory.

References: `python-dev:src/local_agent_manager/environment_config.py` · `python-dev:src/local_agent_manager/environment_inventory.py` · `python-dev:src/local_agent_manager/skills/clients/runtime_binding.py`

<a id="通用接入契约"></a>

## Adapter contract

<a id="会话适配的模块边界"></a>

### Session adapter boundaries

Choose the adapter according to the records and writers that actually participate in the operation. Orchestrators such as Cindy, Paseo, T3 Code, Orca and Herdr own frontend rows, panes or restore references. Bind each reference to the engine, physical store and native ID. Orca full cleanup, for example, confirms Codex native thread deletion before pruning the Orca UI and restore references. Integrated clients have different boundaries. WorkBuddy identifies local sessions by profile root and UUID. QwenWork CN follows `chats.id` through `sub_chats.session_id` to the SDK session. Their product adapters handle storage and verify residuals. Both kinds use the coordinator to freeze scope, lock stores, publish receipts and reconcile interrupted steps.

| Role | Required evidence | Limits |
| --- | --- | --- |
| Client discovery | Client, profile, database/state file, original backend, stable locator, current/history/restore references | A missing UI row alone does not prove an orphan. Display IDs can repeat across databases. |
| Engine catalog | Store-qualified identity, completeness, relations, files/indexes/manifest and blockers | Parentage and equal IDs require qualified semantics. |
| Runtime ownership | Actual writer, owner process root, process tree, host and runtime | Closing a window can leave a background writer. Resolve profile and native store separately. |
| Execution and verification | Registered mutation family, approved scope and fingerprint, drift checks, recovery and end-state verification | Inventory alone cannot authorize deletion or prove absence of all copies. |

Implement `list_sessions`/`snapshot_sessions`, `native_catalog_for`, `registered_capability` and `owner_process_root` as appropriate. Declare `inventory_engines` so residual native records remain visible after frontend removal. Profiles sharing a native root can consolidate reference evidence using `native_catalog_group`. Independent native sessions without client ownership stay outside project deletion. Clients are registered explicitly in code. The legacy Codex `Finding` interface is optional for other engines.

References: `python-dev:src/local_agent_manager/workbuddy_store.py` · `python-dev:src/local_agent_manager/office_store.py` · `python-dev:src/local_agent_manager/operation_coordinator.py`

<a id="现有组合与兼容基线"></a>

### Supported combinations and compatibility

Inventory and Skill deployment record observed versions. Record operations qualify the actual API, fields, references and store. Pi JSONL headers, Herdr wire protocol, WorkBuddy and QwenWork SQLite schemas, and Magpie caches/gateway files have independent checks. WorkBuddy 5.6.2 and QwenWork CN 1.2.5 identify inspected schema samples. Apply checks the original frozen files and executable. A changed binary may need a new plan.

Three paths have additional version conditions. Orca native deletion starts a Codex build whose migration and startup side effects have been examined and whose hash is frozen. Qualified Antigravity implicit recovery reads version-specific binary offsets/format descriptors, while ordinary CLI cleanup qualifies the on-disk layout. Paseo Desktop IndexedDB and QwenWork draft writers use a qualified Electron distribution or classic-level runtime on private copies.

| Frontend / engine | Writer and required scope |
| --- | --- |
| Cindy / Codex | Native `thread/delete`, exact current/history references and soft-deleted frontend rows. Preserve legitimate native parent chains. Recheck closure and scope per batch. |
| Cindy / Pi | Exact JSONL, references and soft-deleted rows, located per profile. `parentSession` is not a cascade. |
| Cindy / Claude | Session manifest, exact references and soft-deleted rows. Aggregate every client profile sharing the root. Exclude independent native sessions. |
| Native / Codex, Pi, Claude | Engine-specific writers. Missing frontend rows are normal for standalone records. Approve each physical root. |
| Standalone Antigravity CLI | Exact per-session database, summary, recovery mirrors, resume cache and artifacts. Windows handles and qualified formats required. Known frontend references and unknown relationships block. |
| Orca / Codex | Native catalog in proven homes with journal references. Static destructive capability stays off. Admission is per target under the exact Windows v3 operation. |
| Orca / Claude | Qualified Windows structured-session journal, restore tabs and exclusive transcript. Require a released lease, launch account and complete linear cursor chain. |
| Herdr / Codex, Claude, Pi | Current and restore references, opt-in live metadata. Rootless inventory is read-only. Explicit Windows bindings can qualify native, frontend and restore cleanup. |
| WorkBuddy | Recognized local terminal records, SQLite, exact artifacts and UI references. Requires full writer coverage and frozen evidence on Windows. |
| QwenWork CN | Main/sub-chat databases, exclusively owned SDK files and qualified UI references. Batch deletion and cold verification. Cloud, shared SDK or unknown restore references block. |
| Paseo | Read current and legacy registration metadata. Windows Go can remove a qualified flat offline registration and its explicitly bound native history. An online plan reports the missing server-side file-identity check. [Windows scope](#full-paseo-cleanup-with-explicit-windows-bindings) |
| T3 Code | Read v1/v2 metadata and provider resume handles. Qualified offline bindings can complete both sides of a selected operation. Online dispatch requires the server to enforce the approved cascade. [T3 scope](#t3-code-local-database-and-full-cleanup) |
| Unrecognized backend | Inventory preserves the original name without inheriting a registered writer. |

Use fixed v1 fixtures for unstarted, started, unknown, partial and terminal states. Relocate all stores in tests, including child plan/state/receipt references. Reopen with a fresh coordinator, run status and verify, and assert that an apply cannot resend the deletion. The production reader retains original bytes and approval hashes. A successful new operation cannot settle a prior unknown result.

References: `python-dev:src/local_agent_manager/antigravity_cli_implicit.py` · [Operation reference](operation-cli.md#full-local-paseo-cleanup) · [Operation reference](operation-cli.md#office-local-sessions) · `python-dev:tests/fixtures/operation_v1.json` · `python-dev:tests/test_plan_compatibility.py`

<a id="类型化清单入口"></a>

### Typed inventory

`client_contracts.py` defines `ClientDescriptor`, `ClientAdapter`, `ReferenceSnapshot`, `ClientReference` and `RelationEvidence`. Select the client returned by `describe_client()`. A read-only client can expose its actual metadata and references without inheriting `FrontendAdapter` or inventing a database or Codex home. Legacy adapters expose equivalent metadata through the facade. Keep source and native catalog failures separate.

Check host/path namespace before constructing a local path or `StoreKey`. Opaque remote locators carry no local native identity and trigger no local catalog. Unproven roots stay `unverified`. Bind only an existing native record with the exact engine, store, ID and, for Pi, file path. A shared Claude catalog provides actual ownership independently of a candidate `claude-home`.

`capability_limit_for()` supplies a ceiling per adapter/profile. Schema, ownership and record-specific blockers can narrow it. Display-only relations or aggregated engine capabilities do not change existing approval payloads or hashes. Recheck the exact native store or metadata source before dispatching writers from scan/purge, manual, service or operation paths. A frontend mutation must check every affected engine against the actual backend. Selecting a read-only target returns `client_capability_limit` without affecting qualified independent profiles.

Selected adapters supply candidates. Guard adapters protect the matching store. `SessionCatalog.active_adapters` and `ManualDeletePlan.active_adapters` stay runtime-only. Plan/apply, fresh binding, terminals, legacy GUI, manual and direct service paths retain these guards. `build_session_catalog(..., guard_adapters=...)` never adds a guard-only home to the candidate catalog. A typed read-only client needs no fake `scan()` or native root.

`TargetedReferenceGuard` refreshes typed references for the selected Codex store and approved IDs/descendants. Sources include qualified snapshot references, descriptor stores and `SourceFailure.store`. A bare ID, remote locator or rootless reference supplies no fallback store. Durable current/history/restore references protect the native record. Only a fully evidenced deleted current/history reference can be released. A store-qualified failure narrows the affected store. A profile-wide coverage failure remains visible when `--record-id` filters the result. Pi and Claude use their own reference/manifest checks and the public capability ceiling. `verify=False` on a new adapter still permits read-only status/verify of old v1 operations. Recovery never repeats a mutation or rewrites the approved plan.

<a id="文件别名与运行观察"></a>

### File aliases and runtime observations

`probe_file_aliases()` returns `FileAliasSnapshot`/`FileAliasEvidence` for supplied local paths in explicit roots. It records time, lexical and resolved paths, raw readlink, device/file ID, link count, known names and errors. Check host/namespace first. UNC, foreign-OS, out-of-scope and broken locators stay opaque or incomplete. Only an in-scope leaf symlink may be followed. Directory links or changed identities cannot establish complete observation. This probe reads no content and does not search for copies. The ordinary and extended Windows drive spellings share a boundary only after verifying both directory identities.

`collect_client_file_aliases()` takes only existing selected Codex rollouts, Pi JSONLs and Claude manifest files. `records` returns `file_aliases` outside the target, snapshot ID and v1 approval hash. Equal file IDs relate observations while preserving distinct `StoreKey` values. Ordinary, extended and 8.3 spellings do not duplicate an entry. Matching link counts describe known hard-link names at observation time. `alias_coverage_complete` remains false for unobserved links or copies. Changing writer authorization would require a versioned plan.

`collect_shared_store_file_aliases()` describes matched `contexts.native_records` for Codex in `shared_store_file_aliases`. It probes `state_5.sqlite` and its `-wal`, `-shm`, `-journal` companions, plus `session_index.jsonl`, once per selected store. Preserve backend, kind, lexical path, `shared_native_store` and the database/wal/shm/rollback_journal/index roles. These shared files do not become record-exclusive artifacts or alter groups, counts, capabilities or approval hashes. A frontend-only, rootless or unmatched record does not trigger native probing.

Inspect the ordinary root and full parent chain first. `omit_initially_missing=True` omits a missing optional leaf only after a successful parent recheck. A dangling link, later disappearance, denied access, unusual file, directory link or identity change remains incomplete. Directory caches and visited sets use exact lexical strings, including on case-sensitive Windows directories. `sqlite_home_and_api_storage_coverage=not_probed`. No content, other files, configuration, external SQLite home or API mutation range is inferred.

`inspect_client_ownership()` and `--inspect-clients` use the descriptor’s owner root. `probe_complete` describes successful enumeration. `coverage_complete` is limited to registered Windows owners, Codex engines and qualifying process metadata. The collector checks the registered Codex/ChatGPT/Cindy executable families and Cindy process-tree/profile evidence. A relevant running process can disprove closure. Unknown owners, Pi/Claude, unsupported platforms and failures remain unknown. No command line is emitted. Herdr uses a cached metadata API observation for explicit inspection. Neither an empty process list nor an outside-snapshot runtime projection replaces writer-specific closure checks.

<a id="同-root-的-mutation-协调"></a>

### Coordination on the same physical root

`mutation_guard.py` reads trusted legacy/child journals in the existing `operations` directory. An unknown claim binds the frozen native/frontend IDs and exact file paths. Changing operation ID or plan path cannot displace it. Remap lexical relative paths from the original anchor to the proven physical root, retaining vanished names without resolving target files again. Unknown families, missing state or damaged journals block the affected root.

The permanent OS mutex `.mutation.lock` protects claim checks, durable checkpoints, writes, terminal publication, verify and receipt cleanup. Acquire multiple roots in a fixed order. An old `apply.lock` leaves its writer status unknown. Locks have no automatic removal or TTL. Verified unattempted blocks may be retried and verified residuals can receive a fresh plan. Manual, legacy GUI and service paths use the same gate. They do not acquire a new journal by virtue of the gate, so a new timeout there has limited recovery. Guarantees cover cooperating writers on the proven local roots. Supply a full frozen footprint, ownership, closure and final verification.

<a id="身份错误与能力"></a>

### Identity, errors and capabilities

Native identity includes engine, normalized store and full ID plus the exact file for Pi. Frontend identity includes client, database, frontend ID, engine, native target, reference kind and history boundary. `cindy:ID` is a compatible display name. Enumerate and revalidate every profile. Attribute failures to a store where possible, and block on an unlocatable catalog-builder failure. An unknown raw Cindy backend stays `unsupported:<original agent_kind>` and inventory-only. Keep classification (`healthy`), reference status (`unreferenced`), eligibility (`cleanup_eligible`) and reviewed deletion authorization separate. Resolve physical paths on the owning host. Preserve controller locators, WSL distribution, SSH host and shared provider identity.

<a id="远程执行与记录归属"></a>

### Remote execution and record ownership

A model API address identifies the request destination. Record ownership follows the process, account and filesystem that launched the engine. Use local adapters for locally launched Codex, Claude and Pi. The SSH worker uses the execution host’s authoritative checkout, locks, plans and receipts. Plans bind the SSH alias, physical store, product instance, native directories and approval digest. Windows writers require their qualified runtime on that host. Read [remote provider records](operation-cli.md#remote-provider-records) for disconnect recovery.

| Client and version | Placement and qualified scope |
| --- | --- |
| Cindy 0.1.146 | `remote_host_id` identifies an SSH alias. `agent_device_id` identifies an account device or `share:…`. Shadow workspaces derive from controller and task identity, plus share/member identity for guests. A single SSH binding supports Codex and Claude. Device/direct-share flows qualify Codex, Claude and Pi with exact native workdirs. Direct multi-task guests can remove a matched index pair. Same-account Pi also verifies account directory, task, source device and backup digest. Migration, forks, relay and ambiguous bindings need review. |
| T3 Code Nightly 0.1.13-nightly.20261125.5258 | Resolve `environment-id`, thread, provider instance and resume handle on the selected environment. Fold matching v1/v2 projections. T3 computes its own online cascade. Ratel blocks dispatch until the server can check the approved set. A bound Windows execution host can remove an exclusive native session or the bound frontend/native pair. Unresolved delegated, workflow, cross-thread or feedback references block full deletion. |
| Paseo 0.17.4 | `server-id` identifies the daemon. Per-agent persistence supplies its resume handle and `paseo.parent-server-id` identifies the parent server. The online request selects an agent by ID. Ratel blocks dispatch until removal can be conditioned on the approved registration file. Qualified Windows bindings allow independent native deletion or combined removal including listed desktop copies. |
| Orca 1.4.277 | Desktop or `orca serve` can host the server. The host owns projects, accounts, journal and structured sessions. The controller’s pairing public key identifies a `runtime:<environmentId>` view. SSH worktree Git/agents run remotely while the controller retains its view. A paired-controller copy can be cleaned independently. Dual-end plans require the execution receipt first. |
| Herdr 0.9.5 | Multiple SSH servers each own their terminal and layout. Close or inspect each owning host explicitly. A disconnected SSH client can leave the server running. Windows native cleanup needs `--herdr-bindings` for each selected pane. |

Cindy’s same-account Codex location index is removable only when its rollout and SQLite home match the native plan. Shared Codex uses the guest home. Claude uses a historical native-ID subscription binding. Pi uses the host profile’s ordinary or guest session directory. Guest indexes register host task and native locator independently. Forking can attach a new ID to a source task and retain the ancestor workdir. Relays and direct delegations have separate owners. Dual-end cleanup checks every direct binding and workdir, removes only the exact index pair and preserves unrelated grant fields. Single-end plans cover the selected computer only. Match physical database, full task ID, placement and row on the controller, and device/guest, store, shadow workdir and history on the execution host. A surviving child blocks parent deletion. Device-name caches identify candidates. Share memberships, availability settings and working files are outside task cleanup. The SSH launcher supplies the remote Codex executable and home. Compare turn start, finish and clear times: a completed task may retain its start time. Cindy’s `orca_remote_lead` identifies a delegated worker whose project, task and commands belong to the receiving computer.

Orca 1.4.277 opens `agent-session-domain.db` first. Claude plans require recognized domain v2 tables/triggers and a released local lease. Parallel legacy journals, retired or imported originals, managed attachments and queued connectors leave coverage gaps. `remote records` distinguishes the creation `provider_home`, verified `launched_home` and handle `leaf_uuids`. Locate `projects/<project-directory>/<native-id>.jsonl` under the launch account. When present verify acquired-account scope, generation and recipe. For native deletion, match the derived initial ID, full handle chain and terminal transcript cursor, and rule out other session/restore references. Forks create new handles. An ordinary resume can still read the entire transcript. Cursor checks establish ancestry and do not authorize partial transcript trimming. On the controller, qualify structured tabs, attributable offline layouts and matching execution journal copies. For segmented profile v3 documents, verify every row, complete digest and old revision. Divergent recoverable versions, unproven senders or ownerless journal records remain protected.

T3 peer delegation creates a separate thread at the receiver. `remote_children` identifies task, peer environment and thread at the initiator. `delegated_from` identifies the parent at the receiver. Each side approves its own records. `peer_link_origin_present` marks a link origin. Pairing MCP sessions and credentials remain with their environment. The selected environment resolves the provider instance, including built-in instances generated by driver ID.

Paseo Hub records the trigger/agent mapping in ordinary RPC. A legacy `owner.daemonId/executionId` appears under `hub_execution`. Cross-server parents appear under `parent_agent`. Native placement still needs provider, persistence handle and execution account. OpenCode can run a separate server. T3 uses `config.serverUrl` or starts it locally. Paseo checks `PASEO_OPENCODE_SERVER_URL` in provider/daemon environments, then healthy registered local services before starting one. Derived providers can inherit configuration. `opencode_configured_route` describes persisted routing, including explicit loopback. Server-side evidence is needed for historical storage. Only product-side deletion is qualified here.

References: [sessionIdentity.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/remote-agent/host/sessionIdentity.ts) · [runHost.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/remote-agent/host/runHost.ts) · [providerSharePeer.ts](https://github.com/makecindy/cindy/blob/v0.1.146/packages/device-link/src/providerSharePeer.ts) · [nativeHistoryBackup.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/remote-agent/controller/nativeHistoryBackup.ts) · [05_remote.md](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/docs/internals/05_remote.md) · [RemoteDelegation.ts](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/apps/server/src/peer/RemoteDelegation.ts) · [agent-storage.ts](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/packages/server/src/server/agent/agent-storage.ts) · [session.ts](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/packages/server/src/server/session.ts) · [ways-to-run.mdx](https://github.com/stablyai/orca/blob/v1.4.277/docs/site/content/docs/ways-to-run.mdx) · [execution-host.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/execution-host/execution-host.ts) · [runtime-environments.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/remote-runtime/host-catalog/runtime-environments.ts) · [Source and version](https://github.com/herdrdev/herdr/blob/v0.9.5/README.md) · [session.rs](https://github.com/herdrdev/herdr/blob/v0.9.5/src/app/api/session.rs) · [agent_resume.rs](https://github.com/herdrdev/herdr/blob/v0.9.5/src/agent_resume.rs) · [codex-thread-locations.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/maker-host/codex-thread-locations.ts) · [store.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/subscription-accounts/store.ts) · [index.ts](https://github.com/makecindy/cindy/blob/v0.1.146/packages/maker-core/src/agents/pi/index.ts) · [fork.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/maker-orchestration/fork.ts) · [Operation reference](operation-cli.md#single-end-cindy-cleanup) · [settings-store.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/device-link/settings-store.ts) · [journal-host-database.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/native-chat/agent-session-journal/database/journal-host-database.ts) · [journal-domain-schema-001.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/native-chat/agent-session-journal/database/journal-domain-schema-001.ts) · [claude-structured-launch-resolution.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/claude/structured/launch/claude-structured-launch-resolution.ts) · [agent-session-acquired-account.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/agent-session/lifecycle/accounts/agent-session-acquired-account.ts) · [claude-structured-session-id.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/claude/structured/lifecycle/claude-structured-session-id.ts) · [session-file-resolver-claude-probe.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/native-chat/transcript-discovery/session-file-resolver-claude-probe.ts) · [claude-structured-resume-point.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/claude/structured/turns/claude-structured-resume-point.ts) · [claude-conversation-fork-boundary.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/claude/transcripts/claude-conversation-fork-boundary.ts) · [Operation reference](operation-cli.md#structured-sessions-on-paired-orca-hosts) · [structured-agent-session-projection.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/agent-session/view/structured-agent-session-projection.ts) · [remote-layout-snapshot-recorder.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/remote-layout-snapshot/remote-layout-snapshot-recorder.ts) · [profile-state-document-parts.ts](https://github.com/stablyai/orca/blob/v1.4.277/src/main/persistence/profile-state/document-parts/profile-state-document-parts.ts) · [codex-remote-transport.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/maker-host/codex-remote-transport.ts) · [sessionActiveTurn.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/main/localDb/sessionActiveTurn.ts) · [orcaRemoteWorker.ts](https://github.com/makecindy/cindy/blob/v0.1.146/apps/desktop/src/shared/orcaRemoteWorker.ts) · [linkOrigin.ts](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/apps/server/src/mcp/linkOrigin.ts) · [ProviderInstanceRegistryHydration.ts](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/apps/server/src/provider/ProviderInstanceRegistryHydration.ts) · [hub.md](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/docs/hub.md) · [daemon-executions.ts](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/packages/server/src/server/hub/daemon-executions.ts) · [paseo-tools.ts](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/packages/server/src/server/agent/tools/paseo-tools.ts) · [OpenCodeRuntime.ts](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/packages/provider-opencode/src/server/OpenCodeRuntime.ts) · [provider-registry.ts](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/packages/server/src/server/agent/provider-registry.ts) · [service-selection.ts](https://github.com/getpaseo/paseo/blob/2b3559b107243306986176b80beb0e779f9fe53e/packages/server/src/server/agent/providers/opencode/v2/service-selection.ts)

<a id="关系语义"></a>

### Relationship semantics

| Evidence | Meaning for deletion |
| --- | --- |
| Codex spawn/source parent | Freeze the qualified store’s descendants according to the actual runtime’s `thread/delete` behavior and verify closure. |
| Pi `parentSession` | A branch source file. Each JSONL needs independent approval. |
| Claude session `subagents/` | Session-exclusive manifest members follow the approved manifest. Message `parentUuid` is not a session ID. |
| Frontend parent/pane/layout | Display or restore relationships. Require a verified lifecycle contract before expanding native scope. |

<a id="接入验收"></a>

### Adapter acceptance

Use temporary stores for each frontend/engine pair. Exercise multiple profiles, equal IDs across stores and engines, native-only sessions, current/history/restore sharing, incomplete sources, unrecognized backends and aliases, shared roots, independent sessions, concurrent drift, unknown outcomes without replay and process restart. Verify affected copies, relationship semantics, owner/writer checks, precise selection, schema drift and durable recovery. Retain inventory-only status until writer, runtime ownership and final verification are demonstrated.

<a id="workbuddy独立本地会话"></a>

## WorkBuddy independent local sessions

For the Windows Go writer, the launcher profile and the roaming legacy database are separate recovery sources. WorkBuddy 5.12.3 restored a missing selected row during a migration that reported missing history. Review the [current Windows binding and original-ID recovery](go-migration-roadmap.md#windows-本地应用存储) before using the historical schema descriptions below.

WorkBuddy has its own `ClientAdapter`, `workbuddy` client and engine. Its record identity is `(profile root, session UUID)`. The same UUID in two profiles identifies two targets. Discovery runs when the client is selected or `--workbuddy-root` is supplied. The default comes from `WORKBUDDY_CONFIG_DIR` or `~/.workbuddy`, and explicit roots replace it. Ratel deduplicates repeated roots by canonical physical location. They provide protection only in the WorkBuddy scope.

The supported `workbuddy.db` matches the complete WorkBuddy 5.6.2 table, column, index and trigger definitions in the packaged schema (`python-dev:src/local_agent_manager/workbuddy_schema_562.json`). An unknown schema, damaged or missing database, linked path, exhausted discovery budget or unexplained session origin produces a structured error. Inventory opens SQLite with URI `mode=ro` and queries only allowlisted IDs, working directories, owners, status and timestamps. A canonical file fingerprint of a temporary SQLite snapshot protects the shared database. Titles, prompts, configuration content and message cells stay out of plan evidence.

`delete_workbuddy_session` accepts qualified terminal records with `transport='local'` and a local or empty origin. Project and all-projects selection defaults to soft-deleted rows with `deleted_at > 0`. An exact `--record-id` can select a retained terminal session. ID prefixes do not match. All approved IDs in one physical root form one batch. The writer deletes exact `sessions` and optional `session_usage` rows and the following record-owned files or structured references.

- `projects/<cwd-slug>/<sid>.jsonl`, `<sid>.meta.json` and a verified empty `<sid>.quickask`.
- An adjacent `<sid>.file-rollback.ndjson` paired with its existing `<sid>.jsonl`, subject to the v1 checks below.
- `artifact-index/<sid>.json`, `file-tree-manifests/<sid>.json` and `media-index/<sid>.json`.
- `items[].id` in `<user_id>/sidebar-list-snapshot.json` and `pinned[].id` in current or historical `storage/user-<uid>[-<environment>]/[global/]conversations.json`.

The writer streams an exclusive transcript through a hash without parsing the conversation. Only scalar metadata such as IDs and status is projected from shared JSON. Duplicate keys, unknown structures and nested metadata block a rewrite. Other sessions, configuration, accounts, plugins, Skills, memory, workspace/session outputs, automation definitions and shared content-addressed blobs remain in place. Deleting an index does not establish deletion of any shared attachment it references.

In the installed 5.6.2 `resources/app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs`, `getFileBackupRecordPath` maps the transcript basename to `.file-rollback.ndjson`. `FileBackupRecordStore` appends `{v:1, requestId:string, commitSeq:integer}` metadata. The sidecar qualifies only beside its top-level UUID transcript, with exactly those keys on every line and successful bounded validation. The plan retains the format, count and file fingerprint and omits request IDs. An unknown version, duplicate or extra key, or missing transcript blocks removal. The full set of session-subdirectory and flat subagent copies is unproven. `agent-*` and parent session scopes remain read-only. Nonempty `media-index-workspace` or an unrecognized root `session-artifacts.json` blocks writes in that root. Related edge-sync SQLite session mappings, cloud or unknown transport/origin and automation dependencies block the affected target.

`remove_workbuddy_ui_reference` independently removes an exact local pin. The ID must have no session/usage row, session artifact, sidebar reference, sync association or automation dependency. Its pins must belong to one user's and environment's current `global/conversations.json` and its known migration sources. In 5.6.2 `app.asar`, `main/conversations.js` implements `PinnedConversationsStore.setTop` and `reorder` as local writes, and migrates previous environment/user sources into the global source. Ratel freezes and removes every matching reference it discovers, preserving the `groupKey` and order of other IDs. Cross-user or cross-environment pins block removal. This action performs no native SQL DELETE. Results separate `removed_ui_only_ids` and `deleted_session_ids`. Select a pin by its full ID and plan it separately from session deletion. A mixed selection returns `workbuddy_mixed_mutation_families`.

Other UI-only IDs and isolated file IDs remain `unverified`. All-projects inventory reports coverage gaps. An unrelated UI-only ID cannot broaden an exact local ID selection to a whole-root deletion. The operation reports `remote_delete=false` and sends no cloud requests or claim of cloud removal.

Execution requires an accurate `--clients-closed` assertion. On Windows, bounded CIM metadata checks WorkBuddy, known vendor/supervisor/CLI processes, runtimes identified by installation path or configuration arguments, their descendants and runtime registry PIDs. A command line that mentions WorkBuddy is insufficient to identify a shell as a writer. Missing fields, timeouts or uncertain ownership remain unknown. The registry endpoint is neither printed nor contacted.

Approval freezes the complete before and deterministic batch-after fingerprints of the shared DB/UI, exact rows, file membership, identities, hashes and expected counts. After obtaining the SQLite writer lock, the writer rechecks the whole database. Drift in selected or unselected content, links or new copies blocks the write. Shared paths participate in the mutation footprint. An unknown outcome blocks another SID writing the same database without adding any ID to the approved set or blocking an independent root. Only shared DB/JSON files receive temporary rollback copies. Transcripts have no backup.

A partial unlink or JSON/file failure after DB commit remains unknown. Recovery reads evidence without replaying deletion or blindly restoring a database. Only a proven complete before or after state releases the temporary copies. When a backup is missing, absent IDs alone cannot substitute for the frozen after fingerprint. A child that already completed trusted verification and cleared its rollback can check precise SID residuals. A later legitimate session deletion leaves that completion valid. [Operation CLI](operation-cli.md#workbuddy-local-sessions) · WorkBuddy regressions (`python-dev:tests/test_workbuddy.py`)

<a id="orca-与-herdr-的接入边界"></a>

## Orca and Herdr integration boundaries

<a id="orca已接入只读清单与保护"></a>

### Orca read-only inventory and protection

`ratel remote records --client orca` returns the role and version recorded in the instance lock under `runtime`. Both `desktop` and `orcad` can own a profile. Older locks without a role return null. Each session exposes its `execution_route`, `workspace_id`, provider and transport. The remote user pairs the entire Orca runtime. In Orca, environment providers configure the compute environment while structured agent providers launch agents and resume sessions. [Instance lock](https://github.com/stablyai/orca/blob/v1.4.277/src/main/orcad/instance-lock/orcad-instance-lock-record.ts) · [Environment provider](https://github.com/stablyai/orca/blob/v1.4.277/src/main/environment-providers/environment-provider-driver.ts) · [ACP launch registry](https://github.com/stablyai/orca/blob/v1.4.277/src/main/acp/launch/acp-launch-registry.ts)

Orca's `agentSession.delete` requires owner privileges. It handles the chat's entire `/clear` chain, writes a permanent deletion marker and retains the provider's native transcript. Orca protects groups, managing agents' Home sessions and sessions with active scheduling responsibilities. Controller-only cleanup verifies the selected controller copies. The completion scope of two-sided native cleanup follows the frozen files and their receipts. [Product deletion](https://github.com/stablyai/orca/blob/v1.4.277/src/main/native-chat/chat-deletion/orca-chat-delete.ts) · [Journal deletion markers](https://github.com/stablyai/orca/blob/v1.4.277/src/main/native-chat/agent-session-journal/journal-deleted-chats.ts)

`OrcaAdapter` is a typed metadata adapter exposed through the shared `ratel records --client orca` inventory. On v1.4.277 it prefers the domain database with SQLite `user_version=2` and reads `agent-session-journal.db` v4 only when the domain database and all its sidecars are absent. Both require record `schemaVersion=2`. One read transaction validates and queries metadata from `agent_session_records`, `agent_session_tabs` and `agent_session_store_meta`. [Record contract](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/agent-session/lifecycle/agent-session-record.ts)

The reader keeps the entire handle chain of each valid record. The last handle is current and earlier handles are history. A record remains valid independently of its tab. Missing `session_tabs_recorded` signals unknown coverage. A recorded empty tab set leaves record references intact and cannot establish process closure.

Orca fork and history records describe frontend recovery. Ratel checks the native Codex parent chain separately. Persistent Codex handles carry thread IDs. Claude handles carry session IDs and leaf UUIDs. Registered adapters such as ACP identify sessions with `transport`, `agent` and `nativeId`. Inventory preserves their namespace and omits opaque resume cursors. An OpenCode managed-profile ID or unmanaged marker describes account type. Finding a native file requires storage evidence from its executor. [Handle encoding](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/agent-session/lifecycle/provider-handles/agent-session-provider-handle-encoding.ts) · [Account locations](https://github.com/stablyai/orca/blob/v1.4.277/src/shared/agent-session/lifecycle/accounts/agent-session-account-home.ts) · [Tab recovery](https://github.com/stablyai/orca/blob/v1.4.277/src/main/runtime/agent-session/records/agent-session-record-rows.ts)

`--orca-root` selects an explicit profile. Automatic discovery checks the desktop default or `ORCA_USER_DATA_PATH` and the standalone orcad settings `ORCA_USER_DATA`, `$XDG_DATA_HOME/Orca` or `~/.orca`. Both can select the same directory. `orca serve` passes the selected userData to orcad. A known native home can identify its profile through the exact `codex-accounts/<id>/home` layout and marker. Account ownership also requires an ordinary marker containing the ID, canonical containment, ordinary home/sessions directories and a location outside the system home. A known profile must explicitly associate a runtime home with a local `accountHome`. The host must be `local` with an empty WSL distribution. Foreign-OS, relative and remote locators stay outside the local catalog. Unknown or failed references retain the opaque locator and source error without assuming a default home. [Daemon paths](https://github.com/stablyai/orca/blob/v1.4.277/src/main/orcad/host-runtime/orcad-app-paths.ts) · [Serve arguments](https://github.com/stablyai/orca/blob/v1.4.277/src/cli/runtime/serve/startup/serve-orcad-launch.ts) · [Account ownership](https://github.com/stablyai/orca/blob/v1.4.277/src/main/codex-accounts/managed-homes/host-codex-managed-home-ownership.ts)

Each proven Codex home is inventoried with its storage-qualified identity. Multiple profiles share catalog passes. Orca inventory leaves Codex Desktop's private SQLite/global-state outside its read scope. Equal IDs or hard links cannot merge independent stores. Observed file aliases establish known relationships only. A complete bridge graph is unavailable. The metadata inventory is read-only. A high-level Windows operation selecting a full Orca Claude session ID separately proves the actual account, files and session references. [Remote execution and record ownership](#remote-execution-and-record-ownership)

For known recovery sources without readers, discovery checks presence and reports incomplete coverage. These include the retired `agent-sessions/agent-sessions.json[.bak]`, root/profile `orca-data.json[.bak.1..5]`, `profile-state.db` and its `-wal/-shm/-journal`, and `agent-hooks/last-status.json`. An `agent-hooks` directory reports unimplemented namespace coverage. An existing `orca-runtime.json` reports unverified runtime coverage. Independent valid journal references remain visible. The reader skips recovery blobs, hook bodies, runtime auth/transport and `journal_rows` chat content. Record JSON may contain `launchArgs` and options. The reader validates their size and shape without projecting or executing them. Output omits argv, options, credentials and raw record JSON. Discovery never starts Orca, opens its socket, migrates data or invokes a bridge or sync helper.

A high-level operation can establish an empty protection-only profile without a journal under a stricter read-only rule. It validates the profile index, the v3 database for each profile and every registered JSON/SQLite recovery copy. Sessions, restore jobs, automation and hook namespaces must contain no session state. Only recognized ordinary terminal layouts qualify. Unknown domains, recovery files, bindings, schemas or changing reads remain blockers. Static inventory capabilities and runtime-verification errors still apply. Plan, apply and verify each repeat the check. An absent journal alone proves nothing about references. Client closure requires separate confirmation.

The reader checks that the database, its parent directories and known sidecars are ordinary objects. SQL uses `mode=ro`, `query_only` and a read transaction that includes references in the current WAL. Internal SQLite read locks may create or update WAL/SHM files. The reader leaves these files in place and avoids `immutable` mode, which could omit active WAL state.

Known protection profiles remain separate from candidate adapters. A native, Pi/Claude or individual Orca selection retains other known protection sources without making a guard-only home a candidate. Bounded metadata refreshes before writing. A store-specific error restricts its own target. New top-level plans that require these sources use v2 and freeze all known profile roots in hashed `guard_sources`. Fresh-process and same-process apply, as well as residual run rounds, retain the union of frozen, current and explicit sources. Historical v1 hashes and fields remain intact. Unstarted batches lacking required protection evidence need a new plan. Unknown batches use status and verify. [Operation protocol](operation-cli.md)

Discovery beyond default, environment and explicit paths or trusted markers is incomplete for custom, moved, development/E2E and unmarked account homes, unproven runtimes, WSL/remote stores and bridged copies. Missing leases or process names cannot establish writer closure. Observed runtime evidence is scoped. macOS/Linux and attribution on a running Orca product have not completed acceptance.

<a id="千问办公cn-本地会话清理"></a>

### QwenWork CN local session cleanup

Windows Go qualifies the SDK files, native chat database and Desk bindings separately. The 2.5.2 CN SDK reopened retained messages after deletion, and a rolled-back Desk transaction resumed under the same parent ID after the first two batches committed. See [Windows application stores](go-migration-roadmap.md#windows-本地应用存储) for current CLI scope. The earlier package and Python adapter evidence follows.

`OfficeAdapter` registers an independent `qwenwork` client and engine in the common records inventory. It validates the full set of tables, indexes, foreign keys and FTS trigger definitions. The reference package was the official QwenWorkCN 1.2.5 Windows distribution, statically unpacked on 2026-10-04 with SHA-256 `95a4a35cb4517fd145913233c171c211d00a84b4f2c84be7685db64fd6afc3c8`. Other versions, international editions and similarly named products require separate qualification. [QwenWork product guide](https://help.aliyun.com/zh/qwenwork/desktop-usage)

The Windows database is at `%APPDATA%/QwenWorkCN/data/agents.db`. Discovery lists stable, dev and canary profiles individually. Repeat `--qwenwork-root` for multiple profiles. The SDK root defaults to `~/.qwenworkcn`; `--qwenwork-sdk-root` selects an explicit root. Multiple profiles of the same product share this SDK root, so a session ID in one profile cannot establish exclusive SDK ownership.

The public record key is `(client, profile, chats.id)`. The SDK UUID comes from `sub_chats.session_id`. Read-only queries retain timestamps, projects, sub-chats, counts in the normalized messages table and counts for cloud mappings, task logs and reminders. They omit names, message parts, searchable text (`searchable_text`), legacy messages and credential configuration. `inventory_scope=database_metadata_and_known_sdk_paths` describes coverage of that scope. SDK discovery looks up bounded paths by UUID without reading bodies or conflating similarly named products. Unknown schemas, broken relationships, linked directories, read failures and exhausted budgets produce blockers. Other successfully read profiles and records remain visible.

Supported local conversations use the existing plan, apply, status and verify workflow. Selection by full ID can include a chat with no soft-delete flag. Project selection defaults to soft-deleted chats. A database transaction deletes the parent and child rows, related messages, FTS projections and exclusively owned nudges and updates the Qwen sidebarTaskLayout. Projects and other chats remain. The SDK batch includes primary transcripts, qualified subagents, session-memory, file-history, tool/image caches and session logs. Qwen also handles per-sub-chat shell/sandbox output and sensitive-vault entries, preserving the master key. File identities, complete membership and hashes must match the plan immediately before execution.

Chromium inspection covers both the profile's top-level store and `Partitions/main/Local Storage/leveldb`. Planning uses an explicitly installed, pinned Node/classic-level runtime on a private copy. After validating the physical files, logical projection and runtime code, the writer performs synchronous writes to the original store and verifies with a cold read. It removes per-chat drafts, pins, open sub-chats and recognized layout/recovery context, updating Chromium origin metadata. Unattributed `agent-input-history`, model preferences, preview settings and login data remain. Unknown formats and verification failures block the operation as a whole. [Office CLI and dependency installation](operation-cli.md#office-local-sessions)

The profile and SDK use independent physical-root batches. Both freeze and inspect previously unknown operations. The profile batch waits for verified SDK completion. Every mutation has a durable checkpoint. Partial failure remains unknown without automatic replay. Cold status and verify recover the roots from the original plan and inspect the selected records and the retained data projection of an uncertain operation. The desktop main process, helpers, SDK CLI/workers and descendants must have exited. A closed window alone cannot establish writer closure.

The plan also freezes SDK UUID references in other profiles of the same product. A shared UUID, unselected fork, cloud mapping, automation/import/ACP restore reference for the selected session, unknown schema or uncertain file ownership blocks the affected target. Cloud mappings confer no remote deletion authority. User documents, workspaces, outputs, login information, shared memory, voice history and global logs are outside single-record cleanup. Evidence covers the specified CN schema and real SQLite/LevelDB operations on temporary data. Tests on other distributions and real-client restart require separate evidence.

<a id="orca精确原生删除的限定组合"></a>

### Orca qualified native deletion

Native Codex deletion requires Windows, a local domain v2 or journal v4 database, record v2, a verified managed account home, an explicitly selected native record and its required descendants. When the saved launch account differs from the creating account, inventory lists both homes and Ratel retains history on both sides. Other uncovered restore references also block deletion. Structured Claude has separate transcript and cursor checks. The coordinator freezes and checks eligibility for each target of `ratel delete plan --client orca --record-id ID --engine codex`. A brand, directory name or marker alone cannot authorize a write. [Codex launch account selection](https://github.com/stablyai/orca/blob/v1.4.277/src/main/codex/structured/launch/codex-structured-launch-resolution.ts) · [Operations on a paired executor](operation-cli.md#structured-sessions-on-paired-orca-hosts)

Selecting an ordinary local structured-chat frontend session by full ID, optionally prefixed with `orca:`, with an explicit `--codex-bin` can produce a complete plan containing the native chain and `delete_orca_frontend`. On 2026-11-26 the verified stable release was v1.4.277 at `1c61fb73`. Builds matching the verified interface and storage layout qualify through evidence. Each approval binds the actual executable and data root. [Orca v1.4.277](https://github.com/stablyai/orca/releases/tag/v1.4.277)

The full operation deletes native sessions associated with current and historical handles first. It then cleans the shared journal, previous JSON records/tabs, root and profile `orca-data.json`, bak/export copies, the profile-state v3 database and recognized backups, and the selected session's legacy single-session journal. It updates UI groups, selections and pane references together. Settings, automations, unrelated sessions and remote namespaces remain. The replay-prevention ledger retains consumed identities and converts the selected successful result into an unknown tombstone without session content.

Approval freezes full file membership, identity, before/after hashes, profile ID, version and native dependencies. Each native child must have a verified durable receipt from the same operation before frontend dispatch. After native completion and before frontend start, a cold process can continue without restarting completed native batches. After a frontend write is interrupted, recovery can only verify all approved after states read-only. A frontend-only residual still requires locking the native home and checking unresolved operations and every residual, including rollouts and legacy indexes even when the database is empty.

The writer checks and freezes the hooks root, known production/development namespaces, status, authority, spool and temporary write copies. TUI data associated with the selected session, unknown recovery or schema and unproven ownership remain blockers. Runtime metadata and the daemon lock supply process identity clues. Their absence cannot establish closure. Frontend work requires Orca and relevant background processes to be closed. A failed probe blocks writes, and the writer repeats the check before each mutation.

For a new plan Ratel verifies `thread/delete` with the Windows Codex executable selected by Orca. It copies the binary into an exclusive temporary directory, checks its SHA-256 and verifies the Windows Authenticode signature and publisher OpenAI OpCo, LLC. In an isolated temporary Codex home it deletes synthetic parent/child sessions and checks an unselected session from the same project, shared attachment keys, feedback, read state, rollouts, indexes and auxiliary databases. Builds with a valid signature that pass the interface and storage checks can qualify. Approval freezes the binary digest and invocation policy. A changed executable requires a new plan.

The target database must exactly match the reviewed SQLite definitions and successful SQLx migrations produced by that binary in an empty home. The native runtime may create a missing auxiliary database. If the shared state database needs migration, let the product complete its upgrade before planning deletion. Backfill must have completed and both rollout migration tables must be empty. Shared databases, indexes and rollouts are checked by path, identity and link count.

The four additions in Codex 0.170.0 were checked against the Windows package's SQLx checksums. Migration 59 indexes attachment IDs and sessions for reverse lookup. Migration 60 adds review feedback with cascading session deletion. Migration 61 adds read state explicitly removed by native deletion. Migration 62 adds nullable `attached_thread_parent_id` and a partial index. Existing rows receive NULL. Native deletion follows spawn relationships. An unselected session linked only by the new parent field retains its reference to a deleted parent, so Ratel blocks that relationship before startup. [Codex migration SQL](https://github.com/openai/codex/tree/rust-v0.170.0/codex-rs/state/migrations)

The allowlist for `config.toml` covers bounded model, reasoning, approval, sandbox, authentication preference and update settings and project trust markers. Unknown keys, provider/profile/hooks/MCP tables and storage redirection block startup. Configuration and local credential files contribute only identity and hash. Isolated runs force ephemeral authentication. `environments.toml` and Windows system configuration/requirements must be absent. Because the program executes a separate binary copy, the original installation may retain its package manifest.

Synthetic startup establishes the expected bundled Skills and arg0 directories. An active arg0 bucket, unknown leaf, link or content drift blocks startup. Newer builds may create an empty `session_index.jsonl.lock` and append to that day's Windows diagnostic log under `.sandbox`. Postflight checks existing file identities and original bytes. The runtime rotates diagnostics by UTC date and retains at most 90 files. A probe with 88 old logs verified retention and left two slots for a run crossing midnight. Targets outside the verified conditions block before startup. [Windows logging](https://github.com/openai/codex/blob/rust-v0.170.0/codex-rs/windows-sandbox-rs/src/logging.rs)

Native startup expires logs across threads. Existing `logs_2.sqlite.logs` must therefore be empty. Unregistered `thread_history_1.sqlite`, `memories_v2_1.sqlite`, `agent_message_board_1.sqlite` and their WAL/SHM/journal files must be absent, as must the native index's fixed replacement path `session_index.jsonl.tmp`. Selected threads must have no `selected_for_phase2` flag in `memories_1.sqlite.stage1_outputs` to prevent an unauthorized global memory-consolidation job. Unrelated threads may carry the flag. Rollout names must contain a valid timestamp and the approved UUID. Bounded enumeration of sessions/archived_sessions must find no compressed `.jsonl.zst` copies. Execution repeats these checks. A previously used home still needs qualification for its actual state.

The dedicated runtime uses a complete allowlisted environment and new temporary cwd, without inherited storage overrides, authentication, Git configuration or credential helper. Fixed strict-config overrides disable startup synchronization for plugins/remote plugins, apps, hooks and Skill search dependency installation. An earlier default startup attempted GitHub `ls-remote`. Verification of the final sync-disabled policy goes beyond a loopback proxy refusal. The parent creates a Windows Job before native spawn and holds the sole Job handle, so a parent crash terminates the child tree. The isolated environment sets `CODEX_INTERNAL_APP_SERVER_REMOTE_CONTROL_DISABLED=1` and limits the service address to loopback. Version 0.170.0 still logs connection-loop startup and waits for enablement before an actual connection.

Closure checks use real Toolhelp PID, parent PID, image name and birth metadata. Known Orca main processes and target-related lease owners and their known descendants block execution. Probe errors remain visible. The checker does not collect global argv. Unrelated Codex/ChatGPT instances leave this target's protection scope unchanged. An explicit `--clients-closed` remains required. Cold read-only recovery requires the original machine and Windows login session and the proven absence of the original named Job. It checks frozen residuals without restarting the binary. [Operation protocol and unknown-operation exclusion](operation-cli.md)

The acceptance commands run against new synthetic temporary stores.

```powershell
$env:PYTHONPATH = 'src'
python -m tests.orca_binary_acceptance --binary 'C:\absolute\path\codex.exe'
python -m tests.orca_configured_acceptance --binary 'C:\absolute\path\codex.exe'
python -m tests.orca_fullflow_acceptance --binary 'C:\absolute\path\codex.exe'
python -m tests.orca_fullflow_acceptance --binary 'C:\absolute\path\codex.exe' --scenario cold-continue
# Inspect delayed background maintenance separately, without sending a delete request.
python -m tests.orca_configured_acceptance --binary 'C:\absolute\path\codex.exe' --maintenance-warm-seconds 65
```

Each historical `python-dev` runner starts a new Python worker with a fully isolated environment and exercises the public v3 plan, cold apply, status and verify paths. The output identifies the temporary results directory. Each run uses the Codex executable supplied by the caller. The configured acceptance also generates schema/Skills through a real startup, freezes synthetic configuration and intentionally invalid test credentials, verifies that pre-execution drift blocks, deletes the selected parent and child while checking out-of-scope sentinels, and runs apply/status/verify in three independent processes. The extended maintenance probe allows runtime-generated logs and verifies that another startup still blocks on the empty-log requirement, leaving the logs in place.

<a id="herdr已接入持久化只读引用"></a>

### Herdr persisted read-only references

`HerdrAdapter` is an independent typed metadata adapter available through `ratel records --client herdr`. It accepts the persisted `version:3` format at upstream commit `d6b40d4edd550ccea081f089605a64314f8c8b27` and validates the actual serde layout (`Pane`/`Split`) and required workspace/tab/pane fields. It visits all tabs and panes, including inactive ones. A normal pane with only a working directory creates no native reference. [Snapshot schema](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/persist/snapshot.rs) · [Agent sessions](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/agent_resume.rs)

Discovery uses explicit `--herdr-root` values or the release/dev default configuration directories. It prefers `XDG_CONFIG_HOME`. Windows next considers APPDATA/USERPROFILE, other systems HOME/.config, falling back to the system temp directory if unavailable. An explicit path is the config root without an appended product name. Relative, foreign-OS, UNC and remote locators cannot serve as local roots. `HERDR_CONFIG_PATH`, `HERDR_HOME` and `XDG_STATE_HOME` do not identify a session root. Only known sources under the root and `sessions/<name>` are enumerated. Discovery preserves exact session name spelling and neither connects to nor starts a server. [Config paths](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/config/io.rs) · [Session paths and names](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/session.rs)

`session.json` is a current source. In adjacent `session-snapshots` and `session-backups`, upstream `session-<39-digit u128 timestamp>-<pid>-<sequence>.json` files are restore sources containing the raw snapshot without a wrapper. An empty current file still allows independent recovery inventory. Each source/session/pane retains its own binding even when IDs match. Restore and historical layouts cannot create native parent edges. Invalid JSON or UTF-8, unknown versions, unrecognized recovery names and read failures produce precise `SourceFailure` entries. Other valid sources remain visible. The reader skips unpublished `.pending` files and does not parse manually named restore files. Enumeration is limited to 256 entries per directory and 4 MiB per snapshot. A limit reports incomplete coverage. The reader refuses symlink/reparse directories and metadata files. [Restore files](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/persist/writer.rs)

`agent_session` projects only source, agent, kind, value and source location. A Codex/Claude/Pi ID, Pi path or working directory cannot establish the native root. All such references remain `native_record=None`: the descriptor declares no native stores and performs no default native catalog lookup. An unrelated native record with an equal ID is unaffected by a rootless reference. For an unknown backend the reader retains the original text and a normalized read-only engine with writes and verify disabled. It skips terminal content in `session-history.json`. The JSON reader may encounter argv and private fields inside snapshots. They are never executed, output or used to manufacture a native ID. Independent restore semantics such as `agent_resume` and `launch_argv` report incomplete coverage when unsupported.

Ordinary inventory returns `live_metadata_not_probed` without contacting an endpoint. Explicit Herdr selection with `ratel records --inspect-clients` queries the `herdr.sock` metadata API of each known default or named session. Each connection carries one JSON-line request. The reader sends `ping`, then opens a separate connection for `session.snapshot` with `params={}`. It requires protocol 22 and a consistent version and checks public IDs, cross-references, layout and pane/tab counts. New releases with compatible interfaces and fields can be read directly. A product version change between responses stops that read. [Wire protocol](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/protocol/wire.rs) · [Session snapshot](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/app/api/session.rs)

Unix uses a local, same-user socket. Windows uses bounded overlapped named-pipe I/O, checks the marker and peer PID, cancels on timeout and settles the handle. The reader validates the path namespace before local I/O and checks the parent chain and endpoint/marker before and after the query. A change reports incomplete coverage and discards that live snapshot. In the exceptional case where cancellation cannot be confirmed, the reader reports incomplete coverage, suspends additional probes and retains at most one necessary OVERLAPPED allocation until a later probe confirms completion. It leaves no background reader thread or subprocess.

The pipe name follows pinned interprocess 2.4.2, concatenating `\\.\pipe\` with the socket locator verbatim and preserving slash spelling from known explicit or default paths. Equal canonical paths need not name the same pipe alias. The reader does not search arbitrary aliases. A `HERDR_SOCKET_PATH` override is unsupported and reported as a gap. Both requests at one endpoint share a 350 ms deadline. A profile has a total budget of 2 seconds and 8 MiB of responses. A pong is limited to 16 KiB and a snapshot to 2 MiB. Sessions beyond the budget stay unprobed. [IPC identity](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/ipc.rs) · [Windows namespace](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/platform/windows.rs)

A live source has an independent CURRENT/LIVE binding. Persisted current references retain unknown status and restore references remain restorable. A live public pane ID can be remapped, so the reader keeps persisted and live records separate even when pane IDs have equal numeric values. It counts a pane/agent reference to the same public identity once. Conflicting values remain visible and produce errors. `reference_values_match` compares only current and live reference values and counts in the same profile/session. It cannot establish pane correspondence, a common instance generation or atomic consistency. Loss of connectivity, version changes, gaps and disagreements leave persisted and restore references intact.

`client_ownership` uses the adapter cache from the same probe without a second round of requests. `probe_complete` describes metadata query completeness only. `coverage_complete` is always false, and scope is the profile/session. A valid Pong preserves `clients_closed=false` even if the snapshot fails. Without a valid response closure remains unknown, including when the socket is absent. `detached_daemon_observed` is either a strict Boolean from Pong or unknown. It reports the server's own detached-daemon status at startup. It cannot prove the current number of attached clients, stopped OS processes or native ownership. `attached_clients` remains null. [Upstream process detection](https://github.com/herdrdev/herdr/blob/d6b40d4edd550ccea081f089605a64314f8c8b27/src/api/server.rs#L61)

Inventory retains `runtime_writer_coverage_unknown`, or `live_metadata_not_probed` when unprobed. These limits have `blocks_delete=true` and `blocks_inventory=false`. `metadata_scope` distinguishes `persisted` from `persisted_and_live`. A complete read of supported metadata for the requested scope returns exit code `0` and `goal_status=complete`; deletion remains separately qualified. Read, schema/argv and transport failures or conflicts between live and persisted records still block inventory. The API sends no mutation commands. It does not start, attach to or restore a session or query `agent.get`, terminal contents or process command lines. Private JSON fields may be read during decoding but are never projected or executed. The server may log requests or process an existing title event, so the product's memory and filesystem can change during the probe.

Writes remain disabled on the unbound default adapter. Apply/status/verify with no authorized action keep their blocked outcome. Rootless Herdr stays outside Orca `guard_sources` and preserves historical v1 hashes and their read-only recovery contract.

<a id="herdrwindows-显式绑定的完整清理"></a>

### Herdr full cleanup with explicit Windows bindings

`--herdr-bindings` loads a `larj.herdr-bindings.v1` JSON document and associates a native root with each `(profile, session, engine)`. Codex and Claude use persistent IDs. Pi requires an absolute session JSONL path, the actual header ID, session root and agent directory. Equal IDs in different roots require selecting an exact pane or path. A bare ID cannot broadcast across roots. Each plan selects one profile. Separate Codex roots require separate plans.

A bound operation reuses the Codex, Pi and Claude deleters. Approval freezes the full native impact, selected panes and all current/recovery/tmp copies. History must match a structural snapshot of the same session using Herdr's Rust fingerprint. Removing an owned pane updates layout, stable numbering, selection and history fingerprints while preserving the fields and terminal content of unselected panes. Unrecognized copy names, history without a source, unowned resume/launch commands and unknown schema block deletion. Clearing a current view cannot establish removal of all restore copies.

Windows apply freezes and rechecks the bound Herdr executable, the API pipe's original spelling and existing restore files. It holds system handles throughout native and frontend batches and final verification. Process enumeration must find no active Herdr writer. The operation never stops the application. Exclusion applies to the frozen binary and namespace. Unknown binaries, custom sockets and Unix implementations need separate evidence. Each file is read, rewritten in place and flushed through the same handle. A multi-file change has no all-files atomicity guarantee. A write interrupted partway remains unknown and is never replayed. Read-only verification checks the complete after state. A completed native batch with an unstarted frontend can continue cold. The isolated test uses a real Codex binary and synthetic Herdr files. Reopening a real Herdr GUI/server requires separate end-to-end evidence.

The [multi-client implementation plan](cleanup-refactor-plan.md) describes subsequent stages, module responsibilities and acceptance conditions. Planned capabilities retain the support boundaries described here.

<a id="paseoagent-注册记录只读盘点"></a>

### Read-only inventory of the Paseo agent registry

Inventory uses the fields in the saved registration. For entity metadata, controls and `sessionMetrics`, Ratel checks the shape of the container and omits its contents. It reports the presence of additional fields. An exact agent ID remains usable for inventory and daemon operations. Offline cleanup stops at planning if it encounters a field it cannot interpret.

The `paseo` client has its own identity. A record ID belongs to a Paseo profile. The provider's native ID is a separate identifier. Ratel discovers the root when the operator selects this client or passes `--paseo-root`. The default is `PASEO_HOME` or `~/.paseo`. Inventory stays on the current host and works offline. It merges aliases that demonstrably identify the same physical profile and rejects linked or reparse-point roots and files before reading.

Paseo stores registration JSON without a separate version field. The reader covers `agents/*.json` and `agents/*/*.json`. New registrations live in project directories encoded from the working directory. The reader checks known fields and bounded metadata structures. A missing or damaged directory yields an incomplete observation. The reader skips unpublished `.tmp` files and reports deeper directories as uncovered. Limits are 4 MiB per file, 64 MiB in total plus at most one byte to detect overflow, and 20,000 directory entries. A change in file identity, size or modification time during a read, or a change to a scanned directory, makes the observation incomplete. Each file has its own observation window. Files may change after the reader finishes. [Paseo AgentStorage](https://github.com/getpaseo/paseo/blob/v0.17.4/packages/server/src/server/agent/agent-storage.ts)

The report includes the Paseo ID, provider, cwd, `workspaceId`, timestamps, saved status, `archivedAt`, `internal`, daemon owner ID, the designated parent-agent label, resume ID, and snapshot source and fingerprint. It keeps the `persistence` and `runtimeInfo` references separately. For verified providers such as Codex and Claude, a scalar `nativeHandle` is an ID. For Pi and omp it is an opaque session-file path. Ratel leaves this file unopened and the native root unresolved. It preserves unknown provider names in metadata and projects the engine as `unsupported:*`. For unknown or object-valued native handles it reports presence and unresolved status.

Inventory excludes titles, arbitrary labels, configuration, provider metadata, runtime extras and `lastError`, and leaves native transcripts unread. It reports `resumeOnStartup` as a boolean and `launchEnv` as a presence flag. Opaque session IDs such as JSON from an unknown provider also produce a presence flag, protecting their private contents. For duplicate agent IDs within a profile, Ratel keeps each snapshot and reference and reports the conflict. The upstream cache may otherwise collapse them to the latest value.

The default adapter without bindings disables full deletion and verification. `ratel records --inspect-clients` reports the scope of observed persistent metadata, with `clients_closed=null` and `coverage_complete=false`. A saved `closed` status describes the registration. Process shutdown requires separate evidence.

Inventory covers `persisted_agent_registry`. Schedules, project and workspace registries, native provider history, daemon memory, client caches and some subagent relationships lie outside that scope. The launch environment and provider configuration determine the native roots for Codex and Claude. A snapshot's ID and cwd alone cannot establish those roots. The Paseo deletion handler waits for the cache write barrier, closes the runtime, drains the queue and removes the registration snapshot. A failure can be logged while the handler continues to emit a deletion event. Removing the file directly also permits an in-memory writer to restore it. [Paseo deletion handler](https://github.com/getpaseo/paseo/blob/05b074764dd1be4b7b04c7ab403ebeb88393aee3/packages/server/src/server/session.ts#L3161)

Archiving invokes the provider lifecycle and can cascade to subagents. The daemon can survive desktop exit, and a supervisor can restart a worker. A writer needs explicit approval for the affected replicas, schedules and parent-child relationships, evidence that each relevant writer has stopped, and a durable journal with read-only recovery. Use independent verification after an archive operation or deletion event. The explicitly bound local configurations below supply that evidence for their stated scope. Ordinary inventory grants read access only.

<a id="paseo-daemon-删除"></a>

### Paseo daemon deletion

Ratel binds the profile, server ID, reported version, distribution fingerprints and physical registration file. Paseo 0.20.3 accepts `delete_agent_request` with an agent ID and request ID. Its handler drains pending writes, removes agent state and asks storage to unlink the paths indexed for the ID. The request cannot select the file generation approved by the user. New online deletion stays blocked. Historical verification checks the exact ID in the daemon and the on-disk registration. [Paseo request fields](https://github.com/getpaseo/paseo/blob/v0.20.3/packages/protocol/src/messages.ts#L1164-L1168) · [Removal by agent ID](https://github.com/getpaseo/paseo/blob/v0.20.3/packages/server/src/server/agent/agent-storage.ts#L445-L466)

With an isolated Windows profile and two synthetic detached, flat registrations, the offline writer removed the selected file and preserved the other file's digest. With the apply response discarded, status and verify found completion under the original ID. On startup, Paseo 0.20.3 listed the retained UUID, moved its registration under a project directory and created `paseo.db` and `schedules`. After shutdown the original status retained completion, while verify and repeat apply reported unknown with cumulative mutation facts. That profile no longer matched the approved offline layout. No provider session participated. [Project registration paths](https://github.com/getpaseo/paseo/blob/v0.20.3/packages/server/src/server/agent/agent-storage.ts#L610-L617) · [Daemon database](https://github.com/getpaseo/paseo/blob/v0.20.3/packages/server/src/server/bootstrap.ts#L622-L631)

<a id="paseowindows-显式绑定的完整清理"></a>

### Full Paseo cleanup with explicit Windows bindings

The Windows Go writer requires a qualified flat offline registration layout and explicit bindings. In a two-registration fixture bound to two Claude transcripts, a fresh file with the original ID, bytes and modification time invalidated the plan before native dispatch. Both transcripts and the unselected registration survived. With the original entity intact, the selected registration and transcript were removed and the retained pair stayed byte-for-byte identical. [Windows joint operations](go-migration-roadmap.md#离线联合删除的实施与验收)

Paseo 0.20.3 can move registrations into project directories on startup. Its schedules persist target agent IDs and run history, and its SQLite database stores timeline and queue state. The current offline writer blocks a profile with these restoration sources. Two clean daemon starts read the same synthetic schedule references. An empty schedule directory in another reopened profile also stopped a new plan. [Paseo server storage](https://github.com/getpaseo/paseo/tree/v0.20.3/packages/server/src/server)

#### Historical Python implementation

The following evidence describes the frozen `python-dev` adapters and the layouts exercised with them. It applies when reconciling those approvals.

`--paseo-bindings` binds one server profile, its `server-id`, the actual Codex, Pi or Claude roots of each observed agent, every relevant local desktop profile, and the runtime files. Select the Paseo ID. Descendants linked by the parent-agent label on the same server enter the plan together. An identically named parent on a different server has a separate scope. A cwd supplies no proof of store ownership. An unselected agent sharing the same native record, an unknown provider, conflicting resume handles or incomplete inventory blocks planning. Cleanup treats ordinary provider metadata as part of the owning record. Configuration contents confer no path ownership or permissions.

If `launchEnv` overrides the engine's storage environment variable, its value must match the explicit binding. `ratel delete plan` and `ratel delete run` with `--client paseo` can prepare the same binding from the provider environment, per-agent environment and native ID or path. Pi additionally checks the UUID and cwd in the file header. Unverified configuration produces a blocked plan. When desktop IndexedDB exists, automatic binding uses the complete dependencies specified by `LARJ_PASEO_ELECTRON_RUNTIME` and retains per-file hash verification. Custom providers and additional command arguments require explicit eligibility checks.

Native batches reuse the existing engine writers and reference guards from other clients. Once all approved native dependencies are absent, the frontend batch removes frozen flat and project registration JSON and copies whose names strictly match the upstream atomic-write format. A schedule exclusive to a selected agent is eligible for deletion. For other schedules, only `agentId`, `output` and `error` are cleared on finished runs that belong to the selected agent. Counts, statuses, times and other runs remain. A relevant running task, an exclusive schedule containing unselected historical runs, legacy `agent-timelines` or an unknown nested schema blocks execution.

Ratel freezes and removes completed `agent-requests` receipts, completed agent creation snapshots under `creations` and their SHA-256 claims. The registration must already cover native resume references in a creation snapshot. For a completed workspace creation, Ratel can remove the selected agent snapshot and agent claim, clear `agentId` and increment the revision while preserving the workspace description, creation fingerprint and workspace claim. This requires the known subset of description fields and empty scripts. Unknown nested project fields, script-run objects and inconsistent workspace IDs block cleanup. Pending receipts, incomplete or indeterminate creations and claims of unproved ownership also block. An existing receipt preserves evidence of an uncertain outcome. Regenerate the plan after updating the helper.

The bound desktop uses `paseo://app`. Cleanup covers exact `[serverId, kind, agentId]` agent and timeline rows in the v1 `paseo-replica-row-store` IndexedDB database, v5 canonical text drafts, and explicit agent, provider-subagent and plugin-agent references in v2 workspace layouts. IDs from other servers, other sessions, checkpoints, settings and other databases remain intact. Ratel first verifies LevelDB physical CRCs, WAL/SST, comparator and version metadata. It uses pinned Electron 44.2.0/Chromium 152 and ClassicLevel 3 on a private copy for the native transaction. The browser opens only that copy. The plan freezes the identities and hashes of the complete distribution and helper. Both native readback and all logical data in an independently opened cold copy must match the approved final state.

When Chromium externalizes a large JSON row as `application/vnd.blink-idb-value-wrapper`, Ratel supports the exact set of bound `.blob` files. The database name, rows store, `[serverId, kind, agentId]` and blob metadata must establish that every file belongs to a selected agent or timeline row. Its file set and sizes must exactly match the plan. The native transaction deletes the rows on a private copy. A physical audit must confirm that the external references and deletion logs have cleared before Ratel disposes of the owned payloads. Installation and cold verification cover both LevelDB and blob files. Ordinary Blob/File values, externalized data for unselected sessions, missing or orphaned files, shared blobs, unknown MIME types and unfinished reclamation logs block the operation. Format evidence, frozen references and independent native readback determine eligibility. [Chromium IndexedDB data path](https://chromium.googlesource.com/chromium/src/third_party/+/master/blink/renderer/modules/indexeddb/docs/idb_data_path.md)

Execution requires closed applications, an absent `paseo.pid` and complete process enumeration. On Windows, Ratel holds exclusive handles to the bound runtime files and the standard daemon startup PID lease throughout execution. The operator handles application shutdown and stale PID files. These checks cover the declared runtime files and standard launch path. Custom, remote and independent plugin writers require separate evidence. `desktop_profiles: []` declares a headless local server. Browser, mobile and remote caches can still contain copies. Workspace files, generated files, project registries and login credentials are outside session deletion.

Status and verification work after a cold restart. Execution can continue from the same plan when native cleanup has finished and the frontend batch is pending. A failure after frontend mutation starts leaves a durable `unknown` journal. Recovery checks the precise final state and never automatically resends the mutation. Before installing the cache, Ratel writes a complete durable copy of the approved final state with identity information. On interruption it retains `.larj-paseo-sealed-*` for manual recovery. Retain that evidence while the outcome is unknown. Automatic deletion excludes arbitrary Blob/File values, unqualified non-text attachments, legacy replica caches, autoIncrement object stores, unsafe numeric values and unknown schemas. Parser and protocol tests on macOS and Linux cover their own platforms. The writer described here is qualified on Windows.

A full-profile cleanup also supports PNG and JPEG copies and previews with known generated names in `desktop-attachments`. Select all agents in that profile and bind all local desktop profiles. The retained final replica and local storage values must have no references to these filenames or attachment IDs. Ratel freezes the file set, content hashes, format markers and preview lengths, rechecks them before execution, disposes of files individually and verifies their absence after a cold read. Matching content from an unselected server, creation-dialog draft or opaque retained value protects the file. A partial profile selection, other naming schemes, subdirectories, links and newly appeared files block the operation. This scope covers desktop-generated managed copies. External originals, workspace files and the project registry remain in place. [Binding format and dependencies](operation-cli.md#full-local-paseo-cleanup)

<a id="t3-code本机数据库与完整清理"></a>

### T3 Code local database and full cleanup

The initial reference is `0.1.8-nightly.20261107.4301` at commit `4cb6945dc60ed03f567dc5daafd083e52308e82b`. [T3 Code source](https://github.com/pingdotgg/t3code/tree/4cb6945dc60ed03f567dc5daafd083e52308e82b)

Ratel discovers this store when the operator selects `--client t3code` or supplies `--t3code-root`. The default is `T3CODE_HOME` or `~/.t3`. It reads `userdata/statev2.sqlite` and checks the DDL of every table, index and trigger. It supports v1/v2 metadata projection and database cleanup for the original structure and `0.1.10-nightly.20261112.4580`, `0.1.10-nightly.20261113.4616`, `0.1.11-nightly.20261119.4928`, `0.1.13-nightly.20261125.5245` and `0.1.13-nightly.20261125.5258`.

Migrations 100–118 in build 5245 added thread-level counts, fork run membership, feedback and workflows. The transaction removes both count levels for a selected thread in order. It checks whether another thread reads those runs and whether any workflow step, result or feedback can still refer to the selected record. Such cross-scope records cause the full plan to report a conflict and protect the native session. Migration 119 in build 5258 added workflow subject fields and two indexes. A workflow subject still pointing to the selected record also blocks cleanup. [Upstream migrations](https://github.com/pingdotgg/t3code/tree/1c3f0ee88fc75440e173704cf45eae4d15f2cf95/apps/server/src/persistence/Migrations) · [Workflow subject migration](https://github.com/pingdotgg/t3code/blob/bf961f8121c6336915ecf7b3f97ce6e68ab38fd7/apps/server/src/persistence/Migrations/119_WorkflowRunSubject.ts)

Migrations 088–099 in build 4928 changed session query indexes and inline output flags on turn entries. Cleanup processes entries by thread ID and preserves device pairings, login sessions and project issue tracker bindings. Migrations 081–083 in the distributed `server.asar` added search fields and indexes. Migrations 084–087 added turn-entry counts, related triggers and project title flags. Deletion checks and clears entry counts per session. Ratel validates each complete structure separately. Mixed migrations or unknown tables, columns, indexes or triggers return a blocked result. SQLite read-only transactions retain WAL visibility. Database and sidecar files must be regular single-link files with no reparse points. Reads allow up to 512 MiB per file and 20,000 metadata rows per query, with a time limit.

The Go build links SQLite through `modernc.org/sqlite`. Qualify the actual schema and FTS5 capabilities used by the selected T3 layout.

The report includes profile, thread and project IDs, cwd, provider, timestamps, archive and deletion flags, message count and native resume ID. Message bodies, titles, tokens and complete event payloads stay unread. The same ID in different profiles identifies independent records. A T3 thread ID and a provider native ID require an explicit mapping. Unknown schemas, orphaned projections, invalid IDs and incomplete scans return an error. Ordinary inventory covers `database_metadata`. It supplies no proof that writers have stopped and grants no native deletion or full verification capability.

The online `--t3code-only` path reports the observed cascade and blocks new dispatch. Nightly 6042 adds `onlyIfUnused` for runs and messages on the target. Its server still computes nested delete commands from the current projection, without a precondition for the complete approved set. [T3 request fields](https://github.com/pingdotgg/t3code/blob/v0.1.16-nightly.20261211.6042/packages/contracts/src/orchestrationV2.ts#L3770-L3777) · [Server cascade](https://github.com/pingdotgg/t3code/blob/v0.1.16-nightly.20261211.6042/apps/server/src/orchestration-v2/Orchestrator.ts#L17697-L17724)

In an isolated Windows Nightly 6042 profile, T3 created a project and an idle thread. Ratel's database-reset plan selected every thread in that database. After discarding the apply response, the original ID returned complete from status and verify. The reopened T3 CLI returned empty thread lists for both original project paths. [Database-reset scope](operation-cli.md#rebuilding-the-t3-session-database)

For selective cleanup, Codex CLI 0.175.0 created two sessions in one temporary home and Nightly 6042 imported both into the same project. Ratel verified the selected rollout's working directory against the index, which used the Windows extended drive-path spelling. A fresh plan bound both IDs and the provider executable, then selected one thread. With the apply reply discarded, the original ID verified both batches complete. After reopening, `t3 thread list` returned only the retained thread. Its native rollout kept the same SHA-256 digest. The selected rollout was absent. Reopening changed the frozen database image. Subsequent status, verify and repeat apply returned native complete and frontend unknown. The frontend batch retained its original ID, mutation flags and `previously_completed` from the matched commit markers and child result. An independently compacted child receipt preserved the same history. The retained rollout also survived repeat apply. [Joint scope](operation-cli.md#full-local-t3-code-cleanup)

For every observed thread in the profile, `--t3code-bindings` explicitly binds the Codex home, Claude config directory, Pi session and agent roots, or a verified T3 Antigravity ACP instance. It also binds `environment-id`, every relevant local desktop profile and the actual runtime files. Full deletion currently supports v2 and requires `strong` native references. Ratel also checks `nativeThreadRef` in historical events and other per-thread payloads. v1 restore records, multi-engine history from provider switching, weak references, missing native ownership, peer environments and native IDs shared with an unselected thread block execution. The plan lists descendants of the selected thread and its actual native dependencies. The cwd and similar-looking IDs provide no proof of ownership.

Upstream `thread.deleted` records a soft deletion event. Proving that local history has gone requires additional observations. Ratel first runs the existing Codex, Claude or Pi writer with cross-client protections, or removes the exact session files for the bound ACP instance. It then transactionally deletes the corresponding command receipts, effects, events, runtime rows and projection rows. FTS triggers remove search data. A simulated copy supplies before and after logical digests. The original transaction commits only after checking schema, integrity, foreign keys, row counts and the approved digest, followed by a cold read. JSON restore references in unselected data, handoffs or subagents crossing the selection, a shared provider session, a scheduled task, a pending effect or another restore database block deletion. Unselected threads, projects, credentials and settings remain.

For terminal history, cleanup covers filenames that establish ownership, including legacy, base64url and SHA-256 names. Other threads' files and digests remain. A terminal file of unknown ownership or nonempty attachment, `browser-artifacts`, `backups` or `snapshots` directories currently block the operation. For an explicitly bound desktop, Ratel rewrites `t3code://app` Local Storage on a private copy using pinned ClassicLevel 3 and performs a cold read. Supported formats are composer v9, terminal v4, right-panel v14, diff-panel v2, closed-view v2 and ui-state v1. Matching uses the complete `environmentId:threadId`. Remote environments with the same ID and unselected records remain. Legacy renderer state, unknown versions, external attachments, browser restore snapshots and side-chat references in unselected layouts block execution. Shared thread context in `prompt-stash` is inspected and preserved.

On Windows, Ratel holds exclusive handles to all bound runtime files and one `BEGIN EXCLUSIVE` lock on the permanent `userdata/server-owner.sqlite` throughout execution. It checks process enumeration before and after, leaves the lock file in place and relies on the operator to stop applications. The boundary covers the standard start path and declared local runtime files. Custom writers, remote clients and unbound browsers require separate coverage. `desktop_profiles: []` declares headless operation. User workspaces, worktrees, browser page contents, diagnostic logs, login credentials and external backups are out of scope. The deletion guarantee applies to logical records. Physical media can retain recoverable data.

The same plan can resume after a cold restart when native cleanup is complete and the frontend batch is pending. A failure after frontend `mutation_started` remains `unknown`. Recovery can confirm completion only through a cold verification of the exact final state. It never automatically resends the mutation. Desktop replacement uses a durable final copy and a sealed directory. An interruption preserves recovery evidence. [Dependencies, bindings and full T3 Code commands](operation-cli.md#full-local-t3-code-cleanup)

### Antigravity

| Entry point | Observed default layout | Ownership evidence |
| --- | --- | --- |
| Standalone Antigravity CLI | `agy` and `~/.gemini/antigravity-cli/` | Identify the actual executable path, user and data root. |
| Paseo built-in Antigravity | Agent registration snapshots in the Paseo profile and the `agy` process launched by the daemon | Bind the Paseo agent ID and CLI conversation ID separately. Configuration can override the command and launch environment. |
| T3 Code Antigravity | Managed two-file ACP distribution or a custom `agy acp` | Verify the launch mode and actual profile independently. Check where the CLI stores data even when the launcher supplies `GEMINI_HOME`. |
| Antigravity App / IDE | Separate App or IDE and its profile | The CLI's `Other` tab can import a desktop conversation as a CLI copy. An import relationship on its own supplies no proof of a shared physical store. |

**CLI and Paseo.** Paseo's built-in provider launches the CLI with `agy acp --disable-telemetry` and resumes a session by its saved ACP session ID. The daemon can override the default with `agents.providers.antigravity.command` and provider environment settings. Verify the frontend registration, configured command, running process and native root independently. The same `agy` path can run under different hosts, users or profiles. [Paseo built-in configuration](https://paseo.sh/docs/supported-providers/antigravity) · [Paseo launch and resume implementation](https://github.com/getpaseo/paseo/blob/v0.17.4/plugins/antigravity-provider/server/provider.ts)

Google CLI 1.0.4 introduced SQLite sessions. Observed paths include `conversations/<id>.db`, SQLite sidecars, `brain/<id>/` and the profile-wide `conversation_summaries.db`. These names identify a candidate layout. A writer also needs the schema and a complete account of affected relationships. The documented `cache/last_conversations.json` maps a workspace to its recent session selection. Sessions, shared summaries, parent-child sessions, generated artifacts and the original workspace are separate resources. Session cleanup excludes `settings.json`, `keybindings.json`, shared configuration under `~/.gemini/config/`, authentication data and runtimes. [CLI changelog](https://github.com/google-antigravity/antigravity-cli/blob/099f43f0b0b7a9ffe17b549d80aac1f1ff6e2bb5/CHANGELOG.md#104) · [CLI session selection and cache](https://antigravity.google/docs/cli/commands/resume) · [CLI and shared settings](https://antigravity.google/docs/settings?tab=cli)

**T3 Code ACP.** In managed mode, T3 reads `<T3 home>/tools/antigravity-acp/<platform>-<arch>/active.json` to select the ACP executable and `localharness_external` recorded in `.install-complete.json` under `versions/<releaseId>/`. Manual binary selection and PATH lookup are separate options. From `0.1.8-nightly.20261108.4353`, `binaryPath` can point to a CLI 1.5.0+ `agy` or `antigravity` executable, including `.exe`, `.cmd` and `.bat` on Windows. T3 adds `acp` to the arguments. This option works without an adjacent helper. Clearing the path restores the default managed selection. [T3 integration](https://github.com/pingdotgg/t3code/pull/32503)

T3 hashes the provider instance ID with SHA-256 to create an isolated `GEMINI_HOME` under `<stateDir>/providers/antigravity/<hash>/`. Distributed builds typically use `<T3 home>/userdata` for `stateDir`. The `antigravity-acp/` directory contains instance data. `acp_token.json` contains credentials and `settings.json` contains configuration. Extracted runtime files under `<stateDir>/antigravity-tmp/` are separate from sessions. Instances can expose global Skills through symbolic links or Windows junctions. Their targets still belong to shared settings. Instances in the same T3 environment share the downloaded runtime and retain separate managed ACP sign-ins. [T3 paths and environment](https://github.com/pingdotgg/t3code/blob/e455200077ce60806a01c8f28435b58860dcfc74/apps/server/src/provider/antigravityAuthSupport.ts#L171-L247) · [Instance credential paths](https://github.com/pingdotgg/t3code/blob/e455200077ce60806a01c8f28435b58860dcfc74/apps/server/src/provider/antigravityAuthSupport.ts#L374-L382) · [Managed installation](https://github.com/pingdotgg/t3code/blob/e455200077ce60806a01c8f28435b58860dcfc74/apps/server/src/provider/AntigravityInstallation.ts#L167-L174) · [Provider operations](https://github.com/pingdotgg/t3code/blob/e455200077ce60806a01c8f28435b58860dcfc74/docs/user/providers-antigravity.md)

T3 removes a disposable probe session after the process closes. It proves ownership with a UUIDv4 and a unique temporary cwd in `.meta`, then removes the corresponding `.db`, `.db-wal`, `.db-shm`, `.db-journal` and `.meta` under `antigravity-acp/conversations/<id>`, together with `brain/<id>`. This establishes upstream behavior for temporary sessions. Ordinary threads need independent evidence of the full impact, shared indexes, descendants and remote copies. [T3 temporary session cleanup](https://github.com/pingdotgg/t3code/blob/e455200077ce60806a01c8f28435b58860dcfc74/apps/server/src/provider/acp/AntigravitySessionFiles.ts#L5-L41) · [Google CLI ACP mode](https://antigravity.google/docs/ide/extensions/acp/)

**CLI in ACP mode.** In an isolated Windows test, the CLI created its shared summary database under `<USERPROFILE>/.gemini/antigravity-cli` even though T3 supplied an instance `GEMINI_HOME` and `AGY_ACP_FORCE_FILE_STORAGE=1`. Cleanup checks the actual data directory, native ID, storage format and launch binding. Native data may be shared with the standalone CLI. Older ACP instances require their own bindings. The build 4928 server also searches the instance's `antigravity-acp/conversations` for native records. Use the isolated instance binding when the configured executable is `agy.exe` and the native record exists there. Disposable profile tests exercise storage, cleanup and reopen behavior of the observed executable. The product version and a preset build digest do not grant eligibility. [Isolated instance binding](operation-cli.md#joint-t3paseo-and-antigravity-cli-cleanup) · Disposable profile acceptance tests (`python-dev:tests/test_t3code_runtime_acceptance.py`)

**Environment discovery.** `ratel environment inventory` reports only fixed layout paths and file status in `storage_artifacts`. T3 emits a `native_profile` for each observed isolated instance. To bind it to a particular running executable, obtain separate launch evidence. In a Paseo profile, `antigravity-provider.bak` receives `legacy_plugin_candidate` if its manifest matches the known plugin ID. Otherwise it remains `unclassified_artifact`. Neither classification establishes provenance, current use, history ownership or eligibility for deletion. A custom CLI configuration retains `engine=antigravity-acp`, marks the executable candidate `antigravity-cli`, and reports `launch_mode_hint=cli_acp` and `native_cleanup_status=unsupported_cli_acp`. Command names are hints. For example, `antigravity` may launch the IDE. An absolute path identifies the configured executable only. Its native root remains unknown.

**Record capabilities.** Paseo and T3 retain the `unsupported:antigravity` engine identity on Antigravity records. `provider_backend_family_hint` indicates the runtime family of the respective built-in integration. A verified Paseo plugin handle reports `native_cleanup_status=requires_paseo_binding`. Unknown handles remain `unsupported`. T3 reports `requires_t3code_binding`. Ordinary inventory grants no deletion capability. Paseo daemon deletion is blocked until the service can enforce the approved registration file identity. [Paseo daemon deletion](#paseo-daemon-deletion)

Full T3 cleanup also supports Windows managed ACP when its native format and actual launch binding verify. Both CLI and managed ACP accept compatible executable upgrades. Eligibility depends on format and binding evidence. It does not require a preset version or build digest. Additional indexes are supported while existing tables, constraints and resume relationships still satisfy the format contract. Ratel freezes provider settings and the default managed selection's `active.json`. An old binary remaining on disk supplies no evidence of the current selection. A switch to the CLI, a mismatched custom executable or selection drift since planning blocks the write. The old two-file adapter handles the managed ACP layout. Standalone CLI cleanup has a separate entry point and narrower writer eligibility, described below.

The instance path is the SHA-256 of the provider instance ID. Ownership requires current and historical strong references, trajectory and cascade IDs within the database, and exact UUID filenames. The cwd alone is insufficient. One approval and writer boundary cover native and T3 data cleanup. The operation deletes selected `.db` files, SQLite sidecars, `.meta` and `brain/<UUID>`. It preserves settings, credentials, Skills, runtime files, worktrees and unselected sessions. Unknown top-level files, backups, schemas, parent references or child trajectory relationships block cleanup. Ratel's offline writer performs the native operation. [Bindings and acceptance procedure](operation-cli.md#managed-antigravity-acp-bindings)

The standalone `ratel records` and `ratel delete` commands with `--client antigravity` support local Windows cleanup after validating actual DDL and storage format. `antigravity_cli_cleanup` and `antigravity_cli_restore` freeze and clean the exact session files, shared summaries, protobuf/JSON restore mirrors, workspace resume cache and session artifacts. `antigravity_cli_operations` uses the shared coordinator's OperationStore, root mutation gate and status/verify operations. The plan excludes message bodies. A logical digest verifies the unselected typed cells in shared databases.

`antigravity_cli_guards` treats known current, historical and restore references from T3 and Paseo as independent protections. Their full cleanup paths can select this native writer through `native_layout=cli`, after verifying the actual Windows CLI storage format and exact native home. Ratel decodes Paseo's `plugin:` JSON wrapper and `pluginProviderPersistence` restore object according to upstream implementation and checks their agreement. It excludes legacy custom ACP handles from inference. A combined plan allows references to disappear only through the frozen frontend transition. Unselected profiles, historical restore sources and shared consumers still block the operation. Recovery relies on the native parent-child closure, frontend launch lock, before-state of shared files and durable root ownership. A partially completed operation remains `unknown` and cannot be replayed. Unknown protobuf relationships or schemas, inconsistent mirrors and related frontend references block execution. [Combined cleanup bindings](operation-cli.md#joint-t3paseo-and-antigravity-cli-cleanup) · [Standalone native cleanup scope, recovery limits and commands](operation-cli.md#standalone-antigravity-cli-deletion)

Google CLI's official `/resume` interface supports deleting a selected session. Check the CLI version and the shortcut shown in the picker. Version 1.1.13 changed the shortcut to `F4`. Version 1.4.8 fixed deletion that missed running subagents, their history and workspace. Upstream history also shows version-dependent behavior for annotations, subagent metadata and recreation of empty databases. UI verification establishes the visible result in the tested version. Other local copies and remote data need their own evidence. ACP v1 `session/delete` requires the instance to advertise the capability in `initialize`. The contract governs `session/list` visibility and permits soft deletion. Automatic cleanup requires verified evidence of the native schema, writers and full impact. [Google session deletion](https://antigravity.google/docs/cli/commands/resume#deleting-a-conversation) · [CLI changelog](https://github.com/google-antigravity/antigravity-cli/blob/099f43f0b0b7a9ffe17b549d80aac1f1ff6e2bb5/CHANGELOG.md#148) · [ACP v1 deletion semantics](https://agentclientprotocol.com/protocol/v1/session-delete)

<a id="既有-codex-finding-adapter"></a>

## Existing Codex Finding adapter

The Codex compatibility adapter converts an external platform's deletion state to a conservative `Finding`. It has read-only access to frontend and Codex data. A separate implementation probes the version of private Codex Desktop host state before handling it.

<a id="最低要求"></a>

## Minimum requirements

An adapter must meet the following requirements for integration.

1. Identify the platform database and its actual `CODEX_HOME`. Different frontends can use separate homes. Verify the binding even when one frontend uses `~/.codex`.
2. Read the database with SQLite `mode=ro` or an equivalent read-only interface.
3. Read only fields needed to establish relationships. Leave message bodies unread.
4. Supply both the conversation ID and explicit evidence that the platform used Codex.
5. If a rollout exists, validate `session_meta.originator`. Block on conflicting evidence.
6. Return a Finding only if a Codex artifact still exists.
7. Return an observable error for a missing schema, a damaged database or a lock conflict.
8. Keep platform databases, files and Codex SQLite read-only.
9. Test positive and negative examples, schema evolution and special characters for every rule.
10. Set the compatibility fields `thread_delete_supported` and `cleanable` explicitly, with a specific blocking reason when applicable. The planner still checks current state and impact independently.

<a id="建议接口"></a>

## Suggested interface

```python
class ExampleAdapter(FrontendAdapter):
    name = "example"

    def scan(self) -> list[Finding]:
        ...
```

Provide at least the following constructor arguments.

- `database: Path`
- `codex_home: Path`
- Optional `codex_bin_hint: Path`

A Finding's `details` should include platform status, originator evidence and non-content fields needed for the decision. Keep messages, prompts, tool outputs and environment variables out of JSON.

Use the shared capability fields on each adapter.

```python
details = {
    "thread_delete_supported": True,
    "cleanable": True,
    "needs_quarantine": False,  # legacy compatibility: manual review needed
    "cleanup_blocked_reason": None,
}
```

These fields describe the current Finding. The planner uses them as evidence and determines executable deletion targets separately. Set `cleanable` to `False` and provide a reason for an active reference, conflicting evidence or an incomplete relationship.

The core determines the final risk and action. It aggregates observations by `(storage_id, full_thread_id)`, enumerates listing records and content files, and reads the full set of related tasks. Its actions cover whole-record deletion, exact relationship edge cleanup, exact frontend reference cleanup, legacy index or Desktop residue cleanup, and `keep`. For a shared database, a separate writer revalidates the adapter's schema, row locator and full fingerprint before writing. New plans no longer generate `repair_index_path` or `quarantine_artifacts`. The legacy `needs_quarantine` field requests manual identity review.

<a id="判定模板"></a>

## Decision sequence

Evaluate the following conditions in order.

1. Does the expected database or directory exist?
2. Is the schema compatible?
3. Does the platform row explicitly indicate deletion or invisibility?
4. Does the agent or backend explicitly identify Codex?
5. Is the conversation ID nonempty?
6. Is the Codex index entry or rollout present?
7. Does the rollout originator agree with the platform?
8. Is there conflicting evidence, such as another active session referencing the same conversation?
9. Emit a Finding only when the evidence supports it.

Multiple objects on the same platform can reference one Codex conversation. Query active references first. If a tombstone coexists with an active reference, protect the conversation from executable deletion.

Attach the affected `codex_home` to scan errors. This lets the plan confine failures to that StorageLocation. An error that genuinely cannot be attributed to any storage location blocks all actions at the plan level.

<a id="magpie-与前端原生记录的关系"></a>

## How Magpie, frontend and native records relate

These layers have independent session identifiers. Deletion does not automatically propagate across an account.

| Layer | Stored objects | Ownership evidence |
| --- | --- | --- |
| Codex / Claude / Pi | Native sessions and artifacts | Engine, actual data root and native ID. Pi also requires the exact transcript path. |
| Cindy | Chat rows, SDK relationships and native directories per provider and account | Cindy session ID and explicit native store binding. Identify the actual home of an independent account even when a previous default still exists. |
| Paseo | Daemon agent registry, native persistence handles, schedules and desktop restore copies | Agent ID, server/profile and mapped native handle. |
| T3 | Threads, provider threads, events, projections and desktop restore copies | Thread ID mapped to the provider's native reference and its actual executable, home and session root. |
| Magpie native listing | Summaries and parse caches generated from raw files | Original paths in `sessions.json` and file evidence from the native deletion plan. |
| Magpie gateway | Usage, routing, optional recorded content and hidden markers | `(agent, session)`. A different frontend ID needs a verifiable mapping such as `native_session`. |
| Magpie recycle bin | Independent copies that can restore the originals | Agent and ID in `session.json`, source path and containing profile. |

Magpie derives the gateway list from usage. If only `sessions.json` is deleted, the list regenerates. Removing a hidden marker also leaves history intact. Magpie's own gateway session deletion hides the listing and moves recordings while retaining usage statistics. Ratel's explicit combined cleanup removes the selected usage rows, so the corresponding statistics decrease.

The verified format comes from Magpie **v0.1.3828**. Other versions or plugin formats require independent verification. [Native list](https://github.com/yetone/magpie/blob/v0.1.3828/internal/sessions/sessions.go) · [Call cache](https://github.com/yetone/magpie/blob/v0.1.3828/internal/sessions/call_cache.go) · [Gateway recording](https://github.com/yetone/magpie/blob/v0.1.3828/internal/sessions/gateway.go) · [Gateway recycle bin](https://github.com/yetone/magpie/blob/v0.1.3828/internal/sessions/gateway_delete.go) · [Directory selection](https://github.com/yetone/magpie/blob/v0.1.3828/internal/appdir/appdir.go)

`magpie_discovery` accepts the actual launch environment or explicit config and cache roots. Provide Magpie's environment directly. Portable mode marked by `.portable` takes precedence over XDG. A layout with `data` but no marker requires explicit binding. The executable identifies the bound process and prevents it restarting. It provides no proof of the native home. `magpie_cleanup` matches each selected native action to a binding. Bindings must cover every native deletion target in the plan. A frontend ID alone, an account name, a cwd or a similar path is insufficient. Each profile is frozen separately. Completion covers only the included profiles.

Only configuration fingerprints enter the plan. Contents and credentials stay out. File links, damaged JSON/JSONL/GZip, an unknown cache version, an unproved path or gateway mapping, a shared route ID or an archive reference from the selected usage block cleanup. Hashes of entire shared files and directory member lists detect changes to scope after planning. Before writing, the Windows writer holds exclusive handles to the bound Magpie executables. Permanent locks per physical store coordinate Ratel operations. Recovery checks the exact approved final state and rediscovers copies inside that scope. An empty cache alone is insufficient. [Commands, cleanup scope and current limitations](operation-cli.md#magpie-companion-cleanup)

<a id="时间与年龄"></a>

## Time and age

Platform timestamps can use seconds, milliseconds or ISO 8601. Convert the documented source unit explicitly before an automatic deletion decision.

If a future version introduces `--min-age`, use these rules.

- Prefer the platform's deletion timestamp.
- When it is missing, file modification time provides insufficient evidence.
- Reject deletion if the system clock moves backward.
- Use age as an additional safeguard. Identity and reference evidence must independently qualify the record.

<a id="codex-二进制发现"></a>

## Codex executable discovery

A frontend may bundle a specific Codex version. An adapter can suggest `codex_bin_hint`. The core must then perform these checks.

- Verify that the executable is a regular file.
- Pass user inputs as separate arguments, never through shell string concatenation.
- Set the correct `CODEX_HOME`.
- Show the actual executable in the output.
- Stop cleanup if a trusted executable cannot be located. Direct file deletion is outside this fallback path.

<a id="测试矩阵"></a>

## Test matrix

Each adapter should cover at least the following cases.

| Case | Expected result |
| --- | --- |
| Deleted row with matching Codex evidence | Emit a Finding. |
| Active session | Omit it from deletion findings. |
| Agent other than Codex | Omit it from deletion findings. |
| Conflicting originator | Omit it from deletion findings. |
| Empty or null conversation ID | Omit it from deletion findings. |
| Index entry only | Apply capability flags. |
| Rollout only | Apply capability flags. |
| Same conversation has an active reference | Retain its Observation and block deletion. |
| Missing table, changed column, corrupt database or lock conflict | Return an explicit error. |
| SQL special characters in the conversation ID | Bind query parameters and preserve the table. |
| Same ID under different `CODEX_HOME` locations | Keep two distinct targets. The legacy `--thread-id` selector must reject ambiguity. |
| Duplicate rollout or conflicting paths | Offer `high`-risk whole-conversation deletion only if identity and exact scope can both be verified. Require explicit selection of each target. Otherwise block deletion. |
| Incompatible relationship table schema | Return an explicit error. The presence of related task conversations remains unresolved. |

Use synthetic fixtures. Keep real user databases and rollouts out of the repository.

<a id="提交说明"></a>

## Pull request notes

Describe these details in the pull request.

- Platform and verified version.
- Default database and Codex home discovery paths.
- Exact meaning of deletion and soft deletion on the platform.
- Queries that protect against deleting a still-referenced record.
- Support for the official `thread/delete` operation.
- Known schema variants.
- Complete test matrix.

If the platform can correct its own deletion lifecycle, report the defect upstream. Ratel can repair existing residue. The frontend remains responsible for managing the lifecycle of new records.
