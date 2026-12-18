# Operation CLI contract

Use `ratel describe --json` to confirm flags and `records` to establish the actual local or remote binding. For the current Windows joint plans start with the [frontend and engine matrix](go-migration-roadmap.md#离线联合删除的实施与验收). Only the selected plan's supported actions and exact authorization can start a write. The historical layouts below also explain retained approvals. An action may be discoverable while its writer remains blocked.

For record commands, give each single-value option one consistent value.
Conflicting values stop argument parsing before dispatch, including a
disagreement between `--plan-sha256` and `--authorized-plan-sha256` on
`delete apply`. Repeatable selectors such as `--record-id` retain every
value for the adapter's exact scope check.

## Remote provider records

Determine where the agent process runs. A local agent using a remote model still uses local `records` and `delete plan`. An agent on another machine has its own Ratel installation and physical stores. For SSH operations, use a trusted OpenSSH alias for the correct account. The non-interactive shell must find `ratel` on both ends. Supply absolute paths on the execution host, or use `--local` on that host throughout. [Record ownership](adapters.md#remote-execution-and-record-ownership)

<a id="remote-doctor"></a>

Run the read-only connection diagnostic after initial setup, upgrades or a change of store. Add `--pi-agent-dir` if Pi uses a separate agent directory. Compare an earlier inventory identity with `--owner <store_id>`.

```powershell
ratel remote doctor --ssh-host workstation --client t3code --root 'D:\T3Home'
```

The diagnostic checks the SSH shell marker, remote `--version`, worker request/response protocol and physical store identity in sequence. `checks.ssh`, `manager`, `protocol` and `store` report the results. After a successful handshake it reports the execution hostname. After a successful store lookup it also reports the actual root and `owner.store_id`. Success exits 0, failure exits 1 and later checks are marked `not_checked`. Upgrade the executor if it reports `worker_diagnostic_unsupported`. Only a separate remote plan produces an approval.

For `remote_manager_not_runnable`, check the executor account's non-interactive PATH. `store_identity_changed` includes the observed identity so you can check the machine, instance and data root.

Use the full frontend or native ID from inventory and its `owner.store_id`. Review `completion_scope`, physical stores and all effects, including native descendants and frontend references.

```powershell
$target = @('--ssh-host', 'workstation', '--client', 't3code', '--root', 'D:\T3Home')
$inventory = ratel remote records @target | ConvertFrom-Json
$inventory.records
$remotePlan = ratel remote plan @target --owner $inventory.owner.store_id --record-id '<full T3 thread ID>' | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $remotePlan.goal_status -ne 'ready') { throw 'Review the plan blockers before continuing.' }
$remotePlan | ConvertTo-Json -Depth 30
$operation = @('--owner', $remotePlan.owner.store_id, '--operation-id', $remotePlan.operation_id, '--approval', $remotePlan.approval)
ratel remote apply @target @operation --clients-closed
ratel remote verify @target @operation
```

| Selection | Plan and completion scope |
| --- | --- |
| `--client t3code` or `paseo` | Joint frontend and native cleanup. Automatic or explicit bindings must qualify on the execution host. `--bindings` names its file. Full Windows writer and closure requirements apply. |
| T3 or Paseo with `--frontend-only` | New online deletes are blocked. See [T3 cascade scope](#t3-frontend-only-cleanup) and [Paseo registration identity](#paseo-frontend-only-cleanup). |
| T3 or Paseo with `--provider-only` | Resolve one exclusive native Codex, Claude or Pi record from a full frontend ID. Review `owner`, `provider_owner` and `native_ids`. Close relevant Windows writers. The frontend and peer delegations remain available. |
| `--client native`, `claude` or `pi` | Select the executor's Codex home, Claude config root or Pi session root. Provide `--codex-bin` or repeat `--pi-agent-dir` as needed. The native target must match exactly within the chosen physical root. |
| `remote records --client cindy` or `orca` | Specify the Cindy database or Orca profile. Inventory shows the execution host and native locators. Verify device, shared, runtime and WSL handles in their own environment. |
| `remote plan --client orca` | Select the executor profile and full structured session ID. `orca_host_session` describes the local journal, frontend copies and native scope. Claude plans distinguish exclusive transcripts from protected handles. |

After a disconnect during apply, use the original `$target` and `$operation` with `ratel remote status @target @operation`, then `remote verify`. A missing execution receipt leaves the outcome `unknown`. Each host owns its own plans and receipts.

<a id="按-t3-thread-或-paseo-agent-只清原生历史"></a>

### Provider-only cleanup by T3 thread or Paseo agent

Choose the full ID in the environment holding the record. For a delegated T3 task, consult `remote_children[].environment_id` and `thread_id` on the receiving end. For Paseo, select the daemon by `server-id` and use its agent ID. The example runs on the machine holding both the registry and the provider store. Replace `--local` throughout with `--ssh-host <alias>` when coordinating remotely.

```powershell
$target = @('--local', '--client', 'paseo', '--root', 'D:\PaseoHome')
$inventory = ratel remote records @target | ConvertFrom-Json
$inventory.records | Select-Object record_id, provider, references, hub_execution, parent_agent
$plan = ratel remote plan @target --owner $inventory.owner.store_id --record-id '<full Paseo agent ID>' --provider-only | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $plan.goal_status -ne 'ready') { throw 'Review the native binding and executor plan.' }
$plan | Select-Object daemon_record_id, native_ids, provider_owner, completion_scope | ConvertTo-Json -Depth 6
$operation = @('--owner', $plan.owner.store_id, '--operation-id', $plan.operation_id, '--approval', $plan.approval)
ratel remote apply @target @operation --clients-closed
ratel remote status @target @operation
ratel remote verify @target @operation
```

The same procedure applies to `--client t3code --root <T3 home>`. Discovery checks the provider configuration and saved native handle. You can supply `--bindings <absolute file on executor>` when planning. Codex requires the bound binary or `--codex-bin`; Pi requires the exact file and header. Shared daemon references, extra native descendants or a changed binding block dispatch. After native-only deletion the frontend entry remains, but resuming its removed history may fail.

When the execution machine, physical root and full native ID are already known, plan directly with `--local --client native|claude|pi`. The frontend can be offline. OpenCode's `configured_server`, T3's `spawn_on_environment` and Paseo's `daemon_runtime_selection` describe launch configuration. A launch selection alone cannot establish native history ownership. [Ownership evidence](adapters.md#remote-execution-and-record-ownership)

### Windows Go offline Codex over SSH

Use a trusted OpenSSH alias. Run `remote doctor` and `remote records` on the same alias, client and absolute root. Review the host, account, physical store and selected IDs. Both installations must support `ratel.remote-offline-codex.v1`. Planning probes the worker before using this extension. A failed handshake stops this route. Keep each host's own checkout, plans and receipts.

```powershell
$target = @('--ssh-host','worker','--client','paseo','--root','D:\Paseo')
ratel remote doctor @target --json
$inventory = ratel remote records @target --json | ConvertFrom-Json
$json = ratel remote plan @target --owner $inventory.owner.store_id --record-id $agent --bindings 'D:\bindings.json' --codex-bin 'D:\tools\codex.exe' --json
if ($LASTEXITCODE) { throw 'Check the executor binding.' }
$remote = $json | ConvertFrom-Json
$op = @('--owner',$inventory.owner.store_id,'--operation-id',$remote.operation_id,'--approval',$remote.approval)
ratel remote apply @target @op --clients-closed --json
ratel remote status @target @op --json
ratel remote verify @target @op --json
```

For T3 use `t3code` and the full thread ID. Both clients require their own executor-side binding file. The worker uses the local joint writer, locks the frontend before native dispatch and verifies both original children. Review the native home, binary, actions and dependent batches before apply. A lost reply leaves the outcome unknown. Check status then verify on the same ID. Started operations use verification on retry. Keep the frontend if native completion remains uncertain.

For native Codex operations and provider-only operations on a frozen Python worker, the controller compares the new receipt with the original status, including the physical owner, plan digest and child batches. If a verification reply is lost or drops a completed batch, the controller returns `unknown` with the previously observed mutation flags and batches. The next query uses that operation ID and approval.

For paired Orca use `--client orca` with the executor profile, exact session ID and `--codex-bin`. The worker freezes its pairing key file and returns the public fingerprint and workspace. The controller needs one matching environment and a flat, qualified JSON tab projection. For Cindy SSH use `--client native`, the verified standard executor Codex home, native UUID, `--codex-bin` and `--cindy-task <controller task ID>`. The controller needs a dedicated profile with one qualified account database, a unique SDK handle and a matching SSH alias.

For either paired client, save the reviewed executor JSON before applying. Create the controller plan on the local installation with `delete plan --client orca --orca-root <profile> --record-id <session> --orca-remote-plan <json> --json` or `delete plan --client cindy --cindy-root <profile> --cindy-db <db> --record-id <task> --cindy-remote-plan <json> --json`. Use the two approvals separately.

```powershell
ratel remote apply @target @op --controller-plan $local.plan_path --clients-closed --json
ratel remote verify @target @op --json
if ($LASTEXITCODE) { throw 'Resolve the original executor operation.' }
ratel delete apply --operation-id $local.operation_id --authorized-plan-sha256 $local.plan_sha256 --clients-closed --json
ratel operation status --operation-id $local.operation_id --json
ratel operation verify --operation-id $local.operation_id --json
```

The controller contacts the worker independently during commit. Preserve the original plans on both hosts after any failure. Only the reviewed two-step approval route supports paired cleanup. The following historical examples describe other versions and scopes.

<a id="cindy-ssh-任务的两端批准"></a>

### Cindy SSH approvals on both hosts

Cindy's `remote_host_id` must match the SSH alias exactly. The standard launcher uses `$HOME/.xdt-server/v1/claude-home` for Claude and the adjacent `codex-home` for Codex. Check the actual executor configuration before selecting these paths.

```powershell
$target = @('--ssh-host', 'devbox', '--client', 'claude', '--root', '/home/dev/.xdt-server/v1/claude-home')
$owner = (ratel remote records @target | ConvertFrom-Json).owner.store_id
$planJson = ratel remote plan @target --owner $owner --record-id '<Claude native ID>'
$planJson | Set-Content -Encoding utf8NoBOM -LiteralPath ./provider-plan.json
$remotePlan = $planJson | ConvertFrom-Json
$operation = @('--owner', $owner, '--operation-id', $remotePlan.operation_id, '--approval', $remotePlan.approval)
$localPlan = ratel delete plan --client cindy --cindy-db 'D:\Cindy\cindy-user.db' --record-id '<Cindy task ID>' --cindy-remote-plan ./provider-plan.json --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $localPlan.goal_status -ne 'ready') { throw 'Review the controller plan and ownership.' }
$localPlan | ConvertTo-Json -Depth 30
ratel remote apply @target @operation --clients-closed
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
$controller = @('--operation-id', $localPlan.operation_id, '--plan', $localPlan.plan_path)
ratel delete apply @controller --plan-sha256 $localPlan.plan_sha256 --clients-closed --json
ratel operation verify @controller --json
```

The controller plan checks host, engine, ID and other bindings in its profile. Supply `--cindy-root` if Electron's profile differs from the database parent. Before changing frontend records the controller independently obtains the native success receipt and verifies absence. Active turns, migrated ownership, an unreachable executor or a reappearing record protect the task. For another environment's local T3 cache, use `plan-cache` with its environment ID, label and exact cache selection. [T3 desktop copies](#full-local-t3-code-cleanup)

<a id="cindy-同账号设备和共享-provider"></a>

### Same-account devices and shared Cindy providers

Run on the controller. Select one full Cindy task ID and the actual directories on both machines. Ratel takes the native locator from the controller database. For Pi, it matches the executor file path against the native header. The executor binds the task to its own store before returning an approval.

```powershell
$task = '<full Cindy task ID>'
$profile = '<controller Cindy userData>'
$db = '<controller task database>'
$target = @('--ssh-host', 'worker', '--client', 'pi', '--root', '<executor Pi session directory>', '--pi-agent-dir', '<executor Pi agent directory>')
$owner = (ratel remote records @target | ConvertFrom-Json).owner.store_id
$json = ratel remote plan @target --owner $owner --cindy-task $task --cindy-db $db --cindy-controller-profile $profile --cindy-host-profile '<executor Cindy userData>'
if ($LASTEXITCODE -ne 0) { throw 'Review the plan blockers before continuing.' }
$json | Set-Content -Encoding utf8NoBOM ./provider-plan.json
$remotePlan = $json | ConvertFrom-Json
$localPlan = ratel delete plan --client cindy --cindy-root $profile --cindy-db $db --record-id $task --cindy-remote-plan ./provider-plan.json --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $localPlan.goal_status -ne 'ready') { throw 'Review the controller plan and ownership.' }
$operation = @('--owner', $owner, '--operation-id', $remotePlan.operation_id, '--approval', $remotePlan.approval)
$controller = @('--operation-id', $localPlan.operation_id, '--plan', $localPlan.plan_path)
ratel remote apply @target @operation --controller-plan $localPlan.plan_path --clients-closed
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel delete apply @controller --plan-sha256 $localPlan.plan_sha256 --clients-closed --json
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel operation verify @controller --json
```

Proceed when both plans are `ready` and the affected clients and managed processes are closed. The first apply rechecks the controller task through `--controller-plan` before native dispatch. The controller apply then reads the remote receipt and verifies the targets are gone.

For Codex and Claude use `--client native` or `--client claude` with the actual home. Bind Codex's binary with `--codex-bin`. Same-account Codex requires one thread-location index owned by the controller task's account, with its rollout and SQLite home bound to the selected store. Remove that index after native completion. Claude uses its default or native-session-bound subscription home. Pi checks both the executor's Cindy agent directory and its session directory.

A published same-account Pi backup must belong to the account directory for the task database. See `remote_native.backup` on the controller plan.

A guest can share several tasks. Select one with `--cindy-task`. The executor associates native locators with unique shadow tasks using each native working directory. The controller independently rebuilds that mapping from share, device, task IDs and current SDK bindings. `cindy_hosted.guest_bindings` lists the relationships. `guest_index` lists the two entries selected for removal. Other tasks, membership, histories, attachments and working files survive verification.

The guest index arrays may grow or deduplicate independently. Never pair them by position. Missing working directories, duplicate assignments, forks, historical switches, moved devices, relayed tasks and active turns block the plan. If the native batch succeeded but the guest index did not finish, inspect the original `remote status` and `remote verify`. Apply can finish the index only when it matches the frozen before or after state.

<a id="cindy-单端清理"></a>

### Single-end Cindy cleanup

If controller A uses B's provider, you can approve cleanup on just one machine. Run Ratel there and close the affected local clients and processes. The peer can be offline. A single-end plan authorizes only its named local stores.

**Controller A.** Select the exact task database and full Cindy task ID. The operation removes the selected frontend row, messages and verified local dependencies. A published Pi checkpoint must match task, source device and digest. The native history on B survives.

```powershell
$a = ratel delete plan --client cindy --cindy-root '<controller A Cindy userData>' --cindy-db '<controller A task database>' --record-id '<full Cindy task ID>' --cindy-controller-only --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $a.goal_status -ne 'ready') { throw 'Review the plan blockers before continuing.' }
$a.actions
$operation = @('--operation-id', $a.operation_id, '--plan', $a.plan_path)
ratel delete apply @operation --plan-sha256 $a.plan_sha256 --clients-closed --json
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel operation verify @operation --json
```

**Executor B.** For Pi, supply the Cindy profile and the native session and agent directories. Select the full native ID returned by `remote records` or use `--cindy-task <full task ID>`. For Claude use `--client claude` and its config root. For Codex use `--client native`, its home and `--codex-bin`. Omit `--pi-agent-dir` for both.

```powershell
$target = @('--cindy-executor-only', '--client', 'pi', '--root', '<executor B Pi session directory>', '--pi-agent-dir', '<executor B Pi agent directory>')
$inv = ratel remote records @target | ConvertFrom-Json
$inv.records
$b = ratel remote plan @target --owner $inv.owner.store_id --cindy-host-profile '<executor B Cindy userData>' --record-id '<full native ID>' | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $b.goal_status -ne 'ready') { throw 'Review the native binding and executor plan.' }
$b | Select-Object completion_scope, record_id, native_locator, guest_index, thread_location_to_remove
$operation = @('--owner', $b.owner.store_id, '--operation-id', $b.operation_id, '--approval', $b.approval)
ratel remote apply @target @operation --clients-closed
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel remote verify @target @operation
```

B establishes the same-account or directly shared binding from local evidence. A cached controller ID or an explicit `--cindy-controller-device` must agree with the native shadow directory. Direct shares also require exact guest index mappings. Forks, relays, conflicting directories and other local references block the operation.

On B, `complete` covers the selected native records and listed task indexes. Membership, other tasks, attachments and working files remain. A still shows the task and messages, although resume may depend on the removed native history. After an interruption, the original operation can finish an unstarted index step after proving native completion.

<a id="orca-配对执行机的结构化会话"></a>

### Structured sessions on paired Orca hosts

**Controller A only.** B can be offline. Supply A's Orca profile and the exact paired environment, workspace and structured session IDs. Names can differ from IDs. On a machine that owns a journal, `ratel remote records --local --client orca --root '<profile>'` exposes `record_id`, `execution_host` and `workspace_id`.

```powershell
$plan = ratel delete plan --client orca --orca-root '<controller A Orca profile>' --record-id '<full Orca session ID>' --orca-controller-only '<paired environment ID>' '<workspace ID>' --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $plan.goal_status -ne 'ready') { throw 'Review the controller plan and ownership.' }
$op = @('--operation-id', $plan.operation_id, '--plan', $plan.plan_path)
ratel delete apply @op --plan-sha256 $plan.plan_sha256 --clients-closed --json
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel operation verify @op --json
```

The controller freezes the environment public key, workspace, session and local restore copies. A successful controller-only result covers those copies. B can project the session back after reconnection. To remove an authoritative session on B, plan there with `--client orca`. For both machines use the paired workflow.

Select the executor's actual Orca profile. The following Windows example uses a paired structured Claude session. Codex also needs `--codex-bin <executor binary>` and qualified native writes. [Codex write conditions](adapters.md#orca-qualified-native-deletion)

```powershell
$sid = '<full Orca session ID>'
$target = @('--ssh-host', 'worker', '--client', 'orca', '--root', '<executor Orca profile>')
$owner = (ratel remote records @target | ConvertFrom-Json).owner.store_id
$json = ratel remote plan @target --owner $owner --record-id $sid
if ($LASTEXITCODE -ne 0) { throw 'Review the native binding and executor plan.' }
$json | Set-Content -Encoding utf8NoBOM ./orca-owner.json
$remotePlan = $json | ConvertFrom-Json
$localPlan = ratel delete plan --client orca --orca-root '<controller Orca profile>' --record-id $sid --orca-remote-plan ./orca-owner.json --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $localPlan.goal_status -ne 'ready') { throw 'Review the controller plan and ownership.' }
$operation = @('--owner', $owner, '--operation-id', $remotePlan.operation_id, '--approval', $remotePlan.approval)
ratel remote apply @target @operation --controller-plan $localPlan.plan_path --clients-closed
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel remote verify @target @operation
if ($LASTEXITCODE -ne 0) { throw 'Review the plan blockers before continuing.' }
$controller = @('--operation-id', $localPlan.operation_id, '--plan', $localPlan.plan_path)
ratel delete apply @controller --plan-sha256 $localPlan.plan_sha256 --clients-closed --json
if ($LASTEXITCODE -ne 0) { throw 'Check status and verify using the original operation.' }
ratel operation verify @controller --json
```

Review `deleted_native_ids` and `preserved_native`. An exclusive Claude transcript must belong to the actual launch account, every recorded `leafUuid` must lie on one complete parent chain, and the last cursor must end at EOF. Shared files, forks, takeover history and uncertain accounts preserve the transcript. Only qualified Orca frontend records, journals and restore tabs can be removed in those cases.

When another Claude session points back through `forkedFrom.sessionId`, Orca needs the source journal to fork inherited entries again. The planner preserves that source. Selecting the branch may remove its journal and restore tab while retaining the source session and native transcript. [Orca fork source resolution](https://github.com/stablyai/orca/blob/v1.4.277/src/main/native-chat/agent-session-wire/acquisition/structured-agent-session-fork-source.ts)

The controller may have only a structured restore tab. A present journal must match workspace, provider, account, lease generation and ordered handles on the executor. Equal IDs on other hosts stay independent. A controller-only shared reference or an old journal that might still share the transcript blocks dispatch. Terminal titles, sleeping terminals and WSL paths cannot establish structured session ownership.

After a disconnect, `remote status` distinguishes completed and unstarted batches. An unstarted Orca batch may resume through the original `remote apply` after both hosts revalidate the frozen evidence. The controller contacts the executor again before writing. A started batch with unknown outcome preserves controller records.

## Joint CLI reservation recovery

This is a verification-only route for an interrupted T3/Paseo operation that
already has **all exact child completion receipts** but still owns a joint
Antigravity CLI reservation. It never runs an app-server or repeats deletion.
Ordinary status now includes unresolved reservation occupancy; child completion
alone does not report the whole operation complete.

For a different T3 interruption where completed native children precede an
unstarted Antigravity writer, use [partial T3 recovery](#partial-t3-recovery).

```text
operation verify --operation-id <original-id> --plan <original-plan.json> --recover-joint-reservations --authorized-plan-sha256 <original-parent-hash> --json --progress
```

Arrange an offline verification window before executing this opt-in route if
the frozen frontend/native clients are running. The command does not close any
app itself. It holds the root mutex, original frontend startup boundary and
runtime/file leases. Reservation plan, journal sequence and native-file checkpoint
must match. The original writer must be kernel-proven exited/absent; active or
reused PIDs, denied inspection, census descendants and a conflicting file handle
remain blockers. This qualified writer is synchronous file/SQLite code,
with no delegated mutation process or native Job. No other writer's lock can be
recovered by this flag, including native app-server and Orca Job journals.

The original frozen evidence and strict first after-state proof remain unchanged.
Reopened T3 sessions may have continued after the child receipts proved that exact
after-state. Only inside the explicitly held recovery scope, a fully verified
original frontend child permits current schema/integrity, target absence, frozen
unselected thread membership, preserved file hashes, qualified native current state and all
current restoration-reference guards to replace the old whole-database equality
test. The desktop decoder must find zero selected target pairs; its current
logical hash is recorded. Continued conversation content is not claimed byte-identical
to the old snapshot. Provider-selection settings must still match the frozen bytes
and mode. A byte-identical atomic rewrite is admitted with a newly frozen physical
identity and both proofs in the audit; changed settings are refused. Settings are
verified before admission and leased throughout recovery. Runtime evidence
is verified before the lifecycle hold; discovery and subsequent verification read
the exact admitted binaries through their original exclusive handles. Non-owning
frontend guard files likewise use their held handles, without releasing leases
for a pathname recheck. An unheld path receives no lease exemption, and changed
programs, settings or guard sources remain blockers.
A new unselected thread must acquire a positively discovered
protection binding; it cannot expand the frozen deletion authorization.

Native current-state proof is available only for the exact reservation and
completed children in this ticket, including later cold verification bound to
its retained audit. Ordinary plan, apply and remaining checks keep the original
strict after-state. The proof holds every current native source through Windows
handles, qualifies summary schema/integrity and FTS postings, checks all current
session databases and artifact ownership, and decodes the protobuf, metadata and
last-conversation mirrors. Selected IDs, parents, restoration references, missing
frozen unselected files and unknown formats remain blockers. New sessions and
artifacts become protection sources only. Summary and mirror evolution is
recorded separately from original completion hashes and object sets.

Diagnostic log/crash trees may evolve, with every member still plain and leased.
The diagnostic link itself is leased without following it and must name a current
ordinary file directly inside the trusted log namespace. The exact three-boolean
onboarding format may change. Other caches and opaque implicit files require
their original full preservation evidence. The T3 recovery ticket additionally
qualifies the exact producer's authenticated empty mainline implicit subset,
including its entire current namespace and restoration closure. Producer,
descriptor, identity, URI and field mismatches refuse qualification. See
[implicit recovery](antigravity-implicit-recovery.md) for the narrow format and
historical-byte boundary. An ID byte scan alone does not qualify a new source.
Each opt-in verification returns current logical hashes, object sets and change
classifications in `recovery_current`. The first recovery audit remains immutable.
The admitted T3 desktop decoder also runs before native inventory, so a native
refusal cannot conceal a later desktop restoration-source blocker.
Directory fences are shared within each held file set and revalidated on reuse.
For large current native namespaces, the verifier raises only its own process's
CRT descriptor capacity, with an 8192-descriptor bound and reserved headroom.
An oversized or unavailable handle budget refuses admission. No system setting
or runtime installation is changed, and no existing file lease is released to
make a discovery read succeed.

After all these checks, the protocol publishes a separate retained
`recovery-audit.json` audit, including the full original-lock SHA, parent/child hashes, old lock,
original journal hashes, writer exit proof and any post-terminal scope evidence.
It updates the reservation result through the ordinary journal API and retires
only its leased lock by Windows handle disposition. Failure leaves occupancy
intact. A crash after publication can repeat **verification** and finish that
same lock disposition, preserving the first audit. Qualified native before-images
are discarded only after full after-state verification; unqualified leftovers
remain. Permanent root mutex files are never removed. Keep the original executor
failure receipt and later recovery output separately.
State maintenance conservatively retains directories containing these recovery
audits; they are not eligible for ordinary receipt expiry or broad cleanup.

Long external controllers must not impose a short total wall-clock kill deadline
on a multi-stage mutator. Binding discovery groups a failed native root
once, with its affected thread IDs and catalog source metadata. Claude and
Cindy failures retain exception types, OS/SQLite error codes, source paths and
stack locations and controlled policy reasons without arbitrary exception text,
record bodies or frame locals. A failed
catalog remains a blocker for every dependent thread during that discovery.
Adapter RPC/lock deadlines remain in force. `--verify-timeout` is
not an operation-wide wall-clock budget for coordinator inventory.

## Commands

### Offline T3 project registration

For a compacted project-only store, use `delete plan --client t3code
--t3code-root <root> --t3code-bindings <manifest> --record-id <project-uuid>`.
The manifest uses `ratel.t3code-orphan-project.v1`, the actual `profile_root`
and `environment_id`, `runtime_binaries` for installed writers, and empty
`native_stores` and `desktop_profiles` arrays. An uninstalled client may have
an empty runtime list. The writer still checks running processes and the
server owner, leases the database family and verifies the retained rows.
Review the missing workspace path and exact project ID. The supported
projection has one matching metadata update, two accepted receipts and a
pruned create event. Any thread, launch queue or dependency in another
logical store invalidates this scope. Apply the reviewed operation with
`--authorized-plan-sha256` and `--clients-closed`, then check status and
verify by ID. No native or browser history is removed.


Plans containing retired `aionui` or `qoderwork` client identities are rejected
before storage guards, recovery or mutation, including native-scoped plans with
retired frontend references. Their old command-line selectors and path options
are no longer accepted. Supported clients require a fresh plan for their own scope.

The `native` client also supports exact stale local-environment registrations
through the independent `delete_native_project` family. See
[the supported schema and recovery contract](native-project-cleanup.md).

Use one client per operation. A plan/run selects exactly one scope mode:

```text
records --client <native|codex-native|cindy|pi|claude|orca|herdr|workbuddy|qwenwork|paseo|t3code> [--project <selector> ...]
delete plan --client <client> (--project <selector> ... | --all-projects | --record-id <id> ...)
delete plan --client cindy --cindy-automation-keep N
delete apply --operation-id <id> [--plan <plan.json>] [--clients-closed]
delete run --client <client> (--project <selector> ... | --all-projects | --record-id <id> ...)
delete run --client cindy --cindy-automation-keep N --clients-closed
operation status --operation-id <id> [--operation-home <path>] [--plan <plan.json>]
operation verify --operation-id <id> [--operation-home <path>] [--plan <plan.json>] [--verify-timeout <seconds>] [--progress]
```

Add `--progress` to `records`, `delete plan/apply/run`, or
`operation status/verify` when a live diagnostic stream is useful. The option
writes metadata-only JSONL events to stderr as inventory, planning, child-batch
execution, and verification phases start and report completion, failure, or a
recovery boundary. Events include the phase, status, elapsed seconds, and
bounded counts; they never include message bodies or alter the one-document
JSON result on stdout. It is opt-in and has no effect on the default output
contract. During execution, verified successful actions advance
`counts.completed_action_count` toward `counts.total_action_count`; failed,
partial, or unknown checks do not count as completed actions. These are phase
and action events, not a periodic heartbeat during a blocked call. Always use
the final operation result to determine whether the whole goal is complete.

`--engine` may further limit a client scope. A project selector is resolved by
the core using a normalized working directory, authoritative project ID, or a
unique project name. Same-name projects at different paths remain ambiguous;
records without project evidence are not absorbed by name.

When `delete plan` receives `--out PATH`, pass that exact file as `delete apply
--plan PATH` and as `operation status/verify --plan PATH`. The plan path is
optional only when the coordinator can resolve the operation's default state
location by operation ID. `operation_home` and `codex_home` are state-root
selectors for status/verify; they are not plan files and must not be substituted
for `--plan`.

`delete plan` creates one immutable top-level operation. Its child batches are
the write boundary: each child targets one physical store and one mutation
family. The core freezes the target/reference closure supported by the
selected adapters before mutation and uses targeted guards while applying.
Terminal verification is path-dependent; for healthy/native records the
measured contract is one planner catalog pass plus one terminal catalog pass.
The default planner performs one pass per store and the action loop does not
rebuild a complete catalog/plan/frontend. Anomaly adapters can require
source-specific reads, so this two-pass measurement is not a promise for every
classification. A successful `delete run` performs the same plan/apply
sequence without pausing for an interactive review. Within an unchanged
authorized scope, the Agent may proceed from plan to apply without asking for
a second confirmation.

The operation store owns the operation ID and plan hash binding. `apply` must
not infer a changed plan or resend an ambiguous native request. If a mutation
is `unknown`, stop and use `operation status` followed by `operation verify`;
never invoke `delete apply` again for that operation.

Before dispatch creates a child journal, cold status reports that child as
`pending` and the aggregate as `ready`; this describes journal admission, not
proof that the last apply's external blocker is resolved. A partially created
journal, an existing apply lock, or untrusted/started state remains `unknown`.
Verification never creates journals for unstarted children. A blocked-before-write
apply may therefore have pending children and a read-only residual verdict.

`records --client orca [--orca-root PATH ...]` reads the supported local journal
and proven native homes. Orca's static capabilities remain closed. The high-level
operation coordinator can qualify a native Codex target on Windows or a complete
structured Claude session ID with a verified executor and restore scope.
The corresponding requirements are in the [Codex write conditions](adapters.md#orca-qualified-native-deletion)
and [paired Claude workflow](#structured-sessions-on-paired-orca-hosts).

Plans that discover Orca protection profiles use `larj.operation-plan.v2`.
The required `guard_sources` list contains each canonical local profile root,
client, host and path namespace, and is included in the approval hash. These
locators are separate from mutation storages and never create a journal or lock
under an Orca profile. Apply, residual run rounds and verify restore frozen
profiles even when the caller omits or changes `--orca-root`. They also retain
current default/env and explicitly supplied protections; those guards do not
expand the selected catalog or approved targets. A required source that fails
to read cannot become an empty guard set. Store-qualified failures affect the
matching approved store; unscoped coverage failure of a required profile blocks
dispatch. Only bounded product metadata is refreshed, without another native
planner pass.

A guard-only Orca profile with no journal may qualify a narrower read-only
absence proof. It requires a valid profile index, every indexed profile's v3
database, all registered JSON/SQLite recovery copies, and empty session-bearing
state in profiles, legacy records and hook namespaces. Only the supported plain
terminal layout is accepted. Unknown domains, bindings, restore files, schema
changes, unreadable sources or changes between observations keep the original
blockers. The proof is rebuilt for each required-source check, including apply
and verify; it never grants Orca mutation capabilities or substitutes for
`--clients-closed`. Missing journals without that positive evidence stay blocked.

Qualified Orca Codex native deletion uses `larj.operation-plan.v3`. Its target safety
evidence freezes one managed account home, each complete native cascade, ordinary
rollout/SQLite/index identities and link counts, required sources, bounded
configuration hashes, opaque credential identities/hashes, approved startup
artifacts, and the executable digest for this approval. Runtime policy v3 checks the publisher,
exercises native deletion in a disposable home, and compares the measured schema and startup
artifacts to the selected home. A pending shared-store migration or an unselected attachment-only
child blocks the operation. See the [Orca write conditions](adapters.md#orca-qualified-native-deletion).
Unregistered optional databases, compressed rollouts, a pre-existing fixed index
replacement file, or nonempty native logs block startup. Apply rechecks current references
and target-scoped Windows process metadata and still requires a real
`--clients-closed` acknowledgement. Plan-time running observations may become
closed before apply. Only the exact approved action/home/IDs/paths receive an
internal execution ticket; direct/manual/GUI/legacy calls cannot mint it.

An exact local structured-chat selection may also include `delete_orca_frontend`.
Target evidence v3 binds the native cascade to the complete approved frontend
closure. Native children retain child-plan v2 startup handling; the frontend uses
child-plan v1 and depends on verified native child receipts. All associated native
homes participate in root admission, including a home whose records are already
absent. Frontend-only plans remain top-level v2. Cold continuation preserves the
original closure, timestamp and dependencies; a started ambiguous frontend is
never dispatched again. Read-only verification checks every approved JSON/SQLite
after-state and current recovery-source membership before issuing a terminal receipt.

The corresponding `larj.child-operation-plan.v2` records root-wide coordination
for app-server startup. Before any startup, the durable mutation marker includes
the original named Job and machine/Windows session identity. The root mutex stays
held through Job teardown and post-close verification. A startup/close failure
keeps the whole batch unknown, even if an earlier request returned success. An
unknown child blocks another target in that same home, since startup touches shared
SQLite families; it does not enlarge the approved deletion closure.

Read-only recovery never starts a binary and does not require today's write
capability or invocation-policy hash to match. It checks the frozen storage and
sources, the original Job's absence on the same machine and Windows session, and
the original native IDs/rollouts/rows/edges/sidebar index directly. A terminal
child receipt retains that original runtime evidence. An existing Job, missing
runtime proof, bad source, linked survivor or incomplete read keeps the outcome
unknown. Software upgrades cannot add evidence or change the original plan hash.
Legacy target evidence v1 remains readable for recovery, but cannot authorize a
new v2 invocation; an unstarted operation needs a newly reviewed plan. Existing
startup objects are checked according to the stored evidence version.
Recovery inventories only the frozen native home; an ambient `CODEX_HOME` or an
extra native adapter does not add a store to that inventory. Frozen and current
protection sources still participate in guard checks, including source failures.

Existing v1 plans keep their original fields, bytes and hash. If an unattempted
v1 operation now requires these new protection locators, apply returns
`missing_guard_source_evidence` and requires a new top-level plan. Started or
ambiguous child journals remain `unknown` before any such gate; their native
status/verify diagnosis remains available without resending mutation. A new
adapter's `verify=false` does not revoke that legacy read-only diagnosis.
Existing v2 plans likewise receive no v3 evidence. An affected unstarted mutation
must be replanned; an unknown operation must be recovered before any new mutation.

If an older top-level plan is missing, `operation status/verify` also accepts
the exact existing child operation ID and its native `--codex-home` (or the
original journal `plan.json` via `--plan`). Standalone recovery is limited to
self-contained `larj.child-operation-plan.v1` / `delete_conversation` journals.
It validates the original child hash, store binding, checkpoint and event
sequence, holds the store and operation locks, and reads the complete native
catalog plus frozen artifacts and Desktop references. On Windows, if a child
journal crashed in `preflight` (`plan_accepted` only, `mutation_started=false`)
leaving an `apply.lock` whose recorded PID and creation timestamp are kernel-proven
exited with no surviving descendants, `operation verify` leases `apply.lock`
through `HeldFiles`, confirms zero missing native targets, appends
`verification_finished` and `result.json`, and disposes `apply.lock` cleanly;
`operation status` remains read-only and never modifies `apply.lock`. Surviving records produce
`completed_with_residuals`; incomplete evidence stays `unknown`. Recovery never
starts an app-server, repeats deletion, reconstructs a parent plan, or expands
authorization. The original child plan and journal are retained. A fresh plan
within the user's existing scope is required for remaining records. Other
families, mixed frontend evidence and Orca startup boundaries still require
their original top-level plan.

Herdr is inventory-only without an explicit binding manifest. By default, `records --client herdr
[--herdr-root PATH ...]` reads snapshot schema3 current and recognized recovery
files across default/named sessions. Explicit roots replace default candidate
profiles. Rootless IDs and Pi paths do not prove native ownership or join a
native catalog; project cwd is not a native root. Without `--inspect-clients`,
valid persisted sources retain `live_metadata_not_probed`. Explicit Herdr
inspection sends only `ping` and `session.snapshot` to known local endpoints,
using protocol22 with per-endpoint and profile deadlines/response limits.
Live references remain separate from persisted current/restore; public pane
IDs do not identify persisted panes. `client_ownership` uses that same cached
snapshot and stays outside `snapshot_id`. `reference_values_match` describes
observed session values, not an atomic generation or pane identity mapping.
Successful ping retains `clients_closed=false` even if the later snapshot fails;
without a valid response the state remains unknown. `detached_daemon_observed`
is the server's boolean startup self-report, not attached-client or writer proof.
Full writer coverage remains incomplete. `runtime_writer_coverage_unknown`
and `live_metadata_not_probed` have `blocks_delete=true` and `blocks_inventory=false`.
Records may return exit code `0` and `goal_status=complete` for its explicit
`inventory_scope` (persisted metadata or persisted plus live metadata), while
retaining these cleanup restrictions. Actual read/schema/transport/conflict
failures still return blocked. Source errors
remain scoped to the selected profile/source. Herdr does not add Orca
`guard_sources`; the rootless reader's mutation and verify capabilities stay false.
Delete plan/run without bindings returns structured capability blockers;
apply/status/verify preserve a blocked plan with no authorized actions instead
of interpreting the empty action set as successful cleanup. See
[the source and coverage limits](adapters.md#herdr-persisted-read-only-references).

On Windows, `delete plan --client herdr --herdr-bindings bindings.json
--record-id ID --out plan.json` enables the qualified native → frontend workflow.
Use the normal operation ID, immutable plan SHA and `--clients-closed` acknowledgement
for apply; status/verify rehydrate the frozen binding without reading the input file again.
An example binding is:

```json
{
  "schema_version": "larj.herdr-bindings.v1",
  "profile_root": "D:/HerdrConfig",
  "runtime_binaries": ["D:/Apps/Herdr/herdr.exe"],
  "native_stores": [
    {"session": "default", "engine": "codex", "root": "D:/CodexHome", "codex_binary": "D:/Apps/Codex/codex.exe"},
    {"session": "work", "engine": "claude", "root": "D:/ClaudeHome"},
    {"session": "work", "engine": "pi", "root": "D:/PiHome/sessions", "agent_dir": "D:/PiHome"}
  ]
}
```

Every observed agent pane needs an explicit session/engine root. `default` names the
profile's root session; other names refer to `sessions/<name>`. Select a native ID,
exact Pi path, or persisted `session/workspaces/N/tabs/N/panes/N` locator. All panes
and recovery copies bound to the selected native record enter its frozen closure.
The input declares root ownership; cwd and resume arguments never supply it.
See [the lifecycle and recovery limits](adapters.md#herdr-full-cleanup-with-explicit-windows-bindings).

On Windows `main`, use the same explicit Cindy profile, database, engine and native home for `records` and `delete plan`. Check the per-record `record_metadata` and `unmapped_frontend_sessions` when a named owner has multiple accounts. Review `frontend.thread_locations`, the reference action’s `remove_thread_locations` and `approved_directory_metadata` along with the native IDs. Only a confirmed native batch permits publication of the selected location removals. These fields first appeared after Ratel 0.1.0. [Windows Cindy schema and recovery](cindy-storage-contract.md)

For one local Cindy Codex session, pass `--client cindy --engine codex`,
`--cindy-root`, `--cindy-db`, `--cindy-codex-home` and `--codex-bin`.
Repeat `--record-id` for the exact Cindy session, the native root and every descendant.
An unbound Guardian must belong to that physical tree. A conflicting historical
binding or location blocks the operation. Review `native_plan.native_parent_writer.thread_delete_requests`
for separately verified Guardian leaves before the root. Keep Cindy closed.
An independent official Windows Desktop requires proof of separate Home and SQLite routing.

Data-bearing migration backups block by default. With separate permission to remove the
same session from dated copies, add `--cindy-migration-backups` to `delete plan`.
Review `frontend.recovery` and `frontend.actions[0].migration_backups` for file identities,
row counts and digests. Apply by operation ID and authorized plan SHA-256. The flag
cannot be used with `delete run`. Verify the original operation before creating a new
plan for another session. [Recovery copies](cindy-storage-contract.md#dated-recovery-copies)

For an orphan candidate, run `records --client cindy --engine codex --cindy-orphans`
with the explicit Cindy root, database and Codex Home above. Repeat `--record-id`
for each full native UUID. Inspect `location`, `historical_home` and `references`
on every result. A dated reference can still restore an `orphan_native` record.
Use `delete plan` with the same selection for exactly one of these scopes.

* For `stale_index` entries in one Home, omit the binary and backup flag.
  Require `scope.native_delete=false` and check every `remove_thread_locations`
  path. The only batch removes those files.
* For one complete native tree, include `--codex-bin` and every descendant UUID.
  The root needs a matching Cindy location. If a dated copy contains the root,
  obtain separate approval and add both `--cindy-migration-backups` and
  `--record-id cindy:<exact backup session ID>`. Review the native requests
  and all matching copies. The current Cindy database stays unchanged.

Keep Cindy closed. Use the frozen operation ID and plan hash for `delete apply`
with `--clients-closed`. Both scopes reject `delete run`. On interruption use
`operation status` then `operation verify` with the original ID. Preserve unknown
results and their journals. [Orphan checks](cindy-storage-contract.md#orphan-checks)

Cindy Codex plans include ordinary native conversations from the same
client-qualified inventory used by `records`, together with their frozen
frontend reference closure. Project selection carries the native project's
metadata to the paired reference actions. When selected roots include both a
parent and its descendants, the plan retains one encompassing native cascade
and its complete reference closure; it does not send overlapping deletion
requests. Descendant references remain bound to their own native IDs. A
child-only selection never implicitly selects its parent and remains subject
to the existing lineage guards.
For account-specific homes, the parent binding includes descendants evidenced
by the native lineage in that same home. Other roots in a shared account home
need their own Cindy binding.

If a verified native deletion leaves Cindy references, a fresh plan can clear
those exact references only when a complete inventory proves the native index,
rollouts, legacy index and descendants absent. Incomplete catalogs and unproven
row ownership remain blocked. Reappearing native records invalidate the plan.
Reference actions remove SDK references only. Deleting retained chat rows requires
explicit Cindy session IDs as described below.
Missing-parent subagents use the existing native orphan evidence and guards for
the same Cindy store rather than a synthetic manual-delete finding.

Cindy frontend references are checked during planning against the supported
upstream FTS trigger definitions and index layouts. Unknown triggers return a
`frontend_preflight_blocked` blocker before any native deletion is attempted.
See [Cindy storage contract](cindy-storage-contract.md) for pinned upstream
sources, the closed-client CJK fallback, and regression fixtures.

## Office local sessions

`records --client qwenwork` reads the registered CN database schema and known
SDK UUID locations. Repeatable `--qwenwork-root` selects profiles;
`--qwenwork-sdk-root` selects the shared SDK root. IDs stay qualified by client and
profile. Unknown schemas and inaccessible sources cannot produce empty success.

`inventory_scope=database_metadata_and_known_sdk_paths` describes the body-free
inventory. Planning separately freezes the complete supported local closure.
Select full `chats.id` values for retained conversations; project/all-projects
scope selects only soft-deleted conversations. For historical approvals involving Chromium, keep the exact pinned LevelDB
runtime available. Inspect the plan for current writer support.

```powershell
ratel delete plan --client qwenwork --record-id '<chat ID>' --out office-plan.json --json
ratel delete apply --operation-id '<operation ID from plan>' --plan office-plan.json --clients-closed --json
ratel operation verify --operation-id '<operation ID from plan>' --plan office-plan.json --json
```

Deletion never installs dependencies implicitly. Freeze/apply bind the Node
binary, helper and dependency code, native library, physical store and logical
before/after projections. Planning and status inspect private copies.

Each operation has SDK `delete_office_artifacts` and profile
`delete_office_frontend` batches. Native transcripts and owned caches must be
verified deleted before the profile's database, drafts and known UI references
are removed. Unknown prior operations on either root block the operation before
its first mutation. A partial write stays unknown; cold status/verify use the
original roots and evidence without retrying writes. Close Office main/helper
processes and SDK workers first; `--clients-closed` does not bypass process checks.

Only the registered CN schemas and proven local ownership qualify. Shared SDK
UUIDs, selected remote mappings, automation/import/fork/ACP recovery references,
unknown UI formats, changed runtime or store evidence produce targeted blockers.
Workspace files, generated artifacts, credentials and cloud records are preserved.
See [the evidence and limits](adapters.md#qwenwork-cn-local-session-cleanup).

## Paseo agent registry metadata

```powershell
ratel records --client paseo --json
ratel records --client paseo --paseo-root 'D:\profiles\paseo' --engine claude --json
ratel records --client paseo --record-id '<Paseo agent ID>' --inspect-clients --json
```

The default is `PASEO_HOME`, then `~/.paseo`; `--paseo-root` can be repeated.
Records include flat legacy and project-directory snapshots, including archived
agents and agents without a provider session ID. Agent IDs are profile-qualified;
provider persistence/runtime references retain their separate provenance. Duplicate
snapshots and unreadable sources report incomplete inventory rather than an empty success.

`inventory_scope=persisted_agent_registry` does not cover provider transcripts,
schedules, workspaces, client caches or all writers. Saved status is not a live
probe: `--inspect-clients` keeps `clients_closed=null`. No daemon is started or
contacted. Full cleanup plan/run prepares bindings for built-in Codex, Claude, Pi and Antigravity when their native stores can be verified.
Unproven bindings block planning. Frozen bindings drive apply and cold status/verify. See
[Paseo boundaries](adapters.md#read-only-inventory-of-the-paseo-agent-registry).

For `antigravity`, inventory retains `unsupported:antigravity` and reports a
`provider_backend_family_hint` plus `native_cleanup_status=requires_paseo_binding` for qualified built-in handles
(or `unsupported` for unknown variants) in record
metadata. The hint describes the built-in provider family; custom implementations
and effective native homes still require evidence. It does not enable deletion or
make a serialized provider handle a native record ID. See
[Antigravity ownership and cleanup boundaries](adapters.md#antigravity).

<a id="只删-paseo-会话"></a>

### Paseo frontend-only cleanup

On Windows, `delete plan --client paseo --paseo-only --paseo-root <root> --record-id <full UUID> --json` probes the running daemon. A qualified plan records the local server ID, runtime and registration file identity. Paseo 0.20.3 accepts an agent ID and request ID. Ratel returns `paseo_daemon_conditional_delete_unavailable` because the service cannot compare the approved file identity at removal. [Paseo request fields](https://github.com/getpaseo/paseo/blob/v0.20.3/packages/protocol/src/messages.ts#L1164-L1168) · [Removal by agent ID](https://github.com/getpaseo/paseo/blob/v0.20.3/packages/server/src/server/agent/agent-storage.ts#L445-L466)

For a previously started operation, run `operation status` and `operation verify` with the original operation ID and plan. Verification queries the same daemon and checks the registration on disk. A missing reply or unavailable daemon can leave the outcome unknown. For a closed, explicitly bound profile, see [full local Paseo cleanup](#full-local-paseo-cleanup).

<a id="paseo-完整本地操作"></a>

### Full local Paseo cleanup

Windows joint operations use the standard `delete plan/apply` and `operation status/verify`. `delete plan/run --client paseo` automatically prepares bindings. To inspect them first, use the standalone prepare command.

```powershell
ratel environment paseo-cleanup prepare --json
ratel delete plan --client paseo --record-id '<full Paseo agent ID>' --out plan.json --json
ratel delete run --client paseo --record-id '<full Paseo agent ID>' --clients-closed --progress --json
```

Discovery checks provider settings, each agent's overriding `launchEnv` and every saved native handle. A native ID or Pi header must prove the store. Custom providers, additional launch arguments and unknown roots require explicit qualification. Only the qualified built-in Antigravity plugin handle can bind the native CLI writer. For desktop IndexedDB, set `LARJ_PASEO_ELECTRON_RUNTIME` to the validated distribution below. [Joint CLI binding](#joint-t3paseo-and-antigravity-cli-cleanup)

```json
{
  "schema_version": "larj.paseo-bindings.v1",
  "profile_root": "D:/PaseoHome",
  "server_id": "srv_example",
  "runtime_binaries": ["D:/Apps/Paseo/paseo.exe"],
  "native_stores": [
    {"agent_id": "11111111-1111-4111-8111-111111111111", "engine": "codex", "root": "D:/CodexHome", "codex_binary": "D:/Apps/Codex/codex.exe"}
  ],
  "desktop_profiles": [
    {"root": "D:/PaseoDesktop", "electron_runtime": "D:/Dependencies/electron-44.2.0", "runtime_binaries": ["D:/Apps/PaseoDesktop/Paseo.exe"]}
  ]
}
```

`native_stores` must cover every observed agent in the profile. For Pi, `root` is the session root and `agent_dir` is required. For Claude it is the config root. One plan supports a single Codex home and multiple qualified Pi or Claude stores. `server_id` must match `server-id` and the actual environment. Use `desktop_profiles: []` only for a deliberately headless scope. Otherwise list all desktop caches.

```powershell
ratel delete plan --client paseo --paseo-bindings bindings.json --record-id '<Paseo agent ID>' --out plan.json
```

Review the expanded descendants and native and frontend batches. Apply the operation ID and approved hash after confirming `--clients-closed`. Cold recovery reads the immutable binding in the plan.

If an old Codex record and executable path are gone, automatic discovery cannot establish historical ownership from absence. Use an earlier native plan to verify the exact ID and `codex_home` and separately bind the actual `codex_binary`.

A completed workspace creation receipt can retain a snapshot of its first agent. Full cleanup preserves the workspace description, creation fingerprint and ownership claim, removes the selected `agent`, clears `agentId` and increments the revision.

For historical plans involving a desktop cache, retain the qualified ClassicLevel runtime and the complete official [Electron 44.2.0 Windows x64 distribution](https://github.com/electron/electron/releases/tag/v44.2.0). Install from your verified local distribution with `python -m tests.install_paseo_electron D:/Dependencies/electron-44.2.0`.

<a id="只删-t3-会话"></a>

## T3 frontend-only cleanup

On Windows, `delete plan --client t3code --t3code-only --t3code-root <root> --record-id <full thread ID> --json` inspects the local projection. Unselected reachable threads produce `t3code_cascade_outside_selection`. Even an idle thread with an empty observed cascade produces `t3code_cascade_scope_unfrozen`. T3 Nightly 6042 computes nested deletions on the server. Its optional `onlyIfUnused` condition checks the selected thread's runs and messages. The request has no field for the approved cascade. [T3 request fields](https://github.com/pingdotgg/t3code/blob/v0.1.16-nightly.20261211.6042/packages/contracts/src/orchestrationV2.ts#L3770-L3777) · [Server cascade](https://github.com/pingdotgg/t3code/blob/v0.1.16-nightly.20261211.6042/apps/server/src/orchestration-v2/Orchestrator.ts#L17697-L17724)

Use `operation status --operation-id <original ID> --plan <plan> --json` for the historical child journal. With the same arguments, `operation verify` reports the current observation. A legacy plan without the pre-delete nested set cannot establish preservation of every unselected thread. Apply stays blocked. For eligible closed profiles, see [full local T3 cleanup](#full-local-t3-code-cleanup) or [database reset](#rebuilding-the-t3-session-database).

<a id="t3-code-完整本地操作"></a>

## Full local T3 Code cleanup

Use `records --client t3code --json` for metadata, or repeat `--t3code-root` for actual service homes containing `userdata`. The default is `T3CODE_HOME` or `~/.t3`. Request UI titles explicitly with `--include-titles` when needed.

Without `--t3code-bindings`, `delete plan/run --client t3code` reads each provider instance, configured native home and executable, and checks the actual handles before preparing bindings.

```powershell
ratel environment t3-cleanup prepare --json
ratel delete plan --client t3code --record-id '<full T3 ID>' --out plan.json --json
ratel delete run --client t3code --record-id '<full T3 ID>' --clients-closed --progress --json
ratel delete run --client t3code --record-id '<full T3 ID>' --handoff [--out receipt.json] [--notify-thread-id '<retained T3 ID>'] --json
```

Standalone prepare returns bindings or structured blockers and can write `--out bindings.json`. On Windows, `delete run --client t3code --record-id ... --handoff` first creates a read-only preflight plan covering native closure, retained references, attachments and desktop caches. A changing snapshot or structural blocker stops before client closure. IndexedDB rehearsals use private copies, preserve the original runtime and do not take the service lock. Zero-length LevelDB `LOCK` files keep their native locks. The Windows confirmation dialog defaults to Cancel and identifies software, affected tasks, counts, reopen behavior and expandable process/file details. Only after confirmation does a detached worker wait for the active turn to settle, close the confirmed clients, settle qualified unstarted preflight locks, replan offline, apply, cold-verify, publish a receipt and reopen the affected desktop clients. `--notify-thread-id` permits one completion notification.

The offline plan must match the confirmed frontend roots, full T3 IDs, native stores, native IDs and file scope. Matching counts alone cannot authorize it. Both stages use `t3code_cleanup_flow`. Unknown writes, including exceptions after dispatch, must be settled using original status/verify. Process attribution uses Restart Manager evidence on files that still require mutation, bound to kernel creation time, image and the nearest recognized owning desktop ancestor. WMI misses can be resolved by a stable kernel image lookup. A shell, launcher, shared `magpie-bun.exe`, timing coincidence or `--handoff-app-pid` alone cannot authorize closure. Resolve Codex home from the exact process environment or its token's Windows `FOLDERID_Profile/.codex`. Exclude a ChatGPT group only if every direct Codex child is proven to use another store. The worker rechecks occupants before closure, skips released ones and never widens the list. File and lifecycle locks still apply even with no observed occupants. A confirmed background launcher is held closed through cold verification. [Codex home selection](https://github.com/openai/codex/blob/main/codex-rs/utils/home-dir/src/lib.rs)

A native T3 batch shares a reference snapshot under `BEGIN IMMEDIATE`, namespace protections for database and native root, and an environment-ID file lease. Reuse requires identical frozen scope. The final `goal_status` and `goal_satisfied` report actual completion.

Discovery, cleanup and cross-client guards share `t3code_references` field semantics for supported `OrchestrationV2TurnItem` variants and their event mirrors. Prose, diff text and known message display fields are treated as content. Unknown fields, object keys, opaque values and native/source/target/child relations still protect records. The scan handles embedded and JSON-escaped IDs and reports only table, column and bounded JSON path. Dynamic `input/output` is not generally prose. For send tools, only `input.message` is content. `threadId` and returned handles retain their reference semantics. For CUA only the exact text block is exempt.

Standard uploads, images, extracted document text and completed `t3-code.html_render` pages require matching thread-qualified file IDs, extension, MIME, size, message/context and known event mirrors. Freeze each physical file and digest. Check retained database rows for exact attachment IDs. HTML response heights support the dictionary and integer `[width,height]` formats. Reject external/snapshot sources, unknown sibling files and shared attachments. Before installation, recheck the whole database and file evidence. After installation, verify the target, mirrors and attachments are gone and other files are unchanged.

Remove a `closed-views:v2` browser recovery entry only when the snapshot matches the same environment/thread, default profile, HTTP(S) navigation and `fill` viewport. Reopening creates a page for the URL. The shared browser profile is preserved.

The isolated rehearsal uses synthetic mixed stores, the public CLI, an independent worker and cold status/verify. The handoff test in `tests.test_t3code_cli_rehearsal` requires an explicit `LAM_REHEARSAL_CODEX_BINARY`.

### Partial T3 recovery

`delete run --client t3code --record-id <original-id> --handoff --recover-plan <original-plan.json>` resumes only the qualified interruption with a proven completed cache checkpoint and an unstarted native write. Preflight binds the original parent/child plans, complete event sequence, writer exit and reservation state. `antigravity_cli_profile_layout_changed` can require a fresh plan after a verified `completed_with_residuals` result.

To run the lower-level verification step:

```text
operation verify --operation-id <original-operation> --plan <original-plan.json> --recover-t3-partial --authorized-plan-sha256 <original-hash> --remaining-plan <new-plan.json> --json
```

This route needs offline clients and the original approved hash. It cannot be combined with `--recover-joint-reservations`. Live or reused writer PIDs, surviving children, incomplete cache installation, native dispatch, changed scope or uncertain outcomes block recovery. Only successful verification of the entire goal can produce `complete` and `goal_satisfied=true`.

Resolve installer links to the actual runtime, then recheck identity and native IDs. A custom provider's historical run/attempt name needs corroboration from the same thread's instance, default configuration and persisted driver. Registered child threads participate in the descendant scope.

Preserve the global provider row and other threads' bindings for a proven shared session. ID, instance, driver, status and payload must agree. A surviving owner must be unambiguous when the selected thread originally owned the row. Read/list/search tool results that expose real `thread_id` values keep their reference checks.

Keep a completed `t3-code.html_render` artifact for another thread only with matching item identity, thread-qualified attachment prefix and the corresponding `-html.html` artifact. `output.htmlRender`, `HtmlRender.publish` and `threadHtmlRenderAttachmentIds` must agree.

Check V2 mirrors in `orchestration_events`. Imported Codex/Claude cursors and transcript metadata protect the historical engine and native ID even if today's home changed. To delete an import, establish the native root from its recorded transcript path and verify ID, instance, handle and format. Preserve the recorded source if the old instance or file disappeared. Mixed roots, unknown cursors and unrecognized existing source files block deletion. Check all retained objects against the complete native descendant scope. Known `context-handoff.updated` and `context-transfer.created/updated` require same-thread delivery proof and matching source, base point and native-fork owner. Preserve summary prose, messages, verified uploads and supported extracted text. Block cross-thread transfers, unknown recovery fields and shared attachments.

An Antigravity inventory item can retain `unsupported:antigravity`. The `provider_backend_family_hint=antigravity-acp` describes the built-in provider, while `native_cleanup_status=requires_t3code_binding` indicates the missing proof.

A mixed profile still reports an Antigravity provider with no native ID. Changing the default provider or supplying a Codex binding cannot qualify that instance.

On Windows, take `environment_id` from the selected profile's `userdata/environment-id` and include all observed threads in `native_stores`.

```json
{
  "schema_version": "larj.t3code-bindings.v1",
  "profile_root": "D:/T3Home",
  "environment_id": "environment-id-from-file",
  "runtime_binaries": ["D:/Apps/T3/T3 Code (Nightly).exe"],
  "native_stores": [
    {"thread_id": "t3-thread-id-1", "engine": "codex", "root": "D:/CodexHome", "codex_binary": "D:/Apps/Codex/codex.exe"},
    {"thread_id": "t3-thread-id-2", "engine": "claude", "root": "D:/ClaudeConfig"},
    {"thread_id": "t3-thread-id-3", "engine": "pi", "root": "D:/PiAgent/sessions", "agent_dir": "D:/PiAgent"}
  ],
  "desktop_profiles": [
    {"root": "D:/T3DesktopProfile", "runtime_binaries": ["D:/Apps/T3/T3 Code (Nightly).exe"]}
  ]
}
```

Bind every relevant local runtime and desktop profile. A common Windows desktop path is `%APPDATA%/t3code-v2`. Reserve `desktop_profiles: []` for an explicitly headless operation.

```powershell
$env:LARJ_LEVELDB_RUNTIME = 'D:/Dependencies/larj-leveldb'
ratel delete plan --client t3code --t3code-bindings bindings.json --record-id '<T3 thread ID>' --out plan.json
```

Review native and frontend actions, descendants, file/database digests and dependencies. Close all bound clients and services after approval. Pass the recorded operation ID, exact hash and `--clients-closed` to `delete apply`, then use the same plan for status/verify.

The desktop can restore sidebar shells and full projections through `t3code:connection-runtime` in `IndexedDB/t3code_app_0.indexeddb.leveldb`, including external `.indexeddb.blob` data. Unremoved or unqualified data is reported as `t3code_desktop_indexeddb_residual` or `t3code_desktop_indexeddb_unqualified`.

Historical `python-dev` desktop repair journals live under the authoritative checkout's `.agent-manager-state`, in the physical profile's `desktop-cleanups/<operation>` directory. Preserve the original plan and status/verify routes when installation is interrupted. An unknown write requires verification before further action.

After reopening, check the actual list, direct route, body and offline reopen. Verify service data, unselected records, drafts and attachments. A separately completed repair does not rewrite the older operation's receipt.

A T3 Pi handle is an absolute JSONL path. Bind the session root, header UUID and exact file identity. Equal UUIDs in different files are distinct. Discovery checks `PI_CODING_AGENT_DIR` and `PI_CODING_AGENT_SESSION_DIR`.

Full local cleanup supports qualified V2 Codex, Claude, Pi and the constrained Antigravity paths below. Unknown attachments, weak or peer references, legacy restore sources and unproven sharing block. Workspaces, diagnostic logs, credentials and external stores are outside the selection.

<a id="只重建-t3-会话数据库"></a>

### Rebuilding the T3 session database

On Windows the `larj.t3code-database-reset.v1` binding uses `profile_root`, `environment_id` and `runtime_binaries`, with empty `native_stores` and `desktop_profiles`. Select exact IDs from `records --client t3code --t3code-root <profile>` using `--record-id`. This scope rebuilds only the session database.

Exit T3, apply the approved hash with `--clients-closed`, then run `operation verify` on the original plan. The writer holds T3's write lock, checks `statev2.sqlite` and validates the retained data in the rebuilt database.

<a id="只清理孤立访问回执和桌面缓存"></a>

### Orphan visit receipts and desktop caches

Once the thread projection is gone, `larj.t3code-orphan-visit-receipts.v1` can target orphaned rejected `thread.visit` receipts. Use `profile_root`, `environment_id`, `runtime_binaries`, empty native and desktop arrays, and full `--record-id` values. Apply offline and call status/verify with the original plan.

For historical standalone IndexedDB and Local Storage repairs, retain the original cache and layout plans, environment labels, thread IDs and desktop journals. The separate Python repair tools belong to `python-dev`. A remote service may repopulate a local cache on reconnection. For a new bound web cache, see the [Windows joint plan](go-migration-roadmap.md#windows-本地-codex-联合计划).

<a id="已退役-antigravity-的-t3-数据库清理"></a>

### T3 database cleanup for retired Antigravity providers

For a retired Antigravity provider, `larj.t3code-antigravity-database.v1` targets only shared `statev2.sqlite`. Supply the profile, environment, runtime binaries, empty native and desktop arrays, `provider_instance_id` and full IDs.

This Windows route requires a disabled instance, removed managed runtime and instance directory, and selected soft-deleted records with no active session in that instance. Freeze the actual event, message and projection rows. Shared dependencies or related files block. The database writer takes the existing lifecycle locks and verifies survivors.

<a id="antigravity-acp-完整删除绑定"></a>

### Managed Antigravity ACP bindings

For Windows T3 managed ACP use `engine: "antigravity"`, the exact `provider_instance_id` and `acp_runtime_binaries` containing absolute `agy_acp_server.exe` and `localharness_external.exe` paths. Include both in `runtime_binaries`. The root must be `<T3Home>/userdata/providers/antigravity/<SHA256(instanceId)>/antigravity-acp`. `larj.antigravity-acp-files.v2` also binds `userdata/settings.json`. An explicit path must select the bound server, or `tools/antigravity-acp/win32-x64/active.json` must select it. A different runtime or drift blocks. Replan old v1 evidence for a new operation, and verify any existing unknown operation before new work. Current and historical references must belong to the same instance. `--t3code-only` preserves native history.

```json
{
  "thread_id": "full-T3-thread-ID",
  "engine": "antigravity",
  "root": "D:/T3Home/userdata/providers/antigravity/<instance-hash>/antigravity-acp",
  "provider_instance_id": "antigravity",
  "acp_runtime_binaries": [
    "D:/T3Home/tools/antigravity-acp/win32-x64/versions/<release>/agy_acp_server.exe",
    "D:/T3Home/tools/antigravity-acp/win32-x64/versions/<release>/localharness_external.exe"
  ]
}
```

After qualifying the startup lock and holding exclusive runtime leases, remove the exact UUID's database, SQLite sidecars, `.meta` and `brain/<UUID>`, then the local T3 history. Freeze digests and verify other sessions, settings, credentials, skills, runtime and workspace. Unknown restore files, `parent_references`, child trajectory relations, mismatched schema/IDs or remote storage block. Interrupted operations use read-only cold verification. A fresh plan owns remaining writes.

The historical `python-dev` acceptance suite used disposable product profiles. Validate cold reopen and retained sessions separately for the installed build.

<a id="t3paseo-与-antigravity-cli-联合清理"></a>

### Joint T3/Paseo and Antigravity CLI cleanup

On Windows, `delete plan/run --client t3code` or `--client paseo` can freeze proven native CLI conversations, their descendants and the selected frontend records together. Select full frontend IDs, review the entire closure, close relevant writers and use the original plan for status/verify. Use `--t3code-only` or `--paseo-only` for frontend-only scopes.

Add these fields to each CLI `native_stores` entry. T3 uses `thread_id` and `provider_instance_id`. Paseo uses `agent_id`. CLI bindings do not use `acp_runtime_binaries`.

```json
{
  "thread_id": "full-T3-thread-ID",
  "engine": "antigravity",
  "provider_instance_id": "antigravity",
  "native_layout": "cli",
  "root": "C:/Users/example/.gemini/antigravity-cli",
  "cli_user_home": "C:/Users/example",
  "cli_binary": "C:/Users/example/AppData/Local/agy/bin/agy.exe"
}
```

An isolated T3 CLI instance can use `native_layout: "t3-instance-cli"`. Its root is `<T3Home>/userdata/providers/antigravity/<SHA256(instance ID)>/antigravity-acp` when `app_data_dir=antigravity-acp` and the actual binary is `agy.exe`. Check the storage format before using the path.

For a remaining desktop profile after T3 uninstall, extract the verified original Electron distribution and run `environment t3-cleanup prepare --runtime-root <directory> --out <bindings> --json`. Pass that binding to `delete plan/run --t3code-bindings`.

Include `cli_binary` in `runtime_binaries`. Qualification checks native format, IDs, strong frontend references and the launch binding. Freeze the actual binary for each approved operation. T3 resolves `config.binaryPath`; Paseo checks `agents.providers.antigravity.command[0]` with `acp --disable-telemetry`. A bare `agy` cannot prove a daemon's PATH selection. Use `native_layout: "cli"` only for the actual qualified `.gemini/antigravity-cli` or `GEMINI_HOME` layout.

Paseo's built-in ACP serializes a version-1 `sessionId` into a `plugin:` JSON handle and stores matching metadata in `pluginProviderPersistence`. Check `runtimeInfo.sessionId`, `data.conversationId` and version. Unrecognized `nativeHandle`, extra fields, conflicting cwd or MCP configuration are blockers. An unrelated missing Codex binary cannot qualify an ACP instance. [Paseo provider binding](https://github.com/getpaseo/paseo/blob/v0.17.4/plugins/antigravity-provider/server/provider.ts) · [Paseo provider change](https://github.com/getpaseo/paseo/pull/10193)

Freeze the whole native descendant closure, summaries, caches, restore copies, session files, frontend files and bound desktop state. The cross-client guard allows only the selected frontend transition in its private after-image. Other profiles, unselected records, historical references, restore copies and shared consumers stay protected. A plan selects one frontend profile.

Execution holds startup locks, runtime leases and the CLI write ticket. The native root receives a reservation journal bound to the parent plan hash so independent operations cannot alter shared files after interruption. Store shared before-images there. Partial unlink or a database commit followed by a file/JSON failure is `unknown`. Use read-only recovery.

The original managed ACP adapter owns its old manifests and frozen evidence. A joint plan may freeze the absence of an already-missing native ID supplied by the bound frontend, after checking the complete file set, format, restore mirrors and references. Orphan files, unknown restore references or reappearance block. Standalone CLI deletion still needs the target to exist.

On Windows, `cli.log` may point at a direct child file of `log/` or share a two-name hard link with a unique `log/cli-*.log`. External targets and additional hard links block. Freeze the log identity read-only. Native files and mutable shared files still need their normal leases.

<a id="cindy-agy-acp-会话删除"></a>

## Cindy Agy ACP session deletion

On Windows, Cindy 0.1.143 records the exact local Antigravity plugin provider and `sdk_session_id`. Use `records --client cindy --engine antigravity --json`, select the full Cindy `record_id` and inspect `native_thread_id`. Bind the actual `agy.exe` and native data directory separately. [Cindy Agy launch configuration](https://github.com/makecindy/cindy-antigravity-plugin#cindy-启动-agy-的方式)

```powershell
ratel delete plan --client cindy --engine antigravity --record-id '<full Cindy session UUID>' --antigravity-bin 'C:\Apps\agy.exe' --antigravity-root 'D:\Profile\.gemini\antigravity-cli' --out plan.json --json
ratel delete apply --operation-id '<operation ID>' --plan plan.json --authorized-plan-sha256 '<approved SHA256>' --clients-closed --json
ratel operation verify --operation-id '<operation ID>' --plan plan.json --json
```

You may select multiple sessions from one Cindy database. `cindy_session_ids` is the frontend set and `selected_ids` includes verified native descendants. Close Cindy, Agy and any affected writers. Verify native completion before allowing the exact frontend transaction.

A soft-deleted empty local ACP tombstone from `desktop` or `side-chat` can be removed using ordinary `delete plan --client cindy --record-id <full Cindy UUID> --json` after proving that no bound SDK history, remote owner, message or reference remains.

Cindy has stored two exact provider IDs for the Antigravity ACP plugin, `acp-plugin:_ns__local__agy-acp:agy` and `acp-plugin:_root__cindy-antigravity-acp:agy`. Inventory recognizes both on current `agent_kind=acp` desktop and side-chat rows when the device and SSH owner columns are present and null. An Antigravity-only scan reports these frontend references even when the profile has a subscription account registry. In that case it omits the database-wide snapshot of unqualified account homes.

Joint cleanup requires a desktop session with independently verified local execution and native storage. Side-chat references appear in inventory and protect shared native sessions. A remote binding, parked engine, surviving reference to the native session or unqualified schema protects the record.

<a id="独立-antigravity-cli-原生清理"></a>

## Standalone Antigravity CLI deletion

Qualified `conversations_fts` and `search_schema_version` layouts participate in summary cleanup. Verify FTS definitions, shadow tables and index integrity and freeze the complete schema. Bind `conversation_id`, use `secure_delete`, and preserve the actual `last_check.timestamp` state. [SQLite FTS5 rebuild](https://www.sqlite.org/fts5.html#the_rebuild_command)

`antigravity` selects a native CLI conversation ID in the actual CLI store. The default is `~/.gemini/antigravity-cli` under the OS user. `GEMINI_HOME` can select another qualified layout. T3 thread IDs, Paseo agent IDs and managed ACP roots belong to distinct interfaces.

```powershell
ratel records --client antigravity --antigravity-root 'D:\Profile\.gemini\antigravity-cli' --json
ratel delete plan --client antigravity --record-id '<full CLI session UUID>' --antigravity-root 'D:\Profile\.gemini\antigravity-cli' --antigravity-bin 'C:\Apps\agy.exe' --out plan.json --json
ratel delete apply --operation-id '<operation ID>' --plan plan.json --authorized-plan-sha256 '<approved SHA256>' --clients-closed --json
ratel operation status --operation-id '<operation ID>' --plan plan.json --json
ratel operation verify --operation-id '<operation ID>' --plan plan.json --json
```

You may repeat an exact UUID with `--record-id`. `delete run` accepts the same root and binary plus `--clients-closed --yes`. Project-wide selection is unavailable for this writer. Retain `--out` and use `--operation-home <native root>` when needed for status/verify.

The frozen scope can contain `conversations/<UUID>.db` and its sidecars, `brain/<UUID>`, title-only `annotations/<UUID>.pbtxt`, zero-byte `presence/<UUID>.lock`, summaries, `jetbox_summaries_proto.pb` and the two registered cache JSON files. Review `selected_ids`, `parent_references` and all shared-file rewrites. Runtime binaries, MCP, updater files and logs remain outside the deletion set.

Treat only qualified protobuf fields as ordinary message/checkpoint text, model-input snapshots or known local tool content. Unknown tools, argument keys, trajectories, parents, senders and recipients remain reference sources. Within a retained `brain/<id>/.system_generated` directory, exempt only exact transcript, step-output and task-log paths and known message-text fields. Verify all retained physical identities, byte contents and file sets. [CLI format evidence](antigravity-implicit-recovery.md#transcript-reference-classification)

Discover protection sources from defaults, environment settings and extra `--t3code-root` or `--paseo-root` values. Extra roots extend these checks. Include T3's qualified history cells and Paseo's agent, atomic, schedule, creation and receipt copies.

On Windows, exclusive leases cover executables, mutable shared data, selected session files and known frontend evidence. A SQLite summary lock alone cannot seal CLI startup. Revalidate retained identities and membership after writing. Unqualified runtime members or interruptions leave the operation blocked or `unknown`. Preserve its `native-recovery/` evidence.

The historical `python-dev` acceptance suite used disposable product profiles. Validate cold reopen and retained sessions separately for the installed build.

The official resume picker and ACP interface cover different portions of the record. The local closure also depends on the observed runtime and bundled schema. [Resume and cache](https://antigravity.google/docs/cli/commands/resume) · [CLI ACP](https://antigravity.google/docs/ide/extensions/acp/) · [Optional ACP deletion](https://agentclientprotocol.com/protocol/v1/session-delete)

## WorkBuddy local sessions

`records --client workbuddy [--workbuddy-root PATH ...]` inventories an independent
WorkBuddy store. Explicit repeatable roots replace the default
`WORKBUDDY_CONFIG_DIR` or `~/.workbuddy`; unrelated clients do not implicitly
inspect that default root. The engine is `workbuddy`, and record identity includes
the physical profile root. Metadata contains no chat titles, prompts or transcripts.
`--inspect-clients` adds the bounded Windows writer probe; process failures cannot
prove closure. Windows is currently required for mutation.

The dedicated `delete_workbuddy_session` family supports the fixed WorkBuddy
5.6.2 schema and proven local terminal record closure. Project/all-projects scopes
select only soft-deleted rows (`deleted_at > 0`). Retained terminal rows require
explicit full session UUIDs through `--record-id`; prefixes do not select records.
One root has one batch per selected mutation family containing only approved IDs. Plan freezes exact SQLite
rows, exclusive artifact paths, supported sidebar/pinned references, complete shared
store fingerprints, and reproducible batch after fingerprints.

The independent `remove_workbuddy_ui_reference` family removes exact local
pinned-only IDs, without dispatching native SQLite DELETE. Eligibility requires
no native/usage row, session artifact, sidebar reference, sync association or
automation dependency, and one user/environment's current global store plus only
its known legacy migration sources. Select these IDs explicitly in a separate
fresh plan from local-session deletion; mixed selection is blocked. Results report
`removed_ui_only_ids` separately from `deleted_session_ids`.

Local-session closure includes a same-stem `.file-rollback.ndjson` only beside its
top-level UUID transcript and only for the supported `{v:1,requestId,commitSeq}`
metadata format. The plan records format/count/fingerprint, not request IDs.

Apply restores frozen WorkBuddy roots when they are omitted and rejects conflicting
explicit roots. It requires `--clients-closed`, complete related-writer closure and
unchanged evidence, including under the SQLite writer lock. It deletes approved
session/usage rows, proven exclusive artifacts and precise JSON ID references,
checks exact affected counts, and removes temporary shared DB/JSON rollback only
after complete proof. User work products and configuration/automation definitions
remain. Shared attachment cleanup and cloud deletion are outside this guarantee;
`remote_delete=false` and no cloud API is called.

Unknown schema, orphan files/unknown UI-only IDs, unproven rollback formats or subagent
copies, shared media indexes and related remote mappings remain visible as blockers.
An empty database does not prove full cleanup. Unrelated UI-only IDs are retained
without blocking an independently proven exact local ID; all-projects reports their
coverage gap. See [the complete support limits](adapters.md#workbuddy-independent-local-sessions).

After any partial unlink or post-commit failure, the child remains unknown and
holds the shared database footprint, including against another ID in that store.
Status/verify never resend deletion or restore a shared store. Recovery requires
the immutable complete before/after proof, even if backup files are missing; mixed
state preserves recovery evidence. Only a trusted completed child checkpoint or
receipt with no remaining rollback permits later exact-ID verification without
requiring the historical whole-store hash after other legitimate operations.
WorkBuddy evidence preserves explicit null row/usage/sidecar fields across plan
persistence so a fresh process can verify the exact frozen snapshot. A started
unknown operation is marked modified only after strict after-state verification;
an unchanged before-state retains its residuals and does not claim modification.

<a id="magpie-关联清理"></a>

## Magpie companion cleanup

Include Magpie in a qualified native/frontend operation with `--magpie-bindings <file>` at plan or run. The ordinary result has `related_stores.magpie.included=false` and Magpie scope excluded.

Prepare an unexecuted native plan first. For T3, bind its actual provider, executable, home and desktop profile before preparing Magpie. Supply the paths for your own installation.

```powershell
ratel delete plan --client t3code --record-id $threadId --t3code-bindings $t3Bindings --out $nativePlan --json
ratel environment magpie-cleanup prepare --native-plan $nativePlan --config-root $magpieConfig --cache-root $magpieCache --runtime-binary $magpieExe --runtime-binary $magpieCom --out $magpieBindings --json
ratel delete plan --client t3code --record-id $threadId --t3code-bindings $t3Bindings --magpie-bindings $magpieBindings --out $jointPlan --json
```

Prepare verifies the native plan's hash and maps engine, physical root and native ID to Magpie `native_session` usage. `--out` creates a new file. Compare `counts` and `magpie_evidence.counts`, including `recorded_conversations`, `trash_sessions` and `derived_indexes`.

Alternatively, supply `--home <actual Magpie home> --launch-environment <JSON>` with the verified `XDG_CONFIG_HOME` and `XDG_CACHE_HOME`. Ordinary storage uses `.config/magpie` and `.cache/magpie`; portable mode binds `.portable`, `data` and `data/cache` to the actual executable. A matching `.exe` or `.com` name alone is insufficient.

`lam.magpie-bindings.v1` can contain multiple profiles.

```json
{
  "schema_version": "lam.magpie-bindings.v1",
  "profiles": [{
    "config_root": "D:\\profiles\\magpie-config",
    "cache_root": "D:\\profiles\\magpie-cache",
    "runtime_binaries": ["D:\\apps\\Magpie\\magpie.exe", "D:\\apps\\Magpie\\magpie.com"],
    "records": [{
      "engine": "codex",
      "root": "D:\\profiles\\selected-codex-home",
      "id": "full-native-session-id",
      "gateway_keys": [{"agent": "codex", "id": "full-native-session-id"}]
    }]
  }]
}
```

`records` must match every native target and descendant in the frozen plan. Frontend thread or agent IDs cannot substitute. A configured login cannot establish historical ownership. Resolve ambiguous Cindy account bindings before proceeding.

| Object | Effect |
| --- | --- |
| `sessions.json` v29 | Remove entries matching the frozen native path evidence. |
| `calls-v15/*.gob` and `*.rev` | Remove only shards keyed by SHA-256 of the original path bytes. |
| `log-v1.bin`, `requests-v1.bin`, `page-v1.json`, `heat-v1.json` | Invalidate the named derived files for reconstruction from retained records. |
| `usage.jsonl` | Remove exact gateway identities and preserve other line bytes. |
| `routing/YYYY-MM-DD.jsonl[.gz]` | Remove exact route ID or agent/conversation pairs. Recompress gzip and preserve retained line bytes. |
| `gateway-conversations/<date>/<identity hash>` | Check each recorded identity before removing its bucket. |
| `gateway-sessions-hidden.json` | Remove the selected identities' hidden markers. |
| `trash/sessions/<agent>/<key>` | Verify manifest and original root, then permanently remove only the matching copy, including gateway trash. |
| Accounts, credentials, provider settings, other histories and profiles | Preserve. |
| Request archives, synchronized backups, WebView and system caches | Outside this scope. An archive reference from selected usage blocks the operation. |

Close Magpie and the other affected clients under separate lifecycle authorization. Supply `--clients-closed` only after closure. Review the joint plan before `delete apply --operation-id ... --plan ... --authorized-plan-sha256 ... --clients-closed` or an authorized `delete run`.

Execute native deletion, then frontend cleanup, then Magpie config/cache. Each Magpie child owns one physical store and reserves the whole root for shared history. `operation status/verify` reports each layer. An unknown child blocks other writes that would bypass its scope.

The joint Windows route covers qualified native/Cindy/T3/Paseo Codex, Claude and Pi actions. The v0.1.3828 format uses a 16 MiB limit per shared file or decompressed JSONL plus `frozen_files` traversal budgets. Unknown schemas, other calls-v versions, corrupt rows, links and ambiguous identities block. Standalone Agy, T3/Paseo joint Agy, frontend-only paths and automatic handoff do not accept a Magpie binding.

## Output

JSON output and human summaries contain metadata only: IDs, stores, paths,
counts, classifications, blockers, and progress grouped by project, engine,
and physical location. Chat messages, prompts, transcripts, and response
content are not read into the report or saved in operation evidence.

A joint result with `joint_child_evidence_invalid` requires examination
under its original operation ID. A child declaring completion must supply
positive mutation and modification evidence and no blockers. Failed
verification preserves prior completion as `previously_completed`. Never
use that historical flag to authorize the next batch.

Before reporting an unstarted native plan as `ready`, status rechecks the
frozen native inventory, any approved title rewrite and the executable.
For official Desktop it also compares the catalog, settings, sidecars and
directory identities with the approved inputs. Replacing a file with the
same bytes can invalidate that approval. Status holds no write lease.
After an attempt, query the original ID and use verify for a fresh result.

For structured goal fields, see [Result contract](agent-automation.md#result-contract).
Evidence retention and rollback behavior are documented in
[Operation evidence and receipts](agent-automation.md#operation-evidence-and-receipts)
and [Temporary rollback copies](agent-automation.md#temporary-rollback-copies).

The stable classification vocabulary is:

```text
healthy
orphan_native
orphan_frontend
orphan_project
broken_relation
stale_index
partial_remote
corrupt_unreadable
unknown_operation
unverified
```

Codex child records do not need their own frontend reference to be `healthy`.
The complete catalog resolves their parent chain within the same native store
before project or record filtering. Each ancestor must have a native index row
or a verifiable rollout; a frontend reference or graph-only placeholder is not
proof that the parent exists. In third-party client scope, unreferenced roots retain `orphan_native`, as do
children whose immediate native parent is confirmed missing. Unknown or
conflicting parent chains are `broken_relation`, not confirmed orphans.
Normal standalone Codex/Pi/Claude records are `healthy` without frontend
references. Unknown backends or unverified native ownership are `unverified`.
Unknown backends remain inventory-only; unverified native roots cannot grant a
native writer, even when a separate exact frontend writer is supported.
Consumers must tolerate additional inventory
classifications and must never treat a classification as write authorization.

Record metadata includes `is_subagent`, `parent_thread_ids`,
`descendant_thread_ids`, and `lineage_status` (`root`, `known`, `missing_parent`,
`unknown`, or `conflict`). Parent references are not copied into a child's
`frontend_reference_ids`. Normal manual-record plans use the same classification;
explicit anomaly findings retain their anomaly classification. Classification
is inventory metadata, not deletion authorization: exact scope, descendant
closure, parent protection, and frozen-plan checks still apply.

`frontend_reference_ids` retains compatibility display IDs;
`frontend_binding_keys` qualifies each binding by client, database, frontend ID,
engine, native target, reference kind and historical boundary. Matching, grouping
and record selection use these qualified bindings. Native catalog errors and
per-record blockers remain visible through the client projection. Every selected
profile participates in initial inventory and revalidation. Cindy's default
inventory also probes supported native engines with no remaining frontend rows.

Pi `parentSession` is fork provenance, not a recursive deletion rule. Claude
subagent files are members of a session manifest. Neither relationship inherits
Codex's descendant deletion semantics. See [adapter contracts](adapters.md).

An unreadable unrelated store is a warning, while an unreadable target or an
unprovable shared reference blocks only the affected child batch. When
`remote_delete=false`, residuals are reported only when the adapter provides
authoritative discovery evidence; otherwise the output states the capability
boundary without claiming residuals, and nothing is deleted. Stale-index and broken-relation discovery remains in the
anomaly scan and is not guaranteed to appear as a uniformly executable
`records` target for every client.

Cindy frontend-session deletion is deliberately narrower than "not active":
project/all-projects cleanup selects only `sessions.status='deleted'` rows.
An explicit `--record-id <Cindy-session-id>` selection also supports `active` and
`archived` rows when the user requests their permanent deletion. This selection
is frozen in the operation scope and in each row's `explicitly_selected` evidence;
a native SDK thread ID does not authorize deleting its Cindy chat row.
All approved IDs in one Cindy database are guarded as a set and deleted in one
transaction together with their supported message, FTS, embedding/vector, and
session-owned dependency rows. Status changes invalidate the frozen evidence.
Unselected retained rows and unproven schemas remain protected.

A Claude session with a single root-qualified active Cindy reference can be
deleted together with that Cindy conversation. Select both the full Claude
session ID and the full Cindy session ID in one operation. The plan freezes
the native manifest and the exact Cindy row. Apply rechecks the owning Cindy
processes, row and reference inventory before native file removal. The Cindy
row is removed only after verified native deletion. Additional references and
ambiguous native roots block this route.

<a id="cindy-自动化历史清理"></a>

## Cindy automation history cleanup

For all tasks in one Cindy database use `--cindy-automation-keep N`, with positive N. For each task, order by firing time and full run ID. Keep the latest N runs and N distinct `source=scheduler` chats independently. A skipped latest run still preserves the most recent real chat. Project tasks, reusable targets, skip-log chats and ordinary user chats are protected. Respect narrower authorizations.

```powershell
$p = ratel delete plan --client cindy --cindy-automation-keep 1 --progress --json | ConvertFrom-Json
$p.scope.automation
$p.child_batches
```

Review `run_ids`, `bindings`, `kept_run_ids`, `kept_session_ids`, `native_descendant_count` and each native batch. Use `--cindy-root` and `--cindy-db` when there are multiple databases. An empty selection returns `complete` and `modified=false`. For a ready plan, verify authorization and closure before applying.

```powershell
ratel delete apply --operation-id $p.operation_id --plan $p.plan_path --authorized-plan-sha256 $p.plan_sha256 --clients-closed --progress --json
ratel operation verify --operation-id $p.operation_id --plan $p.plan_path --progress --json
```

With approved scope and closed clients, `ratel delete run --client cindy --cindy-automation-keep 1 --clients-closed --progress --json` also verifies each Codex parent/child closure by account, then removes the exact active/archived old frontend sessions and messages, and finally the associated runs and latest-run projection. Every stage rechecks the original evidence. Preserve the plan to establish retained chat ownership even after the run link disappears. Unfinished runs, uncertain ownership, shared histories and unsupported or remote native bindings block. On interruption use the original `operation status` and `operation verify`. Never replay an unknown deletion.

<a id="仅清理指定运行记录"></a>

### Selecting individual run rows

For explicit run-only requests, select exact
`--record-id schedule-run:<full-run-id>` values. This uses the independent
`delete_schedule_run` family; project scopes and ID prefixes never select run
history. It deletes terminal `schedule_runs` rows and maintains the supported
`schedule_session_latest_runs` dependencies. Task definitions and conversations
are preserved. Deleting conversations alone only clears their run references.
The writer requires the probed schedule schema and complete trigger definitions,
closed owning clients, unchanged metadata, exact row counts and verification.
Unknown schemas remain inventory-only. Interrupted verification keeps a temporary
rollback copy; `operation verify` removes it only after proving the frozen
before/after state. Evidence contains IDs, statuses, timestamps and hashes, never
prompts, error text, hook output or run results.

## Official Desktop inventory and completion

Select the official native `CODEX_HOME` explicitly when the caller itself runs
inside Cindy. To examine the independent roots that prevent native cleanup
on Windows, use the same project or record selectors as the inventory.

```powershell
ratel records --client native --engine codex --codex-home '<official home>' --project '<project>' --inspect-clients --progress --json
```

The top-level result describes the inventory. The optional `native_evidence`
reports the physical home and database identities, SQLite presence, rollout
count, strictly qualified missing Guardians and title-line counts by selected
UUID. Require `title_index_verified` and compare `title_index_fingerprint`
across inventories. This covers the physical file and its contents, including
retained lines. The observation does not freeze the files.

For up to 256 distinct IDs, review the following even when the planner
stops at independent source discovery.

* Require `schema_checked`, no `family_issues` and agreement on
  `families_verified` and `family_members_verified`. The family check uses
  the planner's explicit closure and locator rules. `guardian_leaf_requests`
  counts additional leaf requests outside a spawn cascade. It excludes
  isolated index-only Guardians. No provider call has been made.
* `desktop_sql` checks catalog relations and protected databases on private
  snapshots. Inspect `status` and any `issue`. A successful check covers only
  these fields. Full settings image validation remains a planning step.
* `desktop_bindings` compares native creator pairs with reciprocal local
  client bindings in each JSON and SQLite generation. Check conflicts,
  missing catalog bindings, sidecars and any issue. A half pair in one
  generation cannot complete a pair in another. A reused alias in the
  same owner scope blocks planning, even in a backup.

Inspect `frontend_protection` separately. Its targets are the selected
native UUIDs (up to 4096). Its
observations do not change eligibility, the inventory snapshot or any plan.
For an official Windows Home the process check also evaluates competing
Codex instances. The observed Home, SQLite routing and physical paths must
show independence. Ambiguous overrides and unreadable routing remain
blockers. Cindy, Paseo and T3 delegate to provider processes. Check their
automatic recovery inputs separately. A snapshot cannot exclude future
writers. Inspection never closes clients.

| Protected source | Metadata checked on request | Remaining uncertainty |
| --- | --- | --- |
| Paseo profile | Agent handles, workspace and agent claims, daemon module versions, queue and timeline counts, structured provider switches | Other recovery stores, payloads, schedules and pending requests |
| T3 profile | Schema and recovery table counts, legacy stream type, provider thread IDs, resume cursors, import locators and v2 context transfers | Imported files, backups and unrecognized restoration paths |
| Cindy profile | SDK and native IDs, agent switches, database owner namespace, backup and current locations, dedicated catalog, rollout locators and spawn edges | Other namespaces, historical ownership, missing files and device mappings |
| Paseo and T3 desktop profiles, each separately | Logical IndexedDB keys, recognized structured reference fields, recovery metadata and external file counts | Unclassified strings, unsupported values, binary keys, external content and other stores |

SQLite queries run against private copies including committed WAL data. For
IndexedDB, set `LARJ_NODE` to a trusted, absolute `node.exe` path (Node 18 or
later). The helper receives a private LevelDB copy and the selected IDs.
Missing runtimes, unreadable stores and unsupported layouts leave the
affected check unavailable. No client runtime is launched.

The T3 and Cindy probes check known native handle columns in ordinary
tables. The Cindy location check compares both the history and SQLite
directories with the selected physical home. A location can point to two
different directories. An unavailable directory remains unverified. A
location outside the selected home never cancels a matching thread ID.
`session_catalog_matches` counts distinct local owner/ID pairs with a
matching location, dedicated row and file. Count unmatched locations
separately. The probe never opens an arbitrary database named by a location
index. It does not infer that an unmatched locator is obsolete.

The IndexedDB probe checks recovery metadata and logical records on the
same copy. It projects only selected identifiers from supported Blink/V8
objects, arrays and embedded JSON, including Snappy-compressed values.
`projected_values` counts records whose supported structure was traversed.
`opaque_values` counts all remaining records. It includes `opaque_strings`
and `unsupported_values`, including values with nonempty Blink trailers.
Structured tool calls can expose named native handles. The probe skips
conversation fields and does not search arbitrary strings for UUIDs.
Duplicate or malformed recovery fields can invalidate a projection.
`incomplete_counts` on a failed probe cannot establish absence. It compares the external blob
tree before and after inspection without opening payloads. An empty tree
and a successful recovery check alone cannot establish reference coverage.

`matched_fields` groups the observed handle sources by selected UUID when
there are hits. A backup, location index, provider cursor or UI map can
supply a candidate. None establishes historical ownership on its own.
`absent_count` and `guardable_count` refer to the independent directory
review only. They do not prove closure or acquisition of a lease.

`candidate_found` requires an ownership review. Preserve the target and
its dependent group while ownership or a relevant write path is unresolved.
`no_match_in_checked_fields` covers only the listed fields and the time of
observation. `unknown` does not exclude a reference. The `sources` array lists unresolved risks. The separate
`retained_sources` array shows qualified independent paths and roles. Neither
array grants permission to delete anything in those profiles.

For Paseo, the diagnostic joins IndexedDB origin, database, version, store,
index names and key shape. It counts recognized replica keys separately
for v1 and v2. This does not qualify the row payload or allow a schema
upgrade. Plugin bundles with a matching UTF-8 SHA-256 remain opaque.
T3's cloud key trailer identifies a required interface. An enclosing
object remains unsupported, including any sibling fields. The helper
never executes a bundle or deserializes a key.

T3's connection catalog can contain credentials and retained copies of
damaged entries. The probe counts its records without projecting keys or
traversing values. Within the connection database, only the verified v5
`shell` and `thread` stores without secondary indexes qualify for value
inspection. Browser history, other connection stores and unidentified
values stay opaque. Fewer projected values do not imply fewer recovery
paths. See [the storage contracts](upstream-benchmarks.md#跨客户端恢复边界).

The Local Storage and Session Storage probes replay the bytewise LevelDB
manifest and logs on separate copies. One profile inspection pins its private
Node executable and embedded scripts against replacement after comparing
their contents. Each store still has a fresh copy, helper process and
source comparison. No reference result survives into planning or execution.
Recognized thread maps contribute
candidates only within their product origin. Unresolved counts distinguish
other keys, opaque registries and unsupported layouts. A structured UI
value can still contain a recovery handle.
WebStorage quota counts do not describe the contents of a bucket.
`root_members_stable` compares immediate names, identities, sizes and
modification times during inspection. Stable groups expose
`member_fingerprints` for comparison between inspections. Cindy and
Paseo registry roots separate recognized database and sidecar names
from other entries. For changes during inspection, check
`root_members_issue` and any `changed_member_groups`. The immediate
membership hashes cover metadata only. Successful private copies also
contribute separate `sqlite_database`, `sqlite_wal`, `sqlite_shm`,
`sqlite_journal`, `indexeddb`, `local_storage` and `session_storage`
group digests from the verified physical files. `locations` and `creations`
bind the specific files read. A changed digest can reveal an in-place
update with identical counts. Missing groups are unverified. No digest
freezes a subtree.

For a populated source to participate safely, its adapter must account
for every possible restoration reference, freeze the physical store and
sidecars, and exclude competing writes and namespace replacements from
revalidation through commit. The current Desktop transaction cannot do
this for the populated roots above. Leave them in place. A later cleanup
requires a fresh plan for the complete thread families, qualified sources,
confirmed client closure and verification of both native and frontend
results. Apply and verify restore the frozen native store when a plan is
supplied and reject a conflicting explicit home.

Record output contains the Desktop catalog's UI display title when available,
its source, the full stable record ID, parent/descendant IDs and a snapshot ID.
Project and record filters restrict both displayed rows and grouped counts.
Temporary labels such as M14 belong to the inventory that produced them; resolve
them to full IDs before generating an immutable plan. Titles containing known
automatic-review history wrappers are displayed as `Automatic review record`. Other long
display strings are bounded without changing identity fingerprints.

The same official home may contain both `sqlite/codex.db` and the older
`sqlite/codex-dev.db`. Discovery includes both supported catalogs; filename or
modification time never selects one to the exclusion of the other. Local rows
retain their database identity and aggregate into one thread target. A Desktop
cleanup plan binds the complete catalog path set, each catalog revision, exact
local rows and shared JSON references. A new or removed catalog invalidates that
snapshot; unreadable or incompatible known candidates cannot be hidden by a
healthy sibling. Additional catalogs of unproven ownership and linked database
aliases remain blocked.

Desktop residual cleanup deletes each selected local row from every catalog
where it exists and handles shared JSON references once. It preserves other
threads, non-local host rows and the database files. All catalogs and shared
JSON files receive temporary rollback copies before writing. Failure attempts
restoration of every file whose write was attempted and verifies the restored
snapshot. A sibling rejected before writing is not overwritten by rollback;
external drift or incomplete recovery retains its evidence. Separate databases
and JSON do not share one atomic
transaction, so closed-client guards, frozen evidence and final verification
remain required. Single-catalog snapshots retain their existing v1 fingerprints;
dual-catalog snapshots use v2 fingerprints without rewriting persisted plans.

The Windows Desktop plan inspects the nested thread-summary, state, goal,
memory and log databases using private SQLite replicas including their WALs.
A selected ID in a protected reference column or rollout filename blocks the
plan. Summary keys include both a principal and a host. The plan leases the
protected files and verifies their identities and digests through completion.

For account-scoped Desktop settings, the Windows writer reads the selected
thread's historical creator user and account from the native index. It matches
their Desktop scope hash and requires a unique reciprocal local client binding
before removing thread permissions, descriptions, activity times or capability
flags. Pending project assignments must also match the selected local host.
A reference owned by another account or host blocks the plan. Unchanged SQLite
settings rows retain their original values.

The Windows Desktop planner reports each unresolved directory and
`source_kind` in a separate blocker. A plan blocked at
`preflight_stage=frontend_protection` may have stopped before reading the
Desktop images, native family or executable. Check the inventory separately.
A successful preliminary review grants nothing. The writer must repeat the
review, bind the path set and revalidate it under lease.
An unavailable or replaced executable before dispatch yields
`native_runtime_mismatch`. Started operations retain their original
journal query route after an upgrade. [Status and recovery](#output)

`frontend_path_unverified` indicates missing access or physical evidence.
`frontend_store_unqualified` groups unresolved roles, historical ownership,
possible restoration and exclusion failures. When present, `risk` narrows
the reason. Compare it with the other preflight evidence. A zero count in a filtered inventory
does not establish either condition. Closing the client alone cannot qualify
an unsupported registry, recovery database or IndexedDB replica.

The joint Desktop writer reserves absent paths through commit. With a separate
`sqlite` directory, it can also bind an empty independent directory or the
default roaming `Cindy` directory containing only the shared skill locks,
system skills and worktree recycle journals. It freezes directory membership,
checks the original physical identities again under lease and journals the
directory and parent timestamps. A different path set, replacement directory
or unexpected entry blocks dispatch. A JSON-only Desktop has no separate
pre-dispatch journal for these leases and still requires absent sources.

With a separate catalog directory, every discovered source can exist
if its entire layout qualifies. The plan records each directory and its
parent under `guarded_frontend_directories`. A wholly empty set of storage
directories uses `empty_namespace=true`. For the original layouts below, a profile with multiple members
also binds its role in `siblings_v1`. The transaction freezes every
membership, including each empty sibling, through commit.

| Profile | Storage directories that may be empty | Permitted nonempty member |
| --- | --- | --- |
| Paseo | `agents`, `creations`, `schedules`, `agent-requests`, `agent-timelines` | Workspace-only `creations` with an optional verified `server-id` |
| T3 | `userdata` | At the default root, released owner files or a closed project baseline, including both together |
| Cindy | `codex-accounts` | At the default CindyGlobal root only, a validated migration manifest or closed project catalogs with their backups |
| T3 and Paseo browsers | `IndexedDB`, `Local Storage`, `Session Storage` | One initialized `Session Storage` generation |

Under these original layouts, at most one storage subdirectory per profile may contain data. A conflicting role,
an extra file, a session database or an unrecognized directory blocks
this approval. The plan binds the files
and directory identities under `guarded_frontend_directories`. On readback,
the storage layout restricts the permitted filenames and byte limits
before the transaction can open a member. The writer
checks single-link file identities, streams and digests under read leases,
uses the transaction's directory handles for nested membership and keeps
the leases through frontend commit. Status and recovery recheck the original
physical namespace. Unknown layouts remain blocked.

The `creations` directory in an independent Paseo root may qualify with
up to 32 completed workspace receipts and their matching claims. The
limited directory descriptor must carry no Agent, scripts or opaque
extensions. Each receipt and claim must be at most 1 MiB and match the
expected key, identity, digest and role. The frozen `layout_v1` value
`paseo_workspace_receipts` requires the same full check under lease
and on cold verification. A workspace that also provisions an Agent
still blocks. The `paseo_workspace_daemon` layout additionally binds the
root's generated server identity (nine bytes encoded as twelve base64url
characters after `srv_` and terminated by LF). The ID proves neither
ownership nor an empty daemon. All other admitted directories must be
empty under lease. No claim, receipt or independent profile is deleted.

The `t3_project_baselines` layout binds a closed `statev2.sqlite` of at
most 4 MiB. Its complete DDL, migration ledger and integrity must verify.
One to 4096 project rows must each match exactly one server-generated
baseline, without scripts, model overrides or unrecognized fields. Every
other recovery store must be empty. Session authentication, pairing,
connect-device and projection metadata tables have no thread replay
consumer and need no value projection. An empty owner database may have an
inert journal sector. Any state sidecar, backup, extra file, pending
workflow, import, provider or thread history blocks this layout.
This check grants no T3 write capability.

The `cindy_project_catalogs` layout accepts at most ten immediate entries
including the optional empty account directory. Each active database and
matching backup must independently satisfy the [Cindy project-only check](cindy-storage-contract.md)
within 4 MiB. A display alias can spell a selected UUID. It never
authorizes changing that alias. Even a display-only change invalidates
the original file digest.

For a T3 or Paseo browser root with data only in `Session Storage`, the
`chromium_session_bootstrap` layout accepts one initialized LevelDB
generation. The pointer must select the comparator snapshot and log
edit, and the first write must be the Chromium version key alone.
An empty lock may accompany them. With that lock, `LOG` and optionally
`LOG.old` may contain only the three reopen notices for that directory,
manifest and numbered log. Each file is limited to 16 KiB. The writer
checks the complete byte images and holds every member. Any other record, log, table,
subdirectory or opaque file requires separate evidence. The read-only
Node projection cannot grant this exception.

**Independent business profiles on Windows.** For recognized default
profiles the approval boundary follows the path that could affect the
selected Home. Narrow metadata-only layouts above retain their own rules.
The same selection is evaluated during inventory, planning, revalidation
under lease, and cold verification. Compare reports for the same UUID set.
A risk on one group can be absent from another.

| Consumer | What matters for official deletion |
| --- | --- |
| Cindy | Check private Home separation, selected SDK IDs, owner location files, actual rollouts and SQLite repair destinations. An unbound active SDK record can trigger external lookup. See [Cindy history](cindy-storage-contract.md#independent-history-during-official-desktop-deletion). |
| T3 | Check provider sessions, runtime cursors, launch workflows, imports, pending scripts and server ownership. Inspect committed SQLite state on a private copy. Freeze the observed database and sidecars. |
| Paseo | Check startup settings, workspace completion, agent registrations, requests, timelines, schedules and managed processes. |
| Browser replicas | Pin the physical root. Check background dispatch names and the receiving service. An independent UI copy can survive or display a stale reference. |

`consumer_v3` covers selected routes and replica identities. Service inputs
use `profile_v2` with physical identities and file hashes. Unrelated
logs, update files and ordinary caches in recognized business profiles
do not require a file-by-file classification. A new service executable
path, overlapping store or unresolved recovery input requires review.
See [ownership and recovery](native-desktop-boundary.md).

The Windows native writer supports titled records in `session_index.jsonl`.
One operation selects one complete native family by UUID. The plan binds the
index file identity, original digest, selected line count and expected digest
of the retained lines in their original order. Codex performs the deletion.
Apply checks the original index before dispatch, and both apply and recovery
verify the resulting index. A changed retained line prevents completion.

An explicitly selected index-only Guardian can qualify independently when its
structured SQLite source is exactly `{"subagent":{"other":"guardian"}}`, it
has no known parent or children, and its canonical missing rollout path
belongs exclusively to that UUID. The operation counts zero rollout files
for that record. Desktop catalog and process checks still apply.

The lineage graph combines native spawn edges, structured source metadata and
top-level `parent_thread_id`/`thread_source` fields. Conflicting parents, roles
and cycles block deletion. An explicitly selected guardian whose parent is
absent but still named in its rollout remains outside the Windows native family
writer. That case differs from an isolated index-only Guardian with no recorded
parent.

The original and retained record digests cover physical spawn edges and their
status even for a single unrelated target. Earlier singleton plans whose
digests omitted existing edges cannot establish the stronger postcondition.
Keep their evidence. Replan unstarted work and investigate uncertain attempts
under the original ID. Plans prepared together describe one generation. After
one group changes the store, review the exact remaining groups again against
the new retained set before considering another approval.

`Guardian review` records are Codex's automatic approval reviewers: when Codex
reviews an action instead of asking the user, it starts a subagent whose
source is `{"subagent":{"other":"guardian"}}` (`thread_source` `subagent` or
`guardian_review`). The rollout names the parent; there is no
`thread_spawn_edges` row. Codex `thread/delete` cascades only through spawn
edges, so deleting the parent alone leaves these children as orphans.
For explicit native UUID selections, an `open` or `completed` edge must match
both index and rollout spawn sources. Apply still checks client closure.
An unlinked child requires the exact Guardian discriminator in both sources,
one top-level rollout parent inside the selection and no children of its own.
The parent plan binds the extra requests in `thread_delete_requests`, with
Guardian leaves in UUID order before the root. Spawn-linked descendants stay
with the provider cascade. After each extra request the writer verifies the
exact remaining rows, edges, rollouts and title index before continuing.
An interruption or ambiguous reply stops the family and retains frontend
references. Follow the [operation contract](agent-operation-contract.md)
for status and verification under the original ID. Never replay the request.
For a flat Guardian family a confirmed prefix may settle as
`completed_with_residuals` only when the ordered checkpoints, surviving
family, selected and retained digests, title outcome and rolled-back
Desktop image agree. The child result records `verified_guardian_prefix`
and `remaining_thread_ids`. Review a new plan for the remaining complete
tree only after both original batches settle. Preserve cumulative mutations.

`delete apply` executes one immutable operation. Native `delete run` may create
fresh plans for supported Desktop residuals within the original frozen record
set, up to three rounds. It never resends an unknown native delete. Each round
has a new operation ID/hash; the run receipt retains every round and verifies
the entire original scope. Partial native results remain residuals, and exact
global-state references count even when the Desktop catalog row is gone.
An empty scan proves completion only for the exact successfully scanned store;
frontend databases additionally require the matching discovery family.

For a full explicit native thread ID, planning also probes exact JSON UI
references when both the native record and Desktop catalog row are absent.
These use `remove_desktop_state` with zero catalog rows and the same frozen
state fingerprints, closed-client guard, rollback and verification. A compatible
Desktop database is still required. Prefix, project and all-projects selectors
do not discover these catalog-free references; verification checks every frozen
descendant ID even if ordinary `records` output no longer lists it.

### Independent offline review of a frozen native CSV

Use PowerShell 7.2+ outside all owning clients, in the authoritative checkout.
The read-only review functions live in `tools/native-review.ps1` in the source checkout.
Run `tests/native-review.ps1` there for isolated checks with synthetic objects. Keep
the approved CSV and its independently recorded SHA-256 private. The input
columns are `project`, `record_id`, `lineage`, `parent_ids`,
`named_session_index_entry`, `rollout_count_in_native_dirs` and
`desktop_reference_count`. Use distinct project basenames and exact absolute
paths. These functions check the original, intact selection only.
`Get-RatelReviewedFamily` compares the native schema result, complete
per-ID evidence, title fingerprint format and verified family and member
counts with the independently reconstructed CSV trees. An incomplete
native review or any family issue stops grouping. The title fingerprint
itself must also agree across the before and after inspections.

**Reviewing early refusals.** A Desktop `delete plan` can stop at
`preflight_stage=frontend_protection` before reading the native family.
For an expected refusal (exit 3), use
`Assert-RatelReviewedRefusal $plan $inventory $family.Members $officialHome $binary $binaryIdentity`.
Use the same reviewed executable identity throughout the series and
check the installed and resolved binary hashes separately. The function
requires zero action and batch counts, no operation ID and no mutation.
Counts must be integers. Any plan hash, plan path, native child plan,
action list or batch list conflicts with this early refusal.
It checks `request_evidence` against the exact group (SHA-256 over sorted
canonical UUIDs joined by LF without a trailing LF), home, database,
executable and each occupied blocker. `frontend_scope_sha256` also
binds discovered roles, configuration overrides, absent paths and the
guardable directory evidence. It does not cover the contents of blocked
stores. Compare unfiltered snapshot IDs before and after the series.
Use `Assert-RatelReviewUnchanged $inventory $finalInventory` on the two
selected `--inspect-clients` responses from the same binary. A mismatch
stops review and names the first affected source and changed fields when
available. Two reports with the same internal membership drift also fail.
Stable reports cannot exclude a concurrent writer.
Never use a request digest as an approved plan hash.

1. Resolve the official home and current standalone target again. Check
   the installed executable against the resolved binary, then compare the
   physical home, database, executable and selected project's identity
   evidence with the review. Set `RATEL_CHECKOUT` to the current checkout
   and `LARJ_NODE` to a trusted absolute Node executable. Supply `$ratel`,
   `$officialHome`, `$binary`, `$projects`, `$csvPath` and `$approvedDigest`
   from this review. Run an unfiltered inventory as a separate baseline.
2. Select only the CSV's full UUIDs. Use ordinary drive paths in
   `$projects` to check project membership. Later arrivals, including ones
   in those projects, belong to the retained set. Compare the counts from
   both inventories before and after review. Keep the inventories private.

```powershell
$ErrorActionPreference = 'Stop'
. ./tools/native-review.ps1
$rows = @(Read-RatelReviewedRows $csvPath $approvedDigest)
$filter = foreach ($row in $rows) { '--record-id'; $row.record_id }
$common = @('--client','native','--engine','codex','--codex-home',$officialHome,'--progress','--json')
$full = & $ratel records @common | ConvertFrom-Json -Depth 100
if ($LASTEXITCODE -ne 0) { throw 'Full inventory failed' }
$inventory = & $ratel records @common @filter --inspect-clients | ConvertFrom-Json -Depth 100
if ($LASTEXITCODE -ne 0) { throw 'Inventory failed' }
$scope = Get-RatelReviewedScope $rows $full $inventory $officialHome
$families = @(Get-RatelReviewedFamily $rows $inventory $projects $officialHome)
$ids = foreach ($uuid in $families[0].Members) { '--record-id'; $uuid }
$plan = & $ratel delete plan @common --codex-bin $binary @ids | ConvertFrom-Json -Depth 100
if ($LASTEXITCODE -ne 0 -or $plan.goal_status -ne 'ready' -or $plan.blockers.Count) {
    throw 'Unqualified plan'
}
```

3. Stop before apply unless the real Windows closure check succeeds,
   the sources are all qualified and the complete plan, hash, runtime,
   actions, child batches and physical evidence match the authorization.
   Use the [operation contract](agent-operation-contract.md). In an
   independently confirmed offline session only, the operator can use
   `delete apply --operation-id <id> --plan <path> --authorized-plan-sha256 <hash> --clients-closed --progress --json`.
   Never schedule it. Preserve each ID, path and hash before dispatch.
4. Use `operation status` and `operation verify` with that same
   `--operation-id` and `--plan`, plus `--progress --json`. Stop on
   partial, unknown, drift or an unresolved lock. Do not repeat apply.
   Require verified native and Desktop completion, re-inventory the full
   home, compare retained IDs, ownership, relations and title counts,
   and check the frozen keeper verification. Only subtract complete
   families whose original receipts prove completion from the in-memory
   review rows. Never edit the CSV. Repeat the family comparison on the
   remaining rows with a fresh inventory and plan only the next family.
   Rebuild the ID filter from those remaining rows. Never accept a new
   UUID automatically.

## Legacy commands

The older `agent doctor/plan/apply/status/verify` commands remain available
for integrations that need one exact `CODEX_HOME` and one mutation family.
They retain their one-store plan hash and explicit client-closed acknowledgement
requirements. They are not a fallback for `delete plan/apply/run`. If the
installed `OperationCoordinator` is unavailable, the new command returns
`operation_api_unavailable` and performs no write.

Legacy agent v1 plans cannot freeze Orca protection locators. New plans and
unattempted applies that discover them return `missing_guard_source_evidence`
and direct callers to the high-level operation surface. Existing agent status/verify
remain read-only, and unknown apply is still refused before scanning guards.
