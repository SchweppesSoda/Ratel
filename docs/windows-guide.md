# Ratel 0.1.0 for Windows x64

Verify the SHA-256 of `ratel-0.1.0-windows-amd64.zip` against `SHA256SUMS` with PowerShell's `Get-FileHash`. Extract the archive into a new directory. Run `.\ratel.exe --version` there and check for `0.1.0`. For the examples below, replace `ratel` with the full path of this executable. The archive includes the reference files, license and optional shell shortcuts.

Run `ratel describe --json` to inspect the commands wired into this build. Run `ratel resources --json` to locate the bundled operation contract and management Skills. For storage operations consult the bundled `share/ratel/docs/agent-operation-contract.md` and the current command catalog. References labelled `python-dev` preserve earlier implementation evidence.

To compare disk discovery with the selected Codex runtime, use `ratel skills explain <name> --project <directory> --codex-bin <absolute-program> --codex-home <absolute-home> --json`. Ratel queries `skills/list` for that project. The runtime can initialize system Skills, logs and databases in the selected home. Omitting both runtime options limits discovery to disk. Exit 4 indicates incomplete discovery, a partial listing or an unavailable runtime.

Run the official Skillshare CLI directly for general distribution. Keep one writer per target. Review `skillshare sync -g --dry-run --json` and verify individual results after sync. See `share/ratel/docs/skillshare-integration.md` for Windows links, target naming, supported scopes and recovery.

Check the bundled source with `.\ratel.exe skills audit --repo-root .\share\ratel --json`. For an independent checkout, pass its root instead. Recheck an observed body with `ratel skills doctor --repo-root <repository> --target <adapter> --skill <name> --json`. For an old interrupted deployment, inspect `ratel skills recover <transaction> --repo-root <repository> --json` from the original checkout and state. Review the checkpoints before reconciliation. See `share/ratel/docs/manager-integration.md`.

For a local Codex inventory, run `ratel environment inventory --client codex --json`. Use `--home`, `--appdata`, `--local-appdata` and `--path-value` to inspect an isolated profile. The doctor command reports inconsistent configuration, competing candidates and incomplete observations. It preserves the distinction between an executable on disk and a runtime selected by a client.

For record operations set `RATEL_CHECKOUT` to the absolute authoritative checkout containing the existing `.agent-manager-state`. Read the operation contract before working with any live state. Test upgrades against a disposable state copy. Keep the previous executable and the existing authoritative state together until outstanding operations are reconciled.

## Build and verify

Build from the source directory with Go 1.26 or later. The release builder uses static Go SQLite and sets CGO_ENABLED=0. By default it emits the Windows amd64 ZIP and SHA256SUMS. Choose a fresh output directory for each build.

Use the full path of a writable temporary directory for both `TMP` and `TEMP` in the test shell. Windows can supply an 8.3 alias for a user profile. Store fixtures compare the paths recorded in their synthetic bindings with the canonical paths on disk.

```powershell
$env:CGO_ENABLED = '0'
go mod verify
go test -mod=readonly -count=1 -parallel=2 -p=1 ./...
go vet -mod=readonly ./...
go run -mod=readonly ./tools/ratel-dist -out dist/0.1.0
go run -mod=readonly ./tools/ratel-dist/verify dist/0.1.0 dist/proof
```

Run the optional `go test -tags=integration ./internal/chromium` separately with absolute `LARJ_NODE`, `LARJ_LEVELDB_RUNTIME` and `LARJ_PASEO_ELECTRON_RUNTIME` paths. Use the locked packages in `internal/chromium/assets` and the exact Windows Electron archive matching `paseo_electron.json`. These probes work on temporary stores.

The verifier executes the locally built program in a new proof directory. It checks archive members, resource links, build metadata, command discovery, synthetic Codex inventory and the remote worker protocol. Use it only on a trusted local build.

## Running the CLI

To use a shortcut in one shell, dot-source `shell/ratel.ps1` and call `Enable-RatelShortcut` in PowerShell, or source `shell/ratel.sh` and call `ratel_enable_ra /absolute/path/to/ratel.exe` in Git Bash. Use `Disable-RatelShortcut` or `ratel_disable_ra` to release the shortcut.

The optional desktop selector uses Windows PowerShell and Windows Forms. It lists a single explicitly selected Codex store. Remote operations use the user's OpenSSH client and a Ratel worker on the selected host. Product operations use the confirmed native application or its documented runtime. A requested probe of a Python Skill runtime starts that selected interpreter to report its identity.

Open the selector with `ratel gui --codex-home <directory>`. Use `ratel records --client herdr --herdr-root <directory> --inspect-clients --json` for a read-only view of Herdr's persisted sessions and active protocol 22 endpoint. The result reports which panes could be observed and whether their references match the persisted view. A frontend record can still lack a verified native store.

For Codex cleanup, review the proposed actions and their risk levels before approval. Removing a verified tree requires the root's complete descendant set. A lone unindexed rollout requires explicit high-risk selection. Preserve the original operation ID and approval when reconnecting after an interrupted request. Consult the bundled operation contract and the actual plan for eligibility.

To review missing-rollout index entries, run `ratel agent plan --platform native --codex-home <directory> --codex-bin <absolute-executable> --out <new-plan.json> --json`. The returned summary identifies the operation, its approval hash, and its selected actions. Query that operation later with `ratel agent verify --operation-id <id> --operation-home <original-directory> --json`.

For a legacy `session_index.jsonl` use `ratel agent plan --platform native --codex-home <directory> --out <new-plan.json> --json` and inspect the exported `repair_legacy_index` action. On qualified Windows NTFS stores, `ratel agent apply --plan <new-plan.json> --authorized-plan-sha256 <sha256> --clients-closed --json` removes only the approved lines and preserves the file identity. SQLite sidecars, desktop ownership markers or an active client can prevent execution.

Existing `sessions` and `archived_sessions` trees require a new plan with `approved_directory_metadata`. Review the listed directories whose timestamps NTFS may update even on rollback. The approval binds the membership, file identities and full file contents, including other files and empty folders. After interruption, verify the original operation ID. A directory timestamp change can set `modified` even when the index transaction rolled back. With a retained apply lock, `index_commit_observed` identifies whether the index and observation checkpoint were published together.

After journal compaction, use `ratel agent verify --operation-id <original-id> --operation-home <original-directory> --json`. A new repair receipt retains digests of the approved end state and its physical evidence. If an older receipt lacks those digests, status can report the recorded outcome while fresh verification reports uncertainty and preserves the recorded mutation flags.

To review one indexed Codex conversation tree, run `ratel delete plan --client native --record-id <root-uuid> --codex-home <directory> --codex-bin <absolute-executable> --out <new-plan.json> --json`. Repeat `--record-id` for every descendant. Each child needs a completed spawn edge and matching parent evidence in its index row and rollout. Review all affected UUIDs in the single action. A new child invalidates the approval.

Apply the saved parent with `ratel delete apply --operation-id <id> --plan <new-plan.json> --authorized-plan-sha256 <parent-sha256> --clients-closed --json`. Read the result with `ratel operation verify --operation-id <id> --plan <new-plan.json> --json`. The one-step `delete run` entry accepts the same explicit selection and closure confirmation and records the operation ID in a sibling run receipt.

For a Paseo frontend-only preview, use `ratel delete plan --client paseo --paseo-only --record-id <uuid> --paseo-root <profile> --out <new-plan.json> --json`. Inspect the returned blocker and exported file. Paseo 0.20.2 accepts a UUID for deletion and can delete a replacement registry file at the same path. Ratel records the observed physical identity and blocks dispatch. Use the original operation ID and plan with `operation status` or `operation verify` to inspect a historical attempt.

The Windows offline operation uses `ratel delete plan --client paseo --paseo-bindings <manifest> --engine codex --record-id <uuid> --out <new-plan.json> --json`. It requires a closed registry with one selected entry, an explicit store binding, no native session handle, and no desktop, upload or recovery references. Review the exact file and operation ID in the plan. With the clients closed, `ratel delete apply --operation-id <id> --plan-sha256 <digest> --clients-closed --json` commits the removal and its recovery evidence together on supported NTFS volumes. Recheck that ID after any interruption.

For both Paseo and T3 offline operations, review `approved_directory_metadata`. NTFS can update those directory timestamps during a rollback. Ratel records the original clocks before acquiring the membership lease. An interrupted attempt can therefore report `modified=true` while its goal remains `unknown`. Keep the original ID, lock and journal. Fresh verification checks the paired commit receipts and the approved final state before reporting completion.

For WorkBuddy, start with `ratel maintenance plan --client workbuddy --root <profile> --category logs --older-than-days 30 --plan <new-plan.json> --json`. Review file eligibility, pending crash reports and excluded paths. Each `--discard-diagnostic` names one report relative to the profile. Resetting the processing cursor also requires explicit selection of the cursor and every report, including those already processed. The plan records both affected directories because a rolled-back membership check can update their timestamps. Windows checks active writers twice. A cursor reset commits the selected files and the journal checkpoint in one NTFS transaction.

To review old T3 diagnostics, run `ratel maintenance plan --client t3code --root <profile> --category logs --older-than-days 30 --plan <new-plan.json> --json`. Ratel checks each row of a recognized diagnostic file. Windows apply checks for active writers before and after acquiring file handles. A file containing an unrecognized row stays in the profile.

Use `ratel delete plan --client t3code --t3code-only --t3code-root <profile> --record-id <thread-id> --json` to inspect the current deletion scope. T3 Nightly can include nested subagents and side chats across projects. The server cannot bind its dispatch to the exact set observed in that preview. Ratel reports this blocker and keeps the projection intact. For a historical approval, `operation status` reads recorded outcomes and `operation verify` reports which effects the original evidence can establish.

To trial an upgrade, extract the newer archive into a sibling directory and run it by absolute path against an isolated copy of the authoritative checkout and stores. Identify a pending operation by its original ID, plan and approval hash before replacing an existing executable.

Ratel checks Cindy's stored definitions and dependencies, including migration 0178. It verifies historical accounts and per-thread storage before a joint operation. Removing a session from dated recovery copies requires separate approval. See “Dated recovery copies” in the bundled `share/ratel/docs/cindy-storage-contract.md`.

For a Cindy SSH or shared task stored in one confirmed Windows account database, use `ratel delete plan --client cindy --cindy-controller-only --cindy-root <profile> --cindy-db <database> --record-id <task-id> --out <plan.json> --json`. Inspect the task, associated rows and physical database identity before applying the original hash. This operation removes the selected local controller task. Verification checks the original database, its unselected rows and the recorded journal. An interrupted publish retains its cumulative mutation facts and private backup.

Use `ratel remote records --local --client orca --root <profile> --json` to read an Orca execution host. For controller data, `ratel delete plan --client orca --orca-root <profile> --record-id <id> --orca-controller-only <environment-id> <workspace-id> --json` reports matching local references and retained exports. Orca 1.4.302 accepts whole-workspace cache replacement without an expected generation. Ratel therefore restricts that operation to a preview. Additional SQLite authority or unresolved profile ownership appears in the result.

List the Windows candidates with `ratel records --client workbuddy --workbuddy-root <profile> --json` or `ratel records --client qwenwork --qwenwork-root <profile> --qwenwork-sdk-root <sdk> --json`. Copy the full storage-qualified record key where the same ID occurs in more than one database. Use the same selectors with `delete plan` and check its actions and blockers. Query the original plan with `operation status` and `operation verify`.

WorkBuddy 5.12.3 can restore a missing current session from `%APPDATA%\WorkBuddy\codebuddy-sessions.vscdb`, even when the migration reports missing extension history. A new executable plan binds that location and reserves the missing path during the transaction. An existing migration database keeps the requested deletion at preview. A prior approval without the roaming location can report a completed historical receipt. Fresh verification or re-application of that approval returns `unknown`.

QwenWork CN 2.5.2 has three independent batch roles. `sdk` covers the SDK session files, `native` commits the local chat soft deletion, and `app` updates the Desk bindings. If the last transaction rolls back, the first two batches can be complete while the Desk binding remains accepted. Use the same parent ID and digest to verify and finish the remaining qualified batch. The ZIP includes the Windows application-store matrix in `share/ratel/docs/go-migration-roadmap.md`.

For a bound Herdr pane, run `ratel delete plan --client herdr --herdr-bindings <manifest.json> --engine <engine> --record-id <id> --out <preview.json> --json`. The preview records the native store, runtime, selected panes, other panes and matching history files. Fresh verification detects changes to those observations. A frozen two-batch operation can have a completed frontend journal while its original native directory identity is unavailable for verification. Query both status and verify using the original operation ID.

Use `records --client paseo --paseo-bindings <manifest.json>` or `records --client t3code --t3code-bindings <manifest.json>` to inspect exact offline frontend and native references. The profile's persistent owner, per-record native roots and provider handles must agree. The same selectors on `delete plan` produce a storage-qualified preview. Without an explicit manifest the planner uses the selected client's binding discovery. Use the original plan and ID with `operation status` to read the recorded batch outcomes and `operation verify` to inspect the approved frontend files. A combined native/frontend deletion requires separate proof of each outcome.

For T3 Code Nightly 0.1.16-nightly.20261209.5967, `ratel records --client t3code --t3code-root <profile> --json` reads projected threads, provider references and counts. On Windows, close T3 and use `ratel delete plan --client t3code --t3code-bindings <manifest> --record-id <id> --out <new-plan.json> --json` for either database operation. Supply the exact `profile_root`, `environment_id` and `runtime_binaries`, with empty `native_stores` and `desktop_profiles` arrays. Set `schema_version` to one of the following values.

- `larj.t3code-database-reset.v1` rebuilds the session database. Repeat `--record-id` for every thread in either projection. Active runs, pending settle scripts, shared history and references from retained tasks or workflows block the plan.
- `larj.t3code-orphan-visit-receipts.v1` clears one rejected `thread.visit` receipt per explicitly selected, absent thread. Every selected ID must have exactly one receipt.

Review the row counts, directory timestamp scope and operation ID. Apply with `ratel delete apply --operation-id <id> --authorized-plan-sha256 <digest> --clients-closed --json`. Ratel checks the exclusive owner lock and publishes the main database, its WAL and shared-memory state, and both receipts in one NTFS transaction. After interruption, run `ratel operation verify --operation-id <id> --json` before reopening T3. An unresolved attempt stays under the original ID. The approval covers the T3 database only.

For a retired Antigravity instance, select full thread IDs with a `larj.t3code-antigravity-database.v1` manifest and its exact `provider_instance_id`. The read-only preview checks the disabled instance, managed runtime slots, soft-deleted projections, persisted provider identities and structured historical events. A conflict identifies its source tables. Matching creation history still requires separate proof of terminal, attachment and recovery-source ownership before a partial database cleanup can proceed.

For Paseo profiles using the Antigravity CLI, `ratel environment paseo-cleanup prepare --paseo-root <profile> --json` verifies the launch command, home, application binary and each plugin reference. Add `--out <new-file>` to export a binding. Inspect the resulting stores with `ratel records --client paseo --paseo-bindings <new-file> --json`. Both Paseo and T3 support read-only Antigravity bindings. Recreate the binding after a program, profile or owner change.

On Windows, `maintenance plan --client codex --root <profile> --category runtimes --runtime-review <review.json> --plan <new-plan.json> --json` can approve removal of reviewed, versioned command runners in `.sandbox-bin`. The review classifies the selected and retained helpers and declares the configuration files used for the decision. Use the printed plan digest with `maintenance apply` and retain its operation ID for status and verification. An interrupted operation can report durable changes while its apply lock still requires recovery.

Use `ratel maintenance plan --client cindy --root <shared-system-skills> --category skill-bundles --consumer-root <skills-directory-or-skills.json> --plan <new-plan.json> --json` to review installed bundles. Repeat `--consumer-root` for every independent consumer. Review the selected versions, `execution_supported` and `scope.approved_directory_metadata`. NTFS may change the listed directory timestamps even on rollback. Close Cindy and its consumers, then run `ratel maintenance apply --plan <plan.json> --plan-sha256 <digest> --clients-closed --json`.

Windows holds the producer and consumer trees, missing discovery and writer slots, selectors, manifests and retained files through the commit checkpoint. Use `ratel maintenance verify --root <shared-system-skills> --operation-id <id> --json` after interruption. A retained apply lock leaves the outcome unknown. For a transactional bundle plan, `bundle_commit_observed` reports whether the deletion checkpoint was published. A timestamp change alone can set `modified`. Preserve the original journal and operation ID for recovery.

To inspect a remote native Codex store, use `ratel remote records --ssh-host <host> --client native --root <remote-directory> --json`. Use its owner ID in `remote plan` with the same host and root, an exact `--record-id` and the worker's absolute `--codex-bin`. For a tree, repeat `--record-id` for the root and every descendant. Review the root and the complete list in `native_ids`. The approval binds those IDs, the parent plan, runtime and surviving records. Both endpoints must support the tree request. Pass that approval with the original operation ID and `--clients-closed` to `remote apply`. After a lost reply, use `remote status` and `remote verify` with that ID and approval.

For T3 or Paseo over SSH, check `execution_supported` and `write_blocker` on a ready plan returned by an earlier worker. Online frontend and combined frontend/provider approvals retain their historical status. The Go controller reads the original status before apply or verify. It returns the observed batches and mutation flags when the worker cannot enforce the T3 cascade, Paseo file identity or joint commit order. A separately bound single Pi or Claude provider-only operation continues through its native worker.
