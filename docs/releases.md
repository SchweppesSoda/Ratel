# Release notes

## Ratel 0.1.0 · Windows x64

The Windows Go release starts a new version line. Extract `ratel-0.1.0-windows-amd64.zip` and verify it against `SHA256SUMS`. Use `ratel.exe --version`, `describe --json` and `resources --json` to check the selected executable, command contract and bundled references.

- Inspect local runtimes, account contexts, frontends and physical stores. Use frozen record plans and original operation IDs for verification and interruption recovery. [Operation contract](agent-operation-contract.md)
- Use the official Skillshare CLI separately for distribution and configuration. The former Skill deployment planner, apply command, import, adoption and global withdrawal switches are retired. Inspect historical transactions with `skills recover`. [Handover](skillshare-integration.md)
- `skills doctor` and `skills clients verify` now require one adapter and Skill. A verified record binds the observed body, consumer and physical directory. [Client evidence](manager-integration.md)
- Set `RATEL_CHECKOUT` to the original authoritative checkout before record operations. The Python 0.4.0 line is retained locally for comparison. Existing state and client deployments require a per-machine cutover. [Upgrade and rollback](cli-contract.md#upgrading-an-existing-checkout)
- The refreshed Windows package keeps version `0.1.0`. Use the current `SHA256SUMS` to distinguish it from earlier builds. Ratel checks Cindy storage through migration 0178, account bindings, review receipts and projections. It recognizes both Antigravity ACP provider IDs. [Cindy contract](cindy-storage-contract.md)
- Inspect orphaned Codex trees and stale Cindy location files separately with `--cindy-orphans`. Removing a matching session from dated recovery copies requires separate approval. [Orphan checks](cindy-storage-contract.md#orphan-checks)
- Codex cleanup checks independent Desktop stores and verifies Guardian requests before completing frontend changes. [Desktop protection](native-desktop-boundary.md)
- WorkBuddy plans account for restoration from the launcher's legacy database. Qwen Office can resume its Desk batch under the original approval after its SDK and native batches finish. The signed-in desktop history lists for both applications remain untested. [Windows acceptance](go-migration-roadmap.md#windows-本地应用存储)
- Two Windows runners resolved a same-line Skillshare Git conflict and preserved both edits. A separate Windows pair disconnected an authenticated SSH session after the Go worker committed a synthetic Pi operation. The controller recovered the original receipt and a retry caused no second mutation. [Git conflict](https://github.com/SchweppesSoda/Ratel/actions/runs/48726174970) · [SSH recovery](https://github.com/SchweppesSoda/Ratel/actions/runs/48727659489)

Online T3 and Paseo writes still require stronger server-side identity guarantees. [Adapter limits and acceptance](go-migration-roadmap.md)
