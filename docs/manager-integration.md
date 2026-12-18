# Skill sources, client evidence and recovery

Use [Skillshare directly](skillshare-integration.md) for deployment, source registration and configuration distribution. The Go CLI reads a source's `config/skill-targets.yaml` for diagnostic scope, local policy and historical recovery. It never derives a write grant from a matching file, consumer, or prior installation. `ratel resources --json` locates the bundled management Skills.

## Explain a Skill

```shell
ratel skills explain frontend-slides --project /work/demo --json
ratel skills explain frontend-slides --project /work/demo --repo-root /work/skills-source --json
ratel skills explain frontend-slides --project /work/demo --repo-root /work/skills-source --codex-bin /opt/bin/codex --codex-home /home/me/.codex --json
```

Without a selected source, the first command checks conventional Codex and Claude user and project directories. When the working directory contains `config/skill-targets.yaml`, Ratel uses that configuration. Pass `--repo-root` to select another source or `--config` for a configuration declaring `repo.root`. Relative source settings resolve from the source or configuration as defined by that setting. Conflicting declarations produce an error.

The report contains discovery paths, final physical paths, the maintenance source when evidence identifies it, and registered readers. Each origin records its scope, the project it belongs to, whether that project includes the requested working directory and the discovery manifest when applicable. Multiple origins may describe a single path. The mount’s `includeSkills`, `excludeSkills` and `sourceSelection` describe its historical selection. Use the Skillshare target configuration for active delivery. Existing manual files can remain visible through a filtered mount.

Ratel reads declared names from `SKILL.md` inside nested collections. `same_original` means both directories identify the same filesystem object. `identical_copy` and `different_content` compare independent directory trees, including relative names, empty directories, executable bits and the exact bytes of nested files. `broken_link` identifies an unresolved entry. Unreadable, changing or externally linked resources produce incomplete comparison evidence. `managed_link` describes a matching legacy manifest record. Current writer ownership still requires the handover record. A content match alone confers no deployment ownership.

Configured readers identify possible discovery. Supply both `--codex-bin` and `--codex-home` to query the selected native executable with `skills/list` for the project. `runtime.entries` reports the actual paths, scopes and enabled flags returned by that process. Listing checks use the selected home and may initialize the client's own caches. `runtime.status` records a missing, failed or partial observation. Frontend menus and body loading require separate checks in the intended client. An explanation with scan gaps or incomplete requested runtime evidence returns exit code 4.

## Source and client checks

`ratel skills audit --repo-root <source> --json` statically checks metadata, paths, exact shared-resource permissions and Python import declarations. The business source owns its interpreter check. For `work-skills` run `python -B scripts/check_system_python.py` there. Use Skillshare for upstream security and configuration diagnostics.

`ratel skills clients detect --repo-root <source> --json` reports configured signals. The v3 model identifies observation roots (`mountPoints`), product detectors (`consumers`) and reader contexts (`adapters`). Explicitly select a project or alternate root with `--mount-point <id>` on both verification and doctor. With no mount specified, the highest-priority eligible non-project root is selected.

1. For `runtimeBinding`, capture the selected executable and home **before** a native check with `ratel skills clients capture-binding --repo-root <source> --target <adapter> --binding-evidence <new-absolute-path>`. T3 projects the enabled instance, launch fields and frontend. Each capture needs a fresh destination outside the source.
2. For `pythonRuntimeVerification`, use `ratel skills clients capture --repo-root <source> --target <adapter> --runtime-evidence <new-absolute-path>` from the actual client's shell. Check the declared environment and system Python. Captures for a new verification must be recent.
3. Confirm native discovery and load the requested body from the selected root. Record only that observation with `ratel skills clients verify --repo-root <source> --target <adapter> --skill <name> --verified-version <observed-version> --confirm-native-check`. Append the capture flags required by this adapter. Verify menus, business execution and dependencies separately.
4. Run `ratel skills doctor --repo-root <source> --target <adapter> --skill <name> --json`. It checks one unambiguous entry in the selected root against the source, physical identities, content digest, consumers and recorded loading evidence. On exit 3, `reason: verification_missing` means there is no verification record for that selection. `verification_mismatch` means the existing record failed the current checks. An unreadable or ambiguous entry returns an error with the affected path or root. The JSON field `skillsharePath` reports only shell visibility and has no bearing on verification.

For a routed Skill, the client may list Magpie's index. Verify which Skill body the client actually opened. A listing of the index alone supplies no evidence for the individual Skill. Use the [distribution and routing guide](skillshare-integration.md) to inspect the managing tool's assignment.

On Windows the default source state is `%LOCALAPPDATA%\work-skills\<source-key>`, with `WORK_SKILLS_STATE_DIR` for explicit selection. Verification atomically writes one record under `verifications/` and leaves previous deployment manifests to recovery. A historical verification cannot attest the newly selected reader or body.

## Concurrent writes and recovery

Use the original source path, configuration and state. Keep `transactions/<id>.json`, `manifest.json`, `apply.lock`, backups, discovery before-images and any `.work-skills-trash` bundles. Preserve the original shared lock directory, including `LOCAL_AGENT_MANAGER_LOCK_DIR` overrides.

```powershell
ratel skills recover <transaction> --repo-root <source> --json
ratel skills recover <transaction> --repo-root <source> --plan-id <reviewed-recovery-id> --yes --json
```

Read the first result before choosing the second command. Recovery compares journal ownership, frozen bindings, manifests, retained items, lock tokens and physical steps. It reports confirmed and pending checkpoints. Unknown steps, mismatched evidence or a changed preview block reconciliation. Under resource locks the approved operation updates only legacy state and releases its own lock. It never replays a deployment or purges retained data.

When an interrupted step is uncertain, inspect its before-image, current physical object and any retained copy with the original writer stopped. Preserve external changes. Restore only separately approved objects after comparison. Check every shared consumer before handing the target to Skillshare. Use the [handover checklist](skillshare-integration.md#交接失败与退出).
