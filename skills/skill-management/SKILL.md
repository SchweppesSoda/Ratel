---
name: skill-management
description: Create or review Skills, manage project distribution with Skillshare or Magpie Library assignments, diagnose duplicate or missing Skills, verify client loading, and reconcile historical Ratel deployments.
---

# Skill management

Locate the authoritative content and the actual client, account, frontend and scope. Each source, including `work-skills`, keeps its own Git history, private assets and runtime policy. Preserve edits and other sources' entries.

- For authoring, routing and resource fixes, use [content maintenance](references/content-maintenance.md). Edit the source. A linked client can see a change immediately.
- For project distribution, routed Skills, MCP or Hooks, identify the current writer using [registry changes](references/registry-changes.md). Use Skillshare for declarative distribution and Magpie for its Library assignments, Skill index or MCP gateway.
- For missing, duplicate or stale Skills, use [client verification](references/client-verification.md). Check aliases and independent copies before changing paths.
- For script and dependency issues, use [runtime audit](references/runtime-audit.md). Installation, profile and record work belongs to `agent-management`.

Keep one writer per physical target. Review existing ownership and separately authorized deletion or replacement scope. Report what was observed on disk, in the selected client and in the frontend. Record only probes actually run.
