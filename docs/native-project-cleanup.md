# Native local-environment registration cleanup

ChatGPT Desktop's local Environments page can retain a project after its root
directory and native project have disappeared. The `native` client now exposes
these registrations through `records` and the existing high-level operation
protocol. This is a separate `delete_native_project` mutation family; no
`thread/delete` request is sent and no cloud project is deleted.

## Selection and evidence

Use the explicit official Home. In the Windows Go CLI, `records` returns a
separate `local_environments` array. A supported entry has one absolute
local root and a full project UUID. Multi-root and unknown registrations
remain in place. Select exactly one project ID without an engine or binary.
Names, project paths and bulk selectors cannot authorize this operation.

The main global state and its existing backup must agree on the registration,
root and local host mapping. The root must be absent under a verified parent.
Ratel checks `threads`, `projects` and `project_roots` for the legacy and
mapped IDs, path and descendant working directories. A thread ID collision
also blocks. Clear authorized sessions separately first. The provider retains
`project_idempotency_keys` after project deletion.

## Local changes

The plan binds the registration, local mapping, physical Home, native database
identity, Desktop directories and complete before and after file images.
It removes the exact `local-projects` entry and recognized local selection,
order, expansion, composer and new-task mappings. Owner-specific settings in
existing SQLite stores use the same rules. For an absent thread only, its
writable-root list may lose the exact missing directory. Other paths stay.
Prompt history and descriptions are opaque. Unclassified structural references
block the edit. The operation sends no thread request and performs no cloud sync.

## Apply and recovery

Review the path and action in the plan. Confirm the affected writers are
closed before applying. One transaction binds the JSON and settings changes
to the journal checkpoint. JSON formatting can change. A concurrent change,
link, replaced database, reappearing root or active owner invalidates approval.
Check each result immediately, before making another change to the same
Desktop files. Later actions can invalidate the exact image comparison.
Query the same operation after an interruption. Never repeat an uncertain apply.

## Usage

```powershell
ratel records --client native --engine codex --codex-home $officialHome --json
ratel delete plan --client native --codex-home $officialHome --record-id $projectId --json
ratel delete apply --operation-id $op --authorized-plan-sha256 $hash --clients-closed --json
ratel operation status --operation-id $op --json
ratel operation verify --operation-id $op --json
```
