# 上游对标与证据索引

核查日为 **2026-12-11**。版本链接指向当日 GitHub Releases 最新非预发布版。下列源码和测试均按该标签核查，部分维护样本发生在发版后。日期按 UTC 记录，建库、首提交及首个可见发行的口径随条目标明。贡献账号可能含机器人，议题处理时间只说明单次响应。上游 CI 指工作流或已公布的运行记录，本机隔离验证见[集成记录](skillshare-integration.md)。本次没有真实客户端切换或新会话验收。源码用于设计对照，复用前另核具体文件的许可、归属和再分发义务。

## 正式依赖

### [Skillshare](https://github.com/runkids/skillshare) · [v0.38.4](https://github.com/runkids/skillshare/releases/tag/v0.38.4)

MIT，Go CLI、TUI 和 Web UI，Windows amd64/arm64。2026-01-14 建库，12 月 1–10 日九个正式版，首位贡献账号 3314 次，其他个人最高 58 次。样本 [PR 1309](https://github.com/runkids/skillshare/pull/1309) 约 65 分钟关闭，[议题 1308](https://github.com/runkids/skillshare/issues/1308) 核查时仍无回复。[CI](https://github.com/runkids/skillshare/blob/v0.38.4/.github/workflows/test.yaml) 有 race、集成及选定 Windows 包，Windows 仍有排除项。

- 源码 [config](https://github.com/runkids/skillshare/tree/v0.38.4/internal/config) 的 `config.go`、`project.go`、`targets.yaml` 定义源、账号、目标、项目及目录覆盖。[sourcelink](https://github.com/runkids/skillshare/blob/v0.38.4/internal/sourcelink/sourcelink.go) 和 [sync](https://github.com/runkids/skillshare/tree/v0.38.4/internal/sync) 的 `sync.go`、`symlink_windows.go`、`copy.go`、`target_naming.go` 处理一层链接源、合并、复制、同名与过期清理。`merge_test.go`、`target_root_test.go` 检查清单和目标保护。
- [MCP](https://github.com/runkids/skillshare/tree/v0.38.4/internal/mcp) 的 `plan.go`、`native.go`、`clients.go`、`ownership_test.go` 以目标文件和条目处理归属、冲突与备份。[其他模块](https://github.com/runkids/skillshare/tree/v0.38.4/internal) 见 `hooks/plan.go`、`plugin/lifecycle.go`、`instructions/assign.go`、`git/pull_conflicts.go`、`backup/restore.go`、`audit/`。按能力直接用 CLI，节省通用适配及分发维护。快速迭代、部分失败和命名行为需要升级复测。独立 Git 源、YAML 和本机快照降低退出成本。Ratel 另保留源策略、前端和运行时实证。

## 可选的本机路由

Magpie 的 Library 可以按 Agent 和项目分配资源。Skill Router 提供按需读取的索引，MCP Router 可托管供多个客户端共用的工具进程。项目接入通过官方 CLI。Ratel 的记录适配器仍遵循自己的物理库与恢复协议。Windows 本机版本、已核实的命令和适用边界见[接入记录](skillshare-integration.md)。[Library](https://usemagpie.ai/docs/library) · [MCP Router](https://usemagpie.ai/docs/mcp-router)

## 交互、安装与诊断参考

### [Skills Manager](https://github.com/xingkongliang/skills-manager) · [v1.44.0](https://github.com/xingkongliang/skills-manager/releases/tag/v1.44.0)

MIT，Rust/Tauri 2、React/TypeScript，Windows x64 EXE/MSI/CLI。2026-03 建库，93 个正式版，11 月中旬后约四周无新稳定版。46 个贡献账号，前两位 646/12。[议题 711](https://github.com/xingkongliang/skills-manager/issues/711) 约 11 小时获回复，[PR 685](https://github.com/xingkongliang/skills-manager/pull/685) 约 13 小时合并。[测试](https://github.com/xingkongliang/skills-manager/actions/runs/47317015804) 包括 Windows Cargo 和前端检查。

[后端](https://github.com/xingkongliang/skills-manager/tree/v1.44.0/src-tauri/src) 的 `core/central_repo.rs`、`sync_metadata.rs` 用中央目录、SQLite 和 JSON 保留标签、Preset 和工具开关。`commands/{presets,agent_workspace,projects,skills}.rs` 支持一次性组合、Global、按工具相对路径的 Project、直接绑定单根的 Linked Workspace 和指定 revision 的逐文件比较。[Preset 状态](https://github.com/xingkongliang/skills-manager/blob/v1.44.0/src/lib/presetStatus.ts) 值得借鉴部分分配的显示。`core/sync_engine.rs` 在 Windows 按符号链接、Junction、复制回退。`core/merge/` 的三方合并和集成测试覆盖删改冲突，有些整文件按提交时间和 ID 选胜者。Ratel 以物理身份判断真实链接。引入第二套写入器会增加冲突，退出还需实体化链接、保存元数据并补记安装版本。只参考交互。

### [AgentManager](https://github.com/kevinelliott/agentmanager) · [v1.5.0](https://github.com/kevinelliott/agentmanager/releases/tag/v1.5.0)

MIT，Go/Cobra/Bubble Tea/SQLite，Windows amd64。2026-01 首提交，15 条发布，6 月后稳定版与主线分离。5 个贡献账号，主作者 206 次。[外部 PR 62](https://github.com/kevinelliott/agentmanager/pull/62) 约 33 天合并。[稳定版 CI](https://github.com/kevinelliott/agentmanager/actions/runs/27137993347) 三平台 Go 测试通过，目录同步检查失败。后续[主线 CI](https://github.com/kevinelliott/agentmanager/actions/runs/48020013176) 通过。

[detector](https://github.com/kevinelliott/agentmanager/tree/v1.5.0/pkg/detector) 并发查 Binary、npm、pip/pipx/uv 等渠道，`pkg/agent/agent.go` 按产品、渠道和路径去重，`detector_test.go` 有对应样例。`internal/cli/{doctor,agent}.go` 提供渠道目录、版本、修复提示与列表 JSON。版本探测会执行程序，策略错误可能被汇总丢失。借鉴来源和最新版本提示，Ratel 保留逐探针缺口、元数据盘点和实际进程归因。报告易替换，接管安装会引入 shim 和版本恢复成本。

### [LazyAgents](https://github.com/rogeriojunior31/lazyagents) · [v0.2.3](https://github.com/rogeriojunior31/lazyagents/releases/tag/v0.2.3)

MIT，Go/Bubble Tea v2，Windows amd64。2026-09 首提交，5 条发布，稳定版止于 10-18。两个贡献账号，主作者 356 次。[议题 19](https://github.com/rogeriojunior31/lazyagents/issues/19) 无回复，已合 PR 以自合为主。[原生 CI](https://github.com/rogeriojunior31/lazyagents/actions/runs/39129483549) 含 Windows。

[适配层](https://github.com/rogeriojunior31/lazyagents/tree/v0.2.3/internal/agent) 的 `registry.go`、`agent.go` 对八个适配器按需声明 Provider、恢复等接口。`provider_environment.go` 只展示变量名和冲突来源，`recovery_test.go` 覆盖审批。`pi.go` 依次读会话变量、绝对 settings 路径、默认值。`internal/cli/doctor.go` 共用 CLI/TUI 报告，`--local` 仍可能执行版本命令。借鉴能力矩阵、跳过原因和脱敏差异。Ratel 对歧义路径、BIN 和历史归属要求更高。直接接入配置、Hooks、Skills 和会话索引会引入托管块和敏感备份，保持参考。

## 认证与配置参考

### [CC Switch](https://github.com/farion1231/cc-switch) · [v4.0.52](https://github.com/farion1231/cc-switch/releases/tag/v4.0.52)

MIT，Rust/Tauri 2、React/TypeScript/SQLite，Windows x64/ARM64。2025-08 首提交，108 条发布，2026-12 多次更新。418 个贡献账号，首位 3097 次。[议题 10442](https://github.com/farion1231/cc-switch/issues/10442) 约 28 分钟获回复，[外部 PR 10443](https://github.com/farion1231/cc-switch/pull/10443) 约 103 分钟合并。[构建测试](https://github.com/farion1231/cc-switch/actions/runs/48511271878) 通过，部分契约测试跳过。

[能力表](https://github.com/farion1231/cc-switch/blob/v4.0.52/src/utils/providerCapabilities.ts) 拆分官方、第三方 Key、托管账号、连通与代理接管。[后端](https://github.com/farion1231/cc-switch/tree/v4.0.52/src-tauri/src) 的 `services/env_checker.rs` 分 HKCU/HKLM，结构含实际变量值。`codex_config.rs` 检查目录覆盖和刷新代际，`proxy/providers/codex_oauth_auth.rs` 管设备流与令牌。`services/claude_account/snapshot/{recover,tests}.rs` 用日志和指纹保护后续登录。`session_manager/mod.rs` 拒绝部分代删，Codex 适配扫描活动与归档。借鉴刷新漂移和按能力拒绝。Ratel 避免输出密钥，分别证明端点可达、有效认证与历史归属。代理、密钥库和客户端路由的回退成本高。

### [Aith](https://github.com/sadjow/aith) · [v0.1.0](https://github.com/sadjow/aith/releases/tag/v0.1.0)

Apache-2.0，Rust/clap/TOML，Windows x86_64 MSVC。2026-05 首提交，仅一次发布、一个贡献账号，未找到公开 issue/PR 响应样本。[CI](https://github.com/sadjow/aith/actions/runs/25932824791) 通过，[发行](https://github.com/sadjow/aith/actions/runs/25935269482) 的 Windows 构建成功，部分渠道失败。

[源码](https://github.com/sadjow/aith/tree/v0.1.0/src) 的 `paths.rs` 解析 AITH_HOME，`tools/codex.rs` 按字节识别并备份 auth.json，在临时 CODEX_HOME 中运行。刷新写回见发版后的 [20827f7](https://github.com/sadjow/aith/commit/20827f7)。`profiles/env_profile.rs` 按名引用敏感变量，`profiles/fs.rs` 先删后改名存在中断窗口，权限处理有平台差异。`tests/codex_profiles.rs` 覆盖隔离和还原。只借鉴歧义状态，保留 Ratel 只读来源诊断。托管凭据副本退出须核实最新刷新代和各个临时 Home。

## 会话管理参考

### [Session Steward](https://github.com/mallikcheripally/session-steward) · [v0.14.0](https://github.com/mallikcheripally/session-steward/releases/tag/v0.14.0)

MIT，Node ≥24.15、node:sqlite、React/Vite。2026-07 建库，24 个正式版，11-21、11-27、12-06 均有发布。贡献者 API 仅作者，[PR 21](https://github.com/mallikcheripally/session-steward/pull/21) 为自合，外部响应待证。[三平台 CI](https://github.com/mallikcheripally/session-steward/actions/runs/47650912724) 含 Windows。

[session-cleanup.mjs](https://github.com/mallikcheripally/session-steward/blob/v0.14.0/lib/session-cleanup.mjs) 做共享锁、Keep 连带保护、指纹复验、备份、验证和失败还原。`lib/providers/{codex,claude-code}/store.mjs` 覆盖多代库、spawn 树、活跃标记和 PID。Codex 普通清理已直写多库、索引和转录，深度模式再含记忆、目标及桌面状态。`lib/storage/sqlite.mjs` 以单库为事务边界。`test/session-cleanup.test.mjs` 和 provider 测试覆盖漂移、容量、取消和备份中新开会话。借鉴保留项与容量检查。整库回退可能覆盖后续写入，Ratel 继续按物理库和前端批次恢复。

### [Agent Session Cleaner](https://github.com/haowang02/agent-session-cleaner) · [v0.8.1](https://github.com/haowang02/agent-session-cleaner/releases/tag/v0.8.1)

MIT，Go/Bubble Tea v2、modernc SQLite，Windows x64/ARM64。2026-08 建库，四天八版后暂无新发。贡献者 API 仅作者，[外部 PR 1](https://github.com/haowang02/agent-session-cleaner/pull/1) 自关未合。[Windows/Ubuntu CI](https://github.com/haowang02/agent-session-cleaner/actions/runs/31214872822) 通过。

[适配器](https://github.com/haowang02/agent-session-cleaner/tree/v0.8.1/internal/agent) 让 Codex CLI 归档、恢复和删除，OpenCode 读库、CLI 删除及失败回查，Claude 与 Pi 直接处理文件。`cmd/agent-session-cleaner/options.go` 支持自定义 Home，未确认 Pi 独立 sessionDir。`internal/session/forest.go` 以快照中缺父作为孤儿线索。`internal/tui/{ops,ops_test}.go` 子先父后，失败保护祖先，刷新失败禁写。可借鉴分组失败展示。快照缺口会产生假孤儿，未见跨进程冻结批准与崩溃续办。Ratel 保留成功后的独立核验和累计回执。两种清理器只借设计，避免引入第二个写入协议。

## 按需使用的通用工具

### [mise](https://github.com/jdx/mise) · [v2026.12.6](https://github.com/jdx/mise/releases/tag/v2026.12.6)

MIT，Rust，Windows x64/ARM64。2023-01 建库，近月 17 个稳定版，至少 100 个贡献账号。[议题 16641](https://github.com/jdx/mise/issues/16641) 约 20 小时后有修复 PR。[Windows 检查](https://github.com/jdx/mise/actions/runs/48271244403) 通过，同提交另有缓存和依赖告警检查失败。

[CLI](https://github.com/jdx/mise/tree/v2026.12.6/src/cli) 的 `ls.rs` 区分请求、安装、激活和断链，`which.rs` 按当前目录绕过 shim。`doctor/project.rs` 按依赖顺序运行项目 shell，含跳过、超时及建议，见 `e2e-win/doctor_project.Tests.ps1`。可借状态模型。项目 shell 会执行代码，且配置选择不能证明前端进程。仅在已有环境按需运行，避免接管 PATH 和 shim。

### [uv](https://github.com/astral-sh/uv) · [0.13.14](https://github.com/astral-sh/uv/releases/tag/0.13.14)

MIT 或 Apache-2.0，Rust，Windows x86/x64/ARM64。2023-10 建库，近月七个稳定版，至少 100 个贡献账号。[议题 23582](https://github.com/astral-sh/uv/issues/23582) 约 19 小时后获成员回复。[CI](https://github.com/astral-sh/uv/actions/runs/48564945661) Windows 分片通过，macOS smoke 失败，[发行](https://github.com/astral-sh/uv/actions/runs/48565260873) 成功。

[crates](https://github.com/astral-sh/uv/tree/0.13.14/crates) 的 `uv-python-commands/src/{list,find}.rs` 和 `uv-python-discovery/src/discovery.rs` 区分下载候选、项目、虚拟环境、注册表及 Store。`uv-pip-commands/src/check.rs` 和 `uv-installer/src/site_packages.rs` 检查元数据、平台和依赖冲突。见 `uv/tests/pip/pip_check.rs`。可对指定解释器用 `uv pip check`，实际导入和业务脚本仍需客户端验证。实验性项目 `uv check` 可能写锁，见 `uv/tests/project/check.rs`。保持可选，退出时不依赖托管解释器。

## 直接适配对象

### [Cindy](https://github.com/makecindy/cindy) · [v0.1.172](https://github.com/makecindy/cindy/releases/tag/v0.1.172)

Apache-2.0，Electron/TypeScript、SQLite/Drizzle，Windows x64 国内及国际包。2026-07 建库，87 个非预发布，12 月上旬七个，约 280 个贡献账号。[议题 17805](https://github.com/makecindy/cindy/issues/17805) 首答为机器人，[PR 17785](https://github.com/makecindy/cindy/pull/17785) 约 56 分钟合并。[CI](https://github.com/makecindy/cindy/actions/runs/48687633978) 含 Windows 单测。

- [桌面主进程](https://github.com/makecindy/cindy/tree/v0.1.172/apps/desktop/src/main) 的 `localDb/schema.ts`、`subscription-accounts/{store,runtime}.ts`、`agent-binaries/` 和 `maker-host/auth-adapters.ts` 区分 owner、版本化 BIN、登录绑定与注入 Home。`maker-host/codexThreadStorageCore.ts` 优先查位置索引，历史 Home、SQLite 与 rollout 可分离。`remote-agent/nativeHistoryStorage.ts` 和 `remote-agent/controller/providerShareTaskLocation.ts` 区分执行设备、转移后的 Claude ID 及 Pi 文件。`packages/maker-core/src/agents/pi/index.ts` 区分本地、SSH、访客目录。
- `maker-host/shared-global-skills.ts` 和 `__tests__/sharedGlobalSkills.test.ts` 覆盖多向桥接与冲突。`maker-host/custom-mcp-store.ts`、`mcp-integrations/custom-mcp-registry.ts` 管理数据库记录、加密 headers 及运行注入。Ratel 复核前端与原生的真实映射，Cindy 自有账号、桥接和 MCP 由客户端维护。
- Windows `main` 用空库重放 0177 并核对本机安装版的完整结构。保留项、回执级联、双向投影、FTS 与中断恢复均在合成数据上验证，遇到未识别的结构或跨会话依赖即拒绝。[0177 SQL](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/drizzle/0177_review_start_receipts.sql) · [触发器](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/drizzle/scripts/0177_review_start_receipts.ts) · [存储契约](cindy-storage-contract.md)
