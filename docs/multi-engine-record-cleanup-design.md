# Multi-engine local records

This design describes native selection and frontend-reference protection. The [current operation contract](agent-operation-contract.md) specifies admission for each supported writer.

| Layer | Identity used for selection |
| --- | --- |
| Frontend | Owner, physical database, frontend session/task ID and exact reference field |
| Runtime | Engine, executable and version observed for the selected host |
| Store | Physical Codex home, Pi session root or Claude config root |
| Native record | Codex thread, Pi session file or Claude session artifact manifest |

Keep storage-qualified IDs through discovery, planning and execution. Validate paths and metadata independently from the account's current login. Multiple frontends can point to the same native record. Historical switches, parked sessions and fork parents can retain significant references even when the frontend's current engine differs. Unknown schemas or unassigned stores block destructive actions.

## Ownership and execution

Codex uses the official app-server for native deletion. A root can cascade into child threads, so the complete family must fit the frozen authorization. Pi uses a verified header and the exact JSONL file under its configured root. Claude Code can have multiple artifacts for one UUID within the same physical configuration. A project-wide purge cannot implement a single-session approval.

A Claude manifest covers exact project transcripts, per-session subagents and tool results, session-specific file history, tasks, debug output, session environment and recognized old todo files. Accept a legacy `todos/<canonical-uuid>-agent-<safe-token>.json` only when the complete name matches. Preserve similar prefixes, unknown files and backups. Bind paths, node types, sizes, identity, timestamps and content hashes. Reject redirects, unknown nodes, incomplete enumeration or changes after approval.

Shared Claude credentials, settings, plugins, skills, agents, commands, project memory, `CLAUDE.md`, stats caches and shared prompt history remain outside a per-session manifest. The result identifies the scope actually verified.

## Cross-frontend protection

Re-read current and historical references before the first mutation and before dispatch to each target. Require a consistent physical-store identity and runtime binding. An unselected active frontend retains its protection. A selected frontend cleanup has a separate scoped writer. Mixed native results can leave frontend references intact until their dependencies are positively confirmed.

For automation, select an exact client and scope through `records`, `delete plan/apply` and `operation status/verify`. Existing `--platform` selectors continue to present engine-specific catalogs. The JSON fields for threads, Pi sessions and Claude sessions remain distinct. Noninteractive legacy deletion requires the approved fingerprint, explicit targets and client closure. A timeout or transport failure requires verification before retry. [Session verification](adapters.md)
