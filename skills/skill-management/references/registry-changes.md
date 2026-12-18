# Project distribution, routing and handover

Identify the owner of the target before changing it. Use Skillshare for versioned project assignments and native configuration sync. Use Magpie for an existing Library assignment, its Skill index, shared OAuth or a shared local MCP process. A service that uses its startup directory to choose a repository needs its own project context. In Magpie select direct mode for that service.

On Windows, `magpie.com library project --json` lists registered projects. For a registered folder, use `magpie.com library project skills . --json`, `magpie.com library project server list . --json` or `magpie.com library project hook list . --json` to inspect the relevant assignments. Check the intended agent, scope and physical destination against Skillshare's preview. A Magpie index or gateway entry identifies the route. Verify the underlying Skill body or tool separately in the client.

For content changes see [content maintenance](content-maintenance.md). For distribution, inspect `skillshare version`, `skillshare target list -g --json` and the selected source, target aliases, manifests and client bridges. Use the official CLI help for the installed stable release.

1. For an independent checkout, link its `skills` directory once to the initialized aggregate, for example `skillshare link D:\Repos\work-skills\skills --name _work --enable -g`. Keep the private source under its own version control. Third-party sources use `install`, `update` and `uninstall`.
2. Check one writer per physical target. Prefer `merge` for a mixed directory. Configure `standard` naming for sibling resources, then check for collisions and renamed folders. Whole-root symlinks need a dedicated target. Keep product-managed bridges and hand-maintained entries intact.
3. Inspect `skillshare sync -g --dry-run --json` and each target's warnings, names, removals and errors. For a project use `-p` in the intended workspace. After approval, run the corresponding sync and read back each target. A preview can go stale and individual targets can succeed before another fails. Stop on unaccounted changes. Check [physical identity and loading](client-verification.md).
4. For MCP, Agents, Hooks, Instructions and Plugins, confirm upstream support per client and scope. Preview only the selected resources. Cindy owns its private bridges, credential store and runtime injection.

Before handover, quiesce previous tasks, preserve independent copies, configuration, manifests, journals and retained paths. Old create-only permissions cover only their original actions. Check interrupted Ratel deployments with `ratel skills recover <transaction> --repo-root <source> --json` from the original state. Only a fully matched preview may be reconciled with the same command plus `--plan-id <id> --yes`. Inspect unknown steps individually. Recovery reconciles recorded checkpoints without replaying writes.

For withdrawal, inspect dependents, independent copies and other readers. Upstream uninstall can move a source to trash and JSON mode can skip prompts. Inspect its dry run first. Preserve unowned objects and private Git sources. Restore a backup into an empty place and compare it before restoring individual objects.

Native client sync trash is distinct from this manager's recovery bundle. For
an explicitly authorized cleanup of `.claude/skills/.trash`, inspect the actual
sync producer's current manifest, completed-round marker, deployed bodies and
resources. Confirm that each selected old copy has a healthy current replacement
and no pending restoration role. Keep current source/deployment paths, active
staging, coordination files and manager recovery journals out of that scope.
Use exact frozen file identities and membership, writer exclusion and a receipt
for the approved native copies; do not invoke global Skill deletion or remove
an entire discovery root. Names or age alone do not prove a completed sync.
