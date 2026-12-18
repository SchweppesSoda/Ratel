# Ratel maintenance

This repository implements local Agent environment diagnostics, frontend and
runtime attribution, Skill verification and reliable record operations. Generic Windows disk/software
maintenance is maintained separately. Editing code/documentation is distinct
from changing live software/configuration or deleting a user's live stores.

This is the owner's local management tool for a few personal PCs, not a
commercial or public product. Each PC uses one authoritative state checkout;
record-operation locks, logs, plans and
receipts belong to that checkout's `.agent-manager-state`.

Read the relevant [decisions](docs/architecture-decisions.md) and
[upstream evidence](docs/upstream-benchmarks.md) before changing a boundary.
Use official [Skillshare](docs/skillshare-integration.md) directly for general
Skills and configuration distribution. Check Skillshare's current stable
release first for new Skills, MCP or configuration needs and reuse its
supported operations. Use Magpie's own CLI when the task
needs its Skill index, shared OAuth or a shared local stdio process. Both are external
tools for their respective tasks. Ratel verifies the selected client's loading
evidence independently. Check the chosen tool's supported scope first.
Keep one writer per physical target. Other benchmarks are references by default.
New long-term dependencies require demonstrated maintenance savings and an
owner decision. Update the decision and evidence when a boundary changes.

## Source work

- Maintain only two Windows branches in this repository. Use `main` for Go
  development, acceptance and official releases, and `python-dev` for Python
  experiments, debugging and behavior verification. Reuse the shared code.
  Defer platform work, tests, builds and release preparation until a real need
  and an explicit user request for that platform. Then branch from each mature
  Windows counterpart, develop and validate independently, and cherry-pick
  shared fixes as needed. See the [migration roadmap](docs/go-migration-roadmap.md).
- Use the existing `main` checkout with one writer. Inspect branch, upstream,
  worktree and existing changes first; preserve unrelated work. A new branch
  or worktree requires the user's isolation/parallel-work request.
- Complete requested reversible local edits, relevant checks and scoped local
  commits without pausing after a first draft. Search affected APIs and direct
  consumers first; expand for shared protocol changes or demonstrated risk.
- Prefer the current logic and remove obsolete command/routing compatibility;
  do not automatically migrate or delete existing live evidence. Make the
  smallest change for demonstrated needs rather than building general
  registration or migration frameworks for hypothetical public deployments.
- For every existing and future integration, target the latest release on the
  configured channel.
  Check the API, required fields and storage behavior used by each operation.
  Record observed product versions for diagnosis and freeze runtime identity
  in approved operations. A new product version alone must not block an
  operation. Change adapters for demonstrated incompatibilities and avoid
  separate implementations for obsolete formats.
- Preserve frozen approval scope, physical store identity, confirmed native
  completion before frontend cleanup, atomic writes and interruption recovery.
  Retaining frontend references after mixed native results is acceptable.
  Recovery reports must retain cumulative mutations and completed batches.
- Test data isolation and optional runtime validation are separate: preserve
  runtime locations before isolating data paths, and let broken optional
  dependencies fail only their dependent tests, not ordinary test collection.
- Documentation needs link/diff checks. Code changes use relevant existing
  tests with temporary stores; shared deletion/authorization changes need the
  corresponding protocol regression coverage. Never use live cleanup as a test.
- Environment inventory stays metadata-only and does not authorize record or
  runtime deletion. Keep installation evidence, active runtime selection, native
  store identity, and authentication state distinct. Inject host facts in tests.
- Resolve each frontend/provider's BIN, Agent home and session directory
  independently from its actual per-machine/account configuration. Never infer
  a fixed relationship from a handoff's local paths or from frontends sharing
  a home on one machine. Account bindings and successful login do not prove
  historical session ownership; record unsupported mappings explicitly. See
  [BIN and data-root boundaries](docs/adapters.md#executables-and-data-directories).
- Report commit, validation and unresolved limits. Push/release/live cleanup
  follows the user's existing authorization; prepare local work before asking
  for any missing external or destructive authorization.

## Live record operations

Only when asked to inspect/delete actual records, read [operation contract](docs/agent-operation-contract.md)
and follow its task-specific reading routes and execution constraints.

## Documentation

- Keep READMEs focused on current features, usage, limitations and links. Keep execution logs and test counts in CI or review records.
- Record routine code, configuration, documentation and validation changes in commits, pull requests or CI.
- Update the relevant reference for durable design decisions, compatibility evidence and recovery instructions. Use the release notes for version history. Retain external evidence needed for troubleshooting or recovery when Git and CI cannot reproduce it.
- For documentation-only changes, check links and diffs.
