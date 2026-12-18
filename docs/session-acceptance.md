# Session cleanup evidence

The dated runs and Python commands below are historical comparison evidence on the local `python-dev` branch. For the Go release use `go test -count=1 -parallel=2 -p=1 ./...` on Windows and the [joint-operation acceptance matrix](go-migration-roadmap.md#离线联合删除的实施与验收). A previous client run cannot qualify a newer storage layout.

Match a result to its frontend, engine, operation, platform and store. A plan
marked `ready` describes a qualified scope. A verified deletion also requires
the child results and a fresh read of the selected stores. Opening the
surviving conversation in the desktop client is a separate check.

## Paired-session tests

The 2026-12-09 tests ran on Windows 11 x64, build 26300. Each starts with two
engine records, A and B, and two synthetic Cindy rows with the same title and
working directory. The plan names only A's
frontend and native IDs. A new coordinator applies and verifies the frozen
plan. A new database connection checks the exact remaining frontend row and
message. A new engine process tries both native records. The test also compares
B's transcript byte for byte.

| Frontend and platform | Engine tested | Selected operation | Highest reproduced evidence |
| --- | --- | --- | --- |
| Cindy SQLite fixture, Windows x64 | Codex CLI 0.174.0 | Active A, native and frontend deletion | Actual app-server opened both records, deleted A, then rejected A and read B in fresh processes. A was absent from the final list. |
| Cindy SQLite fixture, Windows x64 | Claude Code 2.1.337 | Active A, exact frontend/native pair | Ratel deleted the approved transcript on disk. Fresh Claude CLI processes accepted B for resume and rejected A as missing. No model turn was sent. |
| Cindy SQLite fixture, Windows x64 | Pi 1.8.0 | Soft-deleted A with a retained native transcript | Actual Pi exported A and B before deletion, then exported only B after deletion. A live Cindy reference blocks the ordinary native writer. |
| Cindy desktop 0.1.168, packaged database smoke, schema 176 | Codex CLI 0.174.0 | Active A, exact native and frontend pair | A fresh Cindy process saw 2 sessions and 2 messages before cleanup, then 1 session and 1 message. The exact remaining IDs were B's. Fresh Codex processes could only reopen B. |
| Cindy desktop 0.1.168, packaged database smoke, schema 176 | Claude Code 2.1.337 | Active A, exact native and frontend pair | Cindy reported 2 sessions and 2 messages, then 1 of each. A fresh Claude process rejected A and accepted B. |
| Cindy desktop 0.1.168, packaged database smoke, schema 176 | Pi 1.8.0 | Soft-delete A through the real trigger, then remove its tombstone and explicitly selected native file | The trigger cleared A's frontend message and pointer. Cindy subsequently reported 2 sessions and 1 message, then 1 of each after Ratel applied the selection. Only B remained exportable. |
| Cindy desktop 0.1.168, Windows x64 | Codex, Claude, Pi | Open the signed-in desktop UI after deleting A and read B | Unverified. The isolated packaged smoke command opens the product database and exits before starting the authenticated renderer. |
| Cindy on other platforms or releases | Codex, Claude, Pi | Desktop reopen | Unverified for these combinations. |

The fixture uses a fresh editable registration for coordination and disposable
home directories. Codex runs in a Windows job. The Windows client census is
enabled. The harness accepts an absolute executable path for each selected
runtime and creates a new profile. With `--cindy-binary`, it checks the
qualified executable and packaged application digests, runs the real database
migrations, and uses a unique synthetic account and Windows user-data directory.

```powershell
$env:PYTHONPATH = (Resolve-Path src).Path
python -m tests.cindy_native_acceptance codex --binary (Get-Command codex.exe).Source
python -m tests.cindy_native_acceptance claude --binary (Get-Command claude.exe).Source
python -m tests.cindy_native_acceptance pi --binary '<absolute-path-to-pi.exe>'
```

Append `--cindy-binary '<absolute-path-to-qualified-Cindy.exe>'` to any of
these commands to test the packaged database reopen as well.

## Selection, failures and recovery

| Operation and fixture | Required outcome | Reproduction |
| --- | --- | --- |
| Cindy/Codex selection with two account homes containing the same ID | Only the selected physical store can change. A later account switch invalidates the old selection. | `tests.test_cindy_codex_accounts`, `tests.test_cindy_codex_operations` |
| Cindy/Claude and Cindy/Pi across profiles or projects | Retain other live frontend references. A project name shared by different paths is ambiguous. | `tests.test_client_inventory`, `tests.test_cindy_references` |
| New frontend reference, unsupported trigger, or unqualified foreign-key cascade | Block before the native request when the plan can already see the conflict. Recheck frontend evidence inside its write transaction. | `tests.test_cindy_schema`, `tests.test_frontend_session_cleanup`, `tests.test_cindy_codex_operations` |
| Generated column on sessions, messages or a written child table | Block the unqualified layout. Changing the schema between preflight and the write transaction preserves both selected and unselected rows. | `tests.test_cindy_schema` |
| Native completion followed by a frontend failure | Retain the frontend and report the remaining batch. A fresh coordinator can skip a proven complete child. | `tests.test_cindy_operation_recovery`, `tests.test_cindy_codex_operations` |
| Disconnection during a native request | Report the unresolved outcome. Status and verification use the original operation. A repeated apply cannot dispatch that deletion again. | `tests.test_cindy_codex_operations.CindyCodexOperationTests.test_unknown_native_never_retries_or_clears_frontend` |

## Other clients and operations

Each row identifies the evidence reproduced on Windows x64 in this run.
Version numbers identify the documented product or fixture layout. A storage
test uses a disposable database, filesystem or simulated transport. An
installed-engine result requires a separate process reading the surviving
native record. A desktop UI result also requires opening that record in the
actual frontend. Separate platforms and versions need their own evidence.

| Frontend and format | Engine and operation | Evidence and remaining boundary |
| --- | --- | --- |
| Paseo registry, 0.17.4 and legacy layouts | Codex, Claude, Pi. Discover bindings, plan native dependencies and remove selected agent snapshots | Isolated registry and Windows cold apply/verify. Tests exercise ownership, drift, another agent's creation receipts, interrupted file deletion and unknown fields. Discovery (`python-dev:tests/test_paseo_discovery.py`) · Cleanup (`python-dev:tests/test_paseo_fullflow.py`) |
| Installed Paseo 0.20.2 daemon on an isolated loopback profile | Codex, Claude, Pi and Antigravity registrations. Frontend-only deletion | The official daemon removed four approved registrations through its RPC. Another agent with a misleading title, the Codex store and all native sentinels survived. A separate Electron 44.2.0 test cold-opened a disposable desktop IndexedDB and verified keeper rows, external payloads and shared drafts. Opening a surviving conversation in the signed-in Paseo UI remains unverified. Daemon acceptance (`python-dev:tests/test_paseo_daemon_delete.py`) · Physical desktop storage (`python-dev:tests/test_paseo_desktop.py`) |
| T3 Code statev2, including 0.1.13 nightly layouts | Codex, Claude, Pi. Inspect recovery handles, remove an approved frontend row or a bound native record and its frontend | Isolated SQLite and filesystem. Tests recover from an interrupted native step, preserve other Claude transcripts and verify Pi's exact path. The product runtime suite is separately opt-in. Discovery (`python-dev:tests/test_t3code_discovery.py`) · Cleanup (`python-dev:tests/test_t3code_fullflow.py`) · Runtime acceptance (`python-dev:tests/test_t3code_runtime_acceptance.py`) |
| Standalone Antigravity, T3 or Paseo with an Antigravity CLI binding | Installed agy 1.5.27. Resolve a native binding, delete a selected session and reopen the survivor | Fresh ACP processes verified the native result for standalone and both fixture frontends. The separate T3 managed ACP distribution and either authenticated frontend UI remain unverified here. Storage tests (`python-dev:tests/test_t3code_fullflow.py`) · Installed-runtime tests (`python-dev:tests/test_t3code_runtime_acceptance.py`) |
| Orca 1.4.277, domain v2 or journal v4 | Codex. Inspect handles, qualify native cascade, remove approved frontend copies | Windows fixtures verified the selected chain, native absence, frontend cleanup and interrupted verification. Installed Codex qualification for Orca depends on its own approved binary and startup side effects. The Cindy/Codex result above cannot establish that qualification. Storage tests (`python-dev:tests/test_orca_fullflow.py`) · Binary acceptance (`python-dev:tests/orca_binary_acceptance.py`) |
| Orca 1.4.277, structured sessions | Claude. Inspect runtime account, lease, cursor and the paired-host copy | The new matrix contains no actual Claude/Orca paired-host or signed-in UI reopen. The adapter reference specifies the supported evidence for a single account and linear cursor. Other providers have inventory evidence only. [Adapter](adapters.md#orca-qualified-native-deletion) |
| Herdr 0.9.5, persisted layout v3 | Codex, Claude, Pi. Discover pane/restore references and clean only explicitly bound Windows stores | Isolated bindings, held-runtime conflict, changed recovery copy, stale tickets and cold verification exercised. Pi and Claude used Ratel's actual typed file writers with fixture data. Without a binding, the persisted/live views provide reference inventory. Tests (`python-dev:tests/test_herdr_fullflow.py`) · Runtime recipe (`python-dev:tests/herdr_fullflow_acceptance.py`) |
| WorkBuddy 5.6.2 local schema | WorkBuddy. List and remove a terminal local session or an orphan pinned ID | Isolated SQLite, artifacts and UI references. Exact ID, shared-store protection and unrecognized metadata have coverage. Reopening the installed WorkBuddy client remains unverified. Tests (`python-dev:tests/test_workbuddy.py`) |
| Qwen Office CN 1.2.5 | QwenWork. List a chat, then remove approved SDK and profile batches | Isolated schema and cold execution. Other profiles sharing a native UUID, conflicting roots, a running client and interrupted SDK completion are covered. Opening the surviving chat in the product UI remains unverified. Inventory (`python-dev:tests/test_office_store.py`) · Cleanup (`python-dev:tests/test_office_operations.py`) |
| Standalone native store, no frontend | Codex. Inventory, freeze parent/child scope, delete native history, verify or recover | Isolated SQLite and rollout fixtures cover multiple projects, parent-only records, interrupted child-first changes and reappearing parents. Actual app-server open/list/delete with Codex 0.174.0 was separately exercised by the Cindy A/B test. Native workflow (`python-dev:tests/test_native_workflow_regressions.py`) |
| Standalone native store, no frontend | Claude and Pi. Resolve a manifest or exact JSONL, delete selected records and reopen engine | Actual 2.1.337 resume and 1.8.0 export are verified for the Cindy-paired scenarios above. These checks provide engine evidence for those paths. Frontend-free CLI selection was not rerun with the installed binaries. Engine acceptance (`python-dev:tests/cindy_native_acceptance.py`) |
| Unrecognized backend, ownership or schema | Inventory where the adapter can read metadata | Individual write operations remain blocked until their exact storage, owner and recovery semantics are qualified. [Adapter reference](adapters.md) · [Operation contract](operation-cli.md) |

Run the storage groups from the repository root.

```powershell
python -m unittest tests.test_native_workflow_regressions tests.test_workbuddy tests.test_office_store tests.test_orca_integration tests.test_herdr_fullflow tests.test_paseo_discovery tests.test_t3code_discovery -v
python -m unittest tests.test_office_operations tests.test_orca_fullflow tests.test_paseo_fullflow tests.test_t3code_fullflow -v
```

For installed-runtime replays on Windows, use a short disposable temporary
directory. The Paseo daemon suite accepts `LARJ_PASEO_BUNDLE_ACCEPTANCE=1`.
Set `LARJ_AGY_CLI_ACCEPTANCE=1` and `LARJ_AGY_CLI_BINARY` to the approved
absolute executable for Antigravity. Desktop IndexedDB tests use the
hash-verified Electron distribution designated by `LARJ_PASEO_ELECTRON_RUNTIME`.
