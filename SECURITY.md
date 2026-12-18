# Security and data integrity

Ratel handles local agent metadata and operations that can permanently delete conversation history. Run it under the account that owns the selected stores. Separate confidence in installation, runtime identity, record ownership and front-end lifecycle. A matching user name or source ID is insufficient evidence of ownership.

## Inventory and privacy

Inventory uses metadata from known roots and adapters. A missing, unreadable or unsupported store produces a coverage gap. A path, title, working directory or ID can identify a project or person even when the JSON contains no chat body. Redact these fields before sharing a report. Use synthetic profiles in issue reports and tests. Never send credential files, tokens, private message bodies or production databases.

Use an explicitly identified executable when different installations claim the same home. Start with trusted PATH entries and the official runtime selected by that client. Avoid elevated privileges and executable directories writable by other users. Read-only discovery is separate from consent to start, reconfigure or stop software.

## Selection and authorization

A native record is qualified by engine, physical store and exact ID. A frontend row also needs its own owner, physical database and row identity. Distinct accounts can have the same ID. Duplicated names, projects, process presence and account login alone do not authorize deletion. A Codex root can include children outside its project. Review the entire cascade.

An operation plan binds its targets, store identities, relationships, snapshots and dependencies. Apply requires the reviewed authorization. Recheck immediately before dispatch and under the appropriate storage lock. A replacement file, changed frontend reference, different writer, unknown schema, unqualified link or incomplete scan blocks the affected scope. When an error cannot be attributed to a store, the wider operation may be blocked.

Codex deletion uses the official app-server. Pi removes an exact approved JSONL. Claude uses a manifest of session-specific artifacts. Preserve unrelated configurations, credentials, shared history and manually managed files. Qualify each frontend mutation separately. Perform native confirmation first when the frontend depends on it. Frontend-only modes explicitly retain the provider's records.

## Races, interruption and recovery

Clients can reopen sessions, append files, change parent edges, replace paths or update SQLite WAL state between preview and execution. Close the owning writers where required. Preserve frozen identities, permanent locks, atomic replacements, supported database schemas, checked row counts and post-write readbacks. Acknowledging client closure cannot establish a target's identity.

Check each layer after deletion. A failed transport request can still have had an effect. A partial result keeps prior mutations and checkpoints. Unknown work needs read-only status and verification before recovery. See [the operation contract](docs/agent-operation-contract.md) and [state maintenance](docs/state-maintenance.md).

Make consistent backup snapshots with writers stopped, including the relevant databases, sidecars and native roots together. A lone live SQLite database file may omit committed WAL contents. Temporary legacy-index or desktop-state backups only cover the corresponding repair. They cannot restore a cascade of native conversations. Section-specific restoration evidence lives under the authoritative checkout's `.agent-manager-state/<store-key>/.local-agent-manager/`.

## Reporting a problem

Report the platform, Ratel version, precise operation, sanitized blocker code and a reproduction using disposable data. Report potential unauthorized deletion or credential disclosure privately to the repository owner. Avoid posting production evidence to a public issue.
