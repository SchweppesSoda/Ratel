# Selective record management

A user may want to remove a healthy conversation as well as repair an inconsistent one. Ratel therefore builds a record catalog independently of anomaly detection. A finding describes evidence. An action identifies the authorized physical mutation.

## Inventory

Native Codex inventory combines SQLite thread rows, rollout metadata and supported legacy indexes. The official list interface alone omits some interaction sources and cannot describe missing indexes or rollout-only records. Read only the metadata needed for identity and display. Each catalog entry keeps its full thread ID, physical home, available artifacts, project, frontend references, parent/child evidence and any blockers.

Cindy uses its own session ID and a reference to an engine-qualified native ID. Select the database, account and resolved native root that belong to the frontend record. Active, archived and soft-deleted rows can have different protection semantics. A newly selected account or a guessed path cannot establish who wrote historical records. Retain references from other frontends or report them as a blocker. [Cindy storage contract](cindy-storage-contract.md)

## Deletion

Start with `ratel records --client <owner> --json`. Use the operation surface to select a complete frontend or native record ID, review the plan, apply its authorization and verify from disk. A title and an interactive list position are display aids. A short prefix is useful only where a legacy selector can prove it unambiguous across the selected stores.

Native Codex deletion starts an identified app-server for the owning Codex home. Reconstruct the root's full descendant closure before dispatch and check for a changed parent, new reference or rollout whose identity or file state differs from the frozen evidence. Coalesce overlapping descendants. Verify the whole selected scope, including local desktop catalog or UI residue where supported. A partially removed native family must not be presented as a successful complete cleanup.

The high-level operation freezes each physical store and mutation family separately. A request to remove a frontend row requires the exact frontend identity. An exact stale-reference repair clears only its supported reference field. Preserve the journal and inspect verification results after any interruption. [Operation CLI](operation-cli.md) · [Codex app-server protocol](https://developers.openai.com/codex/app-server/)
