# Ratel

[English](README.md) · [下载 Windows 版](https://github.com/SchweppesSoda/Ratel/releases/latest) · [发行说明](docs/releases.md)

![Ratel 标识与循迹的蜜獾](docs/assets/ratel-banner.webp)

Ratel 用于管理几台个人 Windows 电脑上的 Agent 环境。它能盘点客户端与账号配置、定位前端实际使用的程序和会话库、核验 Skill 加载，并对选定的会话生成操作计划和恢复回执。

## 在 Windows x64 上运行

从 [v0.1.0 发布页](https://github.com/SchweppesSoda/Ratel/releases/tag/v0.1.0) 下载 ZIP 和 `SHA256SUMS`。在 PowerShell 中对照前两行输出，确认摘要一致后解压到新目录。Go 可执行文件可独立启动，随包的 `share` 目录提供文档、管理 Skill 和配置结构。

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

环境盘点只读取元数据。分别确认安装渠道、前端实际启动的 BIN、Agent Home、会话目录、物理库和认证结果。当前 PowerShell 可执行 `. .\shell\ratel.ps1`，再用 `Enable-RatelShortcut` 启用 `ra`。

## Skill 和配置

各 Git 库独立维护源内容，用单独安装的 Skillshare CLI 分发到项目。多个客户端需要统一的 Skill 索引、共用 OAuth 授权或本地 MCP 进程时，可按需使用 Magpie。每个物理目标由一个工具写入，并通过该工具复核变更。[分发、路由与交接](docs/skillshare-integration.md)

Ratel 独立检查源内引用、比对副本、核验客户端加载证据和核对历史事务。例如，`ratel skills explain skill-management --project . --json` 可以比对同名入口和副本。[诊断与恢复命令](docs/manager-integration.md)

## 会话与恢复

每台机器保留一个权威源码目录。执行记录操作前将 `$env:RATEL_CHECKOUT` 设为该目录的规范绝对路径，连同 `.agent-manager-state`、原计划和回执一起维护。从旧 Python 入口切换时，先用 `Get-Command ratel -All` 检查实际调用方，并用原操作号核对在途任务。[升级与回退](docs/cli-contract.md#upgrading-an-existing-checkout)

先用 `records` 确认归属、覆盖缺口和依赖。清理按审阅后的精确范围执行，中断后用原号查询 `operation status` 和 `operation verify`。部分操作要求指定原生程序、关闭写入方、匹配数据库结构并支持 NTFS 事务。T3、Paseo 的部分在线操作受限。`main` 的 Windows 源码按实际结构核验 Cindy 兼容性，已覆盖 0178，并核对每条会话的历史账号与存储位置。清除日期备份中的对应记录需要单独授权。[操作契约](docs/agent-operation-contract.md) · [Windows 使用指南](docs/windows-guide.md) · [Cindy 存储边界](docs/cindy-storage-contract.md) · [数据保护](SECURITY.md)

盘点[官方 Codex Desktop](docs/operation-cli.md#official-desktop-inventory-and-completion) 时显式指定官方 Home。盘点完成后单独检查 `frontend_protection`。已查字段零命中仍可能存在未核实的恢复来源。

## 开发与维护

`main` 维护 Windows Go 主线。本地 `python-dev` 用于实验和行为对照。依照 [CI](.github/workflows/windows-go.yml) 选择 Go 工具链，按[构建与验证](docs/windows-guide.md#build-and-verify)生成发行包。

[架构决策](docs/architecture-decisions.md) · [上游对标](docs/upstream-benchmarks.md) · [适配依据](docs/adapters.md) · [维护路线](docs/go-migration-roadmap.md) · [许可证](LICENSE)
