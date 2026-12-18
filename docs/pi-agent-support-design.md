# Pi Agent sessions

Pi stores one session per JSONL file. A session header identifies its UUID, timestamp and working directory. Its native resume interface removes the selected session file. Ratel represents this as a Pi session with a physical file identity. [Session format](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/session-format.md) · [Settings](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/settings.md)

## Discover the store

Resolve the agent directory from `--pi-agent-dir`, then `PI_CODING_AGENT_DIR`, then `~/.pi/agent`. Resolve the session directory independently from `--pi-session-dir`, `PI_CODING_AGENT_SESSION_DIR`, the merged `settings.json` value `sessionDir`, then `<agentDir>/sessions`. Project settings override global settings. Relative settings use the original command working directory.

The default layout is `sessions/<project>/<timestamp>_<uuid>.jsonl`. A configured session root can contain JSONL files directly. Discovery checks supported depths and headers. An absent root yields an empty inventory. Access errors, malformed identities and unsafe paths produce explicit failures. The adapter reads the necessary metadata and excludes message bodies from its output.

## Select and verify

Use `ratel records --platform pi --json` for inventory. Human-readable output identifies the storage location and Cindy usage. JSON preserves `pi_sessions`, `pi_failures`, `pi_count` and the aggregate counts. A managed Pi directory and an independent installation can contain different records with the same ID.

Prefer the [record operation CLI](operation-cli.md) for automation. With the legacy `delete --platform pi` selector, select individual eligible records by exact session or action ID. In a terminal use the displayed confirmation. Noninteractive execution requires the preview fingerprint, explicit selection, `--clients-closed` and `--yes`. A duplicate ID, active writer, unsafe link, incomplete inventory or changed reference prevents deletion. Each approved file is reopened for identity and content checks and its absence verified after removal.

The Pi adapter leaves authentication, settings, model configuration, extensions and server-side history alone. A client registration or login cannot qualify a session for deletion. Codex index repair and `thread/delete` apply to a different storage model. [Environment variables](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/environment-variables.md) · [Providers](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/providers.md)
