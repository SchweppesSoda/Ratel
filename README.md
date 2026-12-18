# Ratel

[简体中文](README.zh-CN.md) · [Windows release](https://github.com/SchweppesSoda/Ratel/releases/latest) · [Release notes](docs/releases.md)

![Ratel wordmark beside a honey badger following a trail](docs/assets/ratel-banner.webp)

Ratel is a Windows CLI for a small set of personal Agent environments. It identifies installed clients, traces the runtime and store behind a frontend, checks Skill loading and manages explicitly selected records. It keeps the executable, Agent home, session directory, account and physical store distinct.

## Run on Windows x64

Download `ratel-0.1.0-windows-amd64.zip` and `SHA256SUMS` from the [release](https://github.com/SchweppesSoda/Ratel/releases/tag/v0.1.0). In PowerShell, compare the SHA-256 with the matching line, then extract into a new directory. Keep `share` beside the executable for packaged resources. The Go CLI runs without installing a language runtime.

```powershell
Get-FileHash .\ratel-0.1.0-windows-amd64.zip -Algorithm SHA256
Get-Content .\SHA256SUMS
Expand-Archive .\ratel-0.1.0-windows-amd64.zip .\ratel-0.1.0
Set-Location .\ratel-0.1.0
.\ratel.exe --version
.\ratel.exe describe --json
.\ratel.exe resources --json
.\ratel.exe environment inventory --client codex --json
.\ratel.exe environment doctor --client codex --json
```

`environment` reports metadata and possible gaps. Check the actual launcher and account for each instance. The optional PowerShell shortcut is available through `. .\shell\ratel.ps1` and `Enable-RatelShortcut` for the current session.

## Skills and configuration

Use the separately installed Skillshare CLI to distribute versioned resources from independent Git sources. Use Magpie when clients need a routed Skill index, shared OAuth sign-in or a shared local MCP process. Keep one writer per physical target and review its changes. [Distribution, routing and handover](docs/skillshare-integration.md)

Ratel checks source policy, compares copies and records native loading evidence independently of either tool. For example, `ratel skills explain skill-management --project . --json` inspects discovery paths. [Client checks and historical recovery](docs/manager-integration.md)

## Records and recovery

Use one authoritative checkout per PC. Set `$env:RATEL_CHECKOUT` to its canonical absolute path for record work. Keep its `.agent-manager-state`, previous plans and receipts together. Before switching from an editable installation, check `Get-Command ratel -All` and verify pending operations with the original owner. [Upgrade procedure](docs/cli-contract.md#upgrading-an-existing-checkout)

Start with `records` and review coverage, ownership and dependencies. The Windows source on `main` can retain independent histories during an official Codex and Desktop deletion. Other clients may still show stale entries or hold their own copies. Shared storage, unresolved restore routes and competing writes can block the operation. [Deletion scope](docs/native-desktop-boundary.md)

A deletion requires the exact authorized scope. After interruption, query `operation status` and `operation verify` with the original ID. Product-specific operations can require a native executable, a closed writer, a qualified schema or a Windows NTFS transaction. Online T3 and Paseo actions can remain blocked. The Windows source on `main` checks Cindy schema compatibility, including migration 0178, historical accounts and thread locations. Removing matching rows in dated recovery copies requires separate approval. [Operation contract](docs/agent-operation-contract.md) · [Windows guide](docs/windows-guide.md) · [Cindy storage](docs/cindy-storage-contract.md) · [Security](SECURITY.md)

For [official Codex Desktop](docs/operation-cli.md#official-desktop-inventory-and-completion), choose the official home explicitly. A complete inventory can still have unresolved recovery sources. Review `frontend_protection` separately.

## Maintenance

Use the Windows Go toolchain specified by [CI](.github/workflows/windows-go.yml). Build and check the archive with the [release commands](docs/windows-guide.md#build-and-verify). The local `python-dev` branch holds previous experiments and comparison fixtures.

[Architecture decisions](docs/architecture-decisions.md) · [Upstream comparisons](docs/upstream-benchmarks.md) · [Adapter evidence](docs/adapters.md) · [Roadmap](docs/go-migration-roadmap.md) · [License](LICENSE)
