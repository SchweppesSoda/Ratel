# Calling Ratel from a shell

`ratel describe --json` returns `ratel.commands.v1`. Traverse `commands` by name. Each node supplies the parser's program name, description, arguments and exclusive groups. Read each argument's flags, arity, required status, choices and repeatability. `resources` locates the exact installed operation contract and Skill resources. Use `ratel <command> --help` for a human-readable view. The private stdin/stdout protocol used by `remote-worker` belongs to the SSH transport.

## JSON and status

Use `--json` on the leaf command. Skill commands also accept their existing `--format json` spelling. Treat stdout as UTF-8. Keep stderr separate, including when `--progress` produces JSONL. Paths and titles retain their source language. Progress events, shell prompts and badges around command output are unsuitable input to a JSON parser.

| Observation | Interpretation and next action |
| --- | --- |
| Exit 0 and a query document | Inspect coverage, errors and unqualified items. A successful inventory can contain gaps. |
| `ratel.error.v1`, `status=invalid_arguments`, exit 2 | Parsing stopped before mutation. Fix the indicated flags and retry. The legacy `agent` parser keeps its existing `larj.agent-result.v1` error and exit 1. |
| Plan with a hash or ID | Review the exact targets, related records, dependency evidence and blockers. Creating the plan can persist coordination metadata. It does not delete the targets. |
| `blocked` or exit 3 | Check the domain's blockers and recorded mutation state. Refresh stale plans. A pre-dispatch block and a previous partial operation require different handling. |
| `completed_with_residuals` or `partial` | Some effects may be durable. Inspect remaining paths, counts, child checkpoints and native/frontend results. Approve a fresh remaining scope only after verification. |
| `unknown`, a lost connection, or missing output | Preserve the plan, owner, operation ID and receipt. Query `status` and `verify` on the owning host. Repeating a deletion can cause additional data loss. |
| `complete` with a satisfied goal | Confirm the exact layers covered by the receipt. A frontend-only operation retains provider history by design. |

Existing command families retain their exit codes. High-level document operations return 0 for complete or ready, 3 for blocked or completed with residuals, and 1 for other unsatisfied or unknown outcomes. File maintenance returns 3 for blocked, unknown or residual outcomes. Legacy interactive commands can return 2 for a preview requiring confirmation. A Skill validation or usage error follows that family's error contract. Read both the document and the exit code. Use [record result fields](agent-automation.md#result-contract) and [maintenance state](state-maintenance.md) for the exact operation.

~~~python
import json
import subprocess

reply = subprocess.run(["ratel", "describe", "--json"],
                       capture_output=True, encoding="utf-8", check=True)
catalog = json.loads(reply.stdout)
print(catalog["commands"]["maintenance"]["commands"]["space"]["arguments"])
~~~

## Upgrading an existing checkout

Use the intended `ratel.exe` by absolute path. Check `Get-Command ratel,ra -All` for shadowed launchers. Record the current checkout, clients, worker versions and outstanding operations. Stop writers and back up the original state consistently before switching.

Several Windows builds report `0.1.0`. The current ZIP includes Cindy migration 0178 support and orphan checks. Compare the archive's SHA-256 with the release's current `SHA256SUMS` before extracting it into a fresh directory.

Set `RATEL_CHECKOUT` to the canonical absolute checkout holding `.agent-manager-state`. Compare an existing operation ID and physical store with the matching status and verification commands on an isolated copy. Verify both SSH ends. Retain the previous executable and registration until each caller has switched. Reconcile started operations before any rollback. Preserve `larj.*`, `lam.*` and `.local-agent-manager` identities.

After a user PATH change, verify the resolved binaries and persisted checkout in a newly opened PowerShell. An existing `ra` alias may belong to another tool. A Python verification can compact old journals, so run Python and Go against separate disposable copies. Record historical status, fresh verification and mutation flags for each original ID. Save the previous launcher, PATH and backup inventory together. Record any unreadable journal directories explicitly and retain their original state.

Skill distribution uses the official Skillshare CLI. Retire calls to the old Skill planning and apply commands. `skills doctor` and `skills clients verify` take one `--target` and one `--skill`. See [client checks and historical recovery](manager-integration.md).
