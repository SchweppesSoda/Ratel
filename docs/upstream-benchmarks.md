# 上游对标与证据索引

核查日为 **2026-12-11**。版本链接指向当日 GitHub Releases 最新非预发布版。下列源码和测试均按该标签核查，部分维护样本发生在发版后。日期按 UTC 记录，建库、首提交及首个可见发行的口径随条目标明。贡献账号可能含机器人，议题处理时间只说明单次响应。上游 CI 指工作流或已公布的运行记录，本机隔离验证见[集成记录](skillshare-integration.md)。本次没有真实客户端切换或新会话验收。源码用于设计对照，复用前另核具体文件的许可、归属和再分发义务。

## 正式依赖

### [Skillshare](https://github.com/runkids/skillshare) · [v0.38.4](https://github.com/runkids/skillshare/releases/tag/v0.38.4)

MIT，Go CLI、TUI 和 Web UI，Windows amd64/arm64。2026-01-14 建库，12 月 1–10 日九个正式版，首位贡献账号 3314 次，其他个人最高 58 次。样本 [PR 1309](https://github.com/runkids/skillshare/pull/1309) 约 65 分钟关闭，[议题 1308](https://github.com/runkids/skillshare/issues/1308) 核查时仍无回复。[CI](https://github.com/runkids/skillshare/blob/v0.38.4/.github/workflows/test.yaml) 有 race、集成及选定 Windows 包，Windows 仍有排除项。

- 源码 [config](https://github.com/runkids/skillshare/tree/v0.38.4/internal/config) 的 `config.go`、`project.go`、`targets.yaml` 定义源、账号、目标、项目及目录覆盖。[sourcelink](https://github.com/runkids/skillshare/blob/v0.38.4/internal/sourcelink/sourcelink.go) 和 [sync](https://github.com/runkids/skillshare/tree/v0.38.4/internal/sync) 的 `sync.go`、`symlink_windows.go`、`copy.go`、`target_naming.go` 处理一层链接源、合并、复制、同名与过期清理。`merge_test.go`、`target_root_test.go` 检查清单和目标保护。
- [MCP](https://github.com/runkids/skillshare/tree/v0.38.4/internal/mcp) 的 `plan.go`、`native.go`、`clients.go`、`ownership_test.go` 以目标文件和条目处理归属、冲突与备份。[其他模块](https://github.com/runkids/skillshare/tree/v0.38.4/internal) 见 `hooks/plan.go`、`plugin/lifecycle.go`、`instructions/assign.go`、`git/pull_conflicts.go`、`backup/restore.go`、`audit/`。按能力直接用 CLI，节省通用适配及分发维护。快速迭代、部分失败和命名行为需要升级复测。独立 Git 源、YAML 和本机快照降低退出成本。Ratel 另保留源策略、前端和运行时实证。

2026-12-12 补查 [Skillshare v0.38.6](https://github.com/runkids/skillshare/releases/tag/v0.38.6)。它扩展了归档安装和 MCP 实时工具清单检查。用它管理分发时，仍由 Ratel 核对所选客户端的实际加载证据。安装包校验值与旧版实测记录只适用于各自的版本。

## 可选的本机路由

Magpie 的 Library 可以按 Agent 和项目分配资源。Skill Router 提供按需读取的索引，MCP Router 可托管供多个客户端共用的工具进程。[0.1.6328](https://github.com/yetone/magpie-releases/releases/tag/v0.1.6328) 的发布信息与本机启用的路由分开核对。项目接入通过官方 CLI。Ratel 的记录适配器仍遵循自己的物理库与恢复协议。Windows 本机版本、已核实的命令和适用边界见[接入记录](skillshare-integration.md)。[Library](https://usemagpie.ai/docs/library) · [MCP Router](https://usemagpie.ai/docs/mcp-router)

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

## Windows 独立前端的引用证据

本机安装的 Paseo 0.19.1.0 以 `SHA256(JSON.stringify([kind, idempotencyKey]))` 命名创建回执，以相同算法对类别和对象 ID 计算认领文件名。认领文件保存回执摘要。回执中的 Agent 快照仍可能保留原生句柄，单独核对 `agents` 会遗漏这个来源。

同版安装包的 `@getpaseo/server` 中，`creation/index.js` 和 `websocket-server.js` 区分单独创建 workspace 与同时创建 Agent 的路径，后者还需核对 Agent 的认领。`database/internal/daemon-database.js`、时间线与消息队列的 SQLite 实现分别登记 `timeline` v2 和 `agent_message_queues` v1。检查 `paseo.db` 的模块、表计数和具名提供方切换字段，正文和队列消息不进入投影。浏览器前端使用 `paseo-drafts` 与 `workspace-layout-state`，只在匹配来源下识别这些键。版本号本身不能证明落盘布局。

T3 0.1.14-nightly.20261128.5413 的 `userdata/statev2.sqlite` 分别保存提供方线程映射、恢复游标和 v2 事件。Cindy 0.1.174 的会话、切换记录、数据库备份和账户线程位置索引也需要分别核对。安装版本和账号登录状态都不能证明某条历史记录的归属。

Paseo 的 `paseo_app_0` 和 T3 的 `t3code_app_0` 各有独立 IndexedDB。可以在副本中通过清单、日志、校验和与删除标记还原逻辑键。本机两者均使用 Blink 21 和 V8 16。T3 还存在 Snappy 压缩值和带非空尾部信息的值。只对可识别的结构提取会话与线程标识，保留未识别字符串和带尾部信息的对象。外部对象的分片目录可能为空，须独立核对其中的文件。见[原生清理的只读检查及限制](operation-cli.md#official-desktop-inventory-and-completion)。

Cindy 的线程位置索引分别给出会话文件路径与可选的 `sqliteHome`。盘点时按两个物理目录核对与所选原生库的关系。目录分离不能排除历史句柄引用。T3 的恢复信息还分布在 `provider_session_runtime` 的导入列表、事件和 v2 投影表中，单独核对当前线程表会遗漏这些来源。

2026-12-12 复查本机安装包。Cindy 0.1.174 的 `createMigrationRuntimeManifest` 记录基线版本、迁移序号、SQL 文件名及 SQL 和脚本摘要。T3 离线适配器和独立来源检查共用空闲所有权日志判定（`internal/t3schema/schema.go`）。依据 [SQLite 回滚日志布局](https://www.sqlite.org/fileformat.html#the_rollback_journal)，仅允许空所有权文件旁有一个失效的 512 字节首部扇区。核对零页数、初始库大小、扇区长度、未设置或有效的页大小及全零填充。校验随机数可以变化，计划仍绑定全部字节。该检查不能证明提供方、历史投影或导入记录没有引用。

Paseo 0.19.1.0 的 `createHostPluginClientBundleStore` 以编码后的服务端和插件标识、包摘要及 `.js` 组成缓存键，加载前对 UTF-8 字符串计算 SHA-256。安装包中副本库版本为 2，缺少 `payloadBytes` 索引时升级分支会清空旧行。本机副本仍为 v1。只读检查在私有副本解析键，不能为检查启动升级。T3 的 `t3code:cloud-auth` / `keys` 中观察到外层对象和单个接口 75 的 Blink 尾部。不能由此推断整个对象只有密钥。见[检查范围](operation-cli.md#official-desktop-inventory-and-completion)。

2026-12-12 分别核对 [Paseo 0.21.1](https://github.com/getpaseo/paseo/releases/tag/v0.21.1)、[T3 稳定版 0.1.16](https://github.com/pingdotgg/t3code/releases/tag/v0.1.16) 和 [T3 夜间版 0.1.16-nightly.20261212.6106](https://github.com/pingdotgg/t3code/releases/tag/v0.1.16-nightly.20261212.6106)。发布信息无法确定旧副本是否已迁移，仍按本机物理布局核对。对混合版本副本、导入和历史提供方，保留独立恢复来源检查。只有能绑定具体恢复对象并在整个操作期间排除竞争写入的接口，才可能替换对应的离线适配。

### 跨客户端恢复边界

核对 Cindy [0.1.174](https://github.com/makecindy/cindy/releases/tag/v0.1.174) 的[位置索引](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/maker-host/codex-thread-locations.ts)与[原生恢复](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/maker-host/codexLocalSessionsCore.ts)。位置存在而文件缺失时，`prepareResume` 返回空。位置缺失可执行旧库准备，损坏可触发重新定位，`readStorage` 也有独立的修复路径。私有 Home 的接收端由运行配置决定，不能从同号记录推断已写回官方库。[维护回滚](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/localDb/dbSlimmingMaintenance.ts)能恢复本次操作的原库，不能推定任意备份都自动回灌或都无效。按代检查[本地显示别名](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/localDb/ipc/projectAliasesCore.ts)和[最近目录](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/localDb/ipc/recentWorkdirsCore.ts)，它们不提供会话恢复句柄。含会话、切换、导入或位置的库仍须核对原始所有者、执行设备和历史 Home。

2026-12-12 核对 [T3 5413 迁移](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/persistence/Migrations.ts)及 [6106 迁移](https://github.com/pingdotgg/t3code/blob/v0.1.16-nightly.20261212.6106/apps/server/src/persistence/Migrations.ts)。前者到 120。后者和[稳定版 0.1.16](https://github.com/pingdotgg/t3code/blob/v0.1.16/apps/server/src/persistence/Migrations.ts) 均到 135（`ScheduledTaskGateScript`）。序号相同仍须按实际 DDL 和账本核对。迁移 55 的[共享事件重建](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/persistence/Migrations/OrchestrationV2/ApplicationEventSource.ts)分别写入线程和项目事件。项目基线载荷能与项目表一一核对。另有[导入器](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/project/AgentSessionImporter.ts)、旧投影、恢复游标、工作流和命令回执。只允许已重建并验证的无线程项目基线。现场库的版本或事件计数不能证明符合这一结构。SQLite 保留前缀中的下划线按字面匹配，避免 [LIKE 单字符通配](https://sqlite.org/lang_expr.html#like)漏掉应用表或触发器。

2026-12-12 核对 [Paseo 0.21.1 创建流程](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/server/src/server/creation/index.ts)和[快照协议](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/protocol/src/messages.ts)。创建工作区也能创建 Agent。服务先记录身份再认领，已完成请求可从回执返回。只有完整回执、对应的工作区认领、空 Agent 身份、终态及受限的目录描述同时成立，才证明此单元不恢复 Agent。请求指纹本身不能证明这一点。插件、脚本、故障状态和未识别的扩展字段不在此证明内。

Paseo [服务标识](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/server/src/server/server-id.ts)在 0.19.1 和 0.21.1 的生成形式相同。仅识别生成格式，环境覆盖不能证明历史归属。按[数据模型](https://github.com/getpaseo/paseo/blob/v0.21.1/docs/data-model.md)，服务端注册、请求、调度、时间线与迁移分别影响恢复。缺少主库不能排除这些来源。浏览器按服务端、检查点及基线同步，副本可用于离线打开。包摘要只能核对缓存内容，无法证明插件行为或旧副本无效。

T3 [DPoP 存储](https://github.com/pingdotgg/t3code/blob/v0.1.16/apps/web/src/cloud/dpop.ts)与 [5413 对应代码](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/web/src/cloud/dpop.ts)约定 v1 的 `keys` 存储和固定定位键。只统计公开的定位符和外壳标记。即使外壳改变或没有尾部，也禁止解压和反序列化认证值。连接状态、历史和未识别对象均不据此获得准入。

T3 的[夜间版 5413 连接存储](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/web/src/connection/storage.ts)和[稳定版 0.1.16](https://github.com/pingdotgg/t3code/blob/v0.1.16/apps/web/src/connection/storage.ts)均使用 v5。连接目录可存放凭据和远程令牌，还可能保留损坏文档副本。整份 `catalog` 保持不透明，只有 `shell` 和 `thread` 的快照参与连接库引用检查。[浏览历史](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/web/src/browserHistoryStore.ts)按项目记载导航，支持从本地存储迁移。[待同步操作](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/web/src/connection/threadTriageOutboxStore.ts)也能独立持久化。服务器仍须另查[运行时游标](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/persistence/ProviderSessionRuntime.ts)及导入记录。

[Cindy 0.1.174 线程存储](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/maker-host/codexThreadStorageCore.ts)分别处理位置读取与恢复准备，历史目录和 SQLite 目录可分离。只读检查不调用恢复准备。[Codex 0.177.3 协议](https://github.com/openai/codex/blob/rust-v0.177.3/codex-rs/app-server-protocol/src/protocol/v2/thread.rs)将保存的侧聊集合标为实验字段。继续只传获批线程，不把其他前端的记录归入官方树。

[Chromium Session Storage](https://github.com/chromium/chromium/blob/main/components/services/storage/dom_storage/leveldb/session_storage_leveldb.h) 定义版本键和命名空间。[初始化代码](https://github.com/chromium/chromium/blob/main/components/services/storage/dom_storage/leveldb/dom_storage_database_leveldb.cc)在无版本时单独写入版本号。[LevelDB 打开流程](https://github.com/google/leveldb/blob/main/db/db_impl.cc)、[清单生成](https://github.com/google/leveldb/blob/main/db/version_set.cc)和[版本编辑编码](https://github.com/google/leveldb/blob/main/db/version_edit.cc)允许重建首次写入的完整形态。仅在整个目录与该形态一致时保护初始化文件。[文件角色](https://github.com/google/leveldb/blob/main/db/filename.cc)区分数字恢复日志与信息日志。仅接纳符合 [Windows 日志头](https://github.com/google/leveldb/blob/main/util/windows_logger.h)且逐行对应当前清单和日志的三条复用通知。其他数据库、表、日志或备份均须另证。用独立读取器与合成夹具（`internal/native/independent_windows_test.go`）交叉核对。

[Orca 1.4.308 的主机数据库](https://github.com/stablyai/orca/blob/v1.4.308/src/main/native-chat/agent-session-journal/database/journal-host-database.ts)仍使用 `agent-session-domain.db`，保留旧日志的迁移入口。只发现当前库不能排除迁移来源。[Antigravity 恢复命令](https://antigravity.google/docs/cli/commands/resume)提供交互选择。它不能证明某个 Cindy 插件引用的执行端、原生归属或写入排他。两者各按[适配器契约](adapters.md)核对历史关系。

## Cindy 迁移和恢复来源

Windows Cindy 0.1.180 安装包（源码提交 `0566f8fe2dd29e68273d0b93aa480582dc7299d8`）的迁移清单与 0178 SQL 一致。新增的 `video_settlements` 记录结算状态。打包的 `bootstrap-electron` 中，插件用量以主体为外键，最近使用列表通过现存会话关联。会话删除保留用量统计和上报状态。迁移 SQL 的来源与摘要见[测试夹具](https://github.com/SchweppesSoda/Ratel/blob/v0.1.0/internal/cindyrecords/testdata/README.md)。

同一安装包的 `backupDb`、`listIsoBackups` 和 `tryRestoreWithFallback` 表明损坏恢复先尝试干净副本，再按时间倒序尝试同库的日期副本。仅清理当前库会留下可恢复来源。日期副本需要独立授权，其他恢复布局继续阻止写入。用内置 Codex 0.177.4 在两种临时 Home 中核对 Guardian 顺序、账号绑定、位置索引和并存前端的保护，见[联合测试](https://github.com/SchweppesSoda/Ratel/blob/v0.1.0/internal/native/cindy_provider_windows_test.go)和[存储契约](cindy-storage-contract.md)。

同库的历史恢复副本有 315 项 SQLite 定义，完整摘要为 `ad7f6f40148465e1a1e7f731bc40a181df9ba085e57d6f91f0d53c4c67fcf883`。从 0176 空库夹具重建时，移除 `orca_teams.worker_permission_mode`、`schedules.group_delivery`、`session_goals` 的 `network_first_failed_at` 和 `network_online_attempts`、`sessions` 的 `im_channel` 和 `inbox_handled_at` 即可复现。仅已核实的日期副本可使用该定义，主库仍按现行规则检查。[合成恢复用例](https://github.com/SchweppesSoda/Ratel/blob/v0.1.0/internal/native/cindy_provider_windows_test.go)

## Codex 原生标题索引与 Guardian 残留

Windows 官方 standalone 0.177.3 在隔离 Home 导出的 `app-server generate-json-schema` 中，`ThreadDeleteParams` 只声明必填字符串 `threadId`。[上游开发分支协议](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/thread.rs) 另提到已保存的 TUI 侧聊。Ratel 只发送已批准的线程 ID，不推定额外侧聊获得授权。该接口没有提交 Desktop 或第三方前端变更所需的跨库批准及保留项证据。继续独立核验树、标题、保留项与前端。

Windows Codex CLI 0.174.0 在隔离的临时数据目录通过 stdio app-server 的 `thread/delete` 删除了带标题的会话，也删除了会话文件已缺失的 Guardian 行。两次调用均移除了所选 UUID 的标题索引，保留了第三个 UUID 的 SQLite 行、会话文件和标题索引。Ratel 的[操作契约](operation-cli.md#official-desktop-inventory-and-completion)定义了选择范围与恢复检查。

Windows Desktop 的 `codex-thread-summaries-dev.db` 以 `principal_key, host_key, thread_id` 为摘要主键。本机同一 `sqlite` 子目录还包含独立的 `state_5.sqlite`、目标、日志和记忆库。文件位置本身不能证明归属。原生操作核对这些库的 WAL 可见引用，并保护原始文件和旁文件的身份及内容。

本机 Windows Desktop 26.1201.5006.0 的应用包以 `SHA256(JSON.stringify([userId, accountId]))` 构造账户设置的作用域。原生线程行保存 `creator_user_id` 和 `creator_account_id`。Desktop 的 `thread-client-id-v1:local%3A<UUID>` 与 `client-thread-bindings-v1` 提供反向和正向映射。迁移队列另以 `local:<CODEX_HOME>` 区分主机。Ratel 分别核对这些字段。

Windows Codex CLI 0.174.0 的隔离实测中，`thread/delete` 随根线程移除了 `open` 边指向的子线程及其标题，但保留了仅在会话头标出父级的 Guardian。用 `RATEL_TEST_CODEX_BIN` 指定实际程序运行临时库回归（`internal/native/family_provider_test.go`），可复核先删除 Guardian 再删除根线程的结果及中断行为。Windows 上的目录保护回归（`internal/native/frontend_protection_windows_test.go`）另行核对共享工具目录、空目录、并发新增和同名替换。

## 联合操作的实际消费者

2026-12-13 在 Windows 核对独立版 0.177.4 生成的 app-server 协议。删除请求继续以 `threadId` 定位。隔离库覆盖物理 spawn 树、单独 Guardian、标题和双 Desktop 目录。Desktop 26.1209.5187.0 同时保留 `sqlite/codex.db` 和 `sqlite/codex-dev.db`，应逐库核实。项目注册另读 `local-projects`、本地映射和现存 settings。官方[项目测试](https://github.com/openai/codex/blob/rust-v0.177.3/codex-rs/state/src/runtime/projects_tests.rs)的 `project_idempotency_keys_replay_and_survive_deletion` 明确保留幂等键。不得将该键单独认定为可见项目。

同次核对 T3 5413 的升级库，120 项迁移账本可与较早的搜索触发器并存。已压缩的项目流可只剩 `project.meta-updated`，同时保留创建、更新两条已接受回执。项目清理还需验证事件和路径、压缩水位、所有其他执行表为空及完整保留摘要。参见 [T3 离线项目](operation-cli.md#offline-t3-project-registration)。官方 Codex 清理只依据可执行恢复输入和物理去向判断影响，以下历史结构检查用于各自的调查和专用读写路径。

以下是判断影响范围时复核的行为及边界。版本只说明查证对象。发布渠道、安装目录标签、当前程序、历史数据库代次和获批时的程序身份须分别取证。参见[责任与反例](native-desktop-boundary.md)。

- **官方原生**。[0.177.3 请求处理器](https://github.com/openai/codex/blob/rust-v0.177.3/codex-rs/app-server/src/request_processors/thread_delete.rs)以选中根取得物理 spawn 子树，先处理后代。Ratel 只传 `threadId`，不请求额外的保存侧聊。[本地存储删除](https://github.com/openai/codex/blob/rust-v0.177.3/codex-rs/thread-store/src/local/delete_thread.rs)协调生命周期及写入锁、附件与 fork 引用、主机清理、rollout 和标题。[状态删除](https://github.com/openai/codex/blob/rust-v0.177.3/codex-rs/state/src/runtime/threads.rs#L1202-L1258)涉及日志、队列、记忆、目标、动态工具、父子边、模型会话、已读回执和线程行。部分清理发生在最后的 SQLite 事务前。失败后要核对真实结果，不能靠最后一行是否存在推断整批状态。官方接口没有 Desktop 双向绑定或其他产品库的提交参数。[ChatGPT Windows 说明](https://help.openai.com/en/articles/9982051-using-the-chatgpt-windows-app)无法证明某台机器的商店包代次。Desktop 逐代核对实际目录、创建者和设置。
- **Cindy**。[位置与恢复准备](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/maker-host/codex-thread-locations.ts)在有索引、索引缺失和损坏时分流。[本地恢复](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/maker-host/codexLocalSessionsCore.ts)会搜索同所有者账户及共享私有 Home。外部查找还能读到官方路径。修复链可更新 `sqliteHome` 指向的索引。账户目录由[独立的所有者和 provider](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/maker-host/codex-account-path.ts)确定，[订阅运行配置](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/subscription-accounts/runtime.ts)中的 `legacyCodexDefault` 不能替代历史证据。备份逐一检验，保留可手工取回的数据。远程设备、遗失或损坏的活动位置、跨库候选及待执行记录不在已验证范围。
- **T3 服务**。[5258 搜索触发器](https://github.com/pingdotgg/t3code/blob/v0.1.13-nightly.20261125.5258/apps/server/src/orchestration-v2/messageSearchIndex.ts)与[5413](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/orchestration-v2/messageSearchIndex.ts)不同。5258 的全新重建和已升级存储也可能具有不同的 DDL。按完整指纹选择 119 或 120 项账本，再核对项目基线与所有其他恢复表。不能把后续 135 项迁移套到旧存储。[目录派生](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/config.ts)区分用户数据、工具、缓存、工作流和运行标志。[会话导入器](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/server/src/project/AgentSessionImporter.ts)向 T3 导入快照。存在导入任务、provider 游标、线程事件、脚本或未确认的服务运行状态仍须另外核验。
- **Paseo 服务**。[0.19.1 启动链](https://github.com/getpaseo/paseo/blob/v0.19.1/packages/server/src/server/bootstrap.ts)和[0.21.1 数据模型](https://github.com/getpaseo/paseo/blob/v0.21.1/docs/data-model.md)区分工作区目录及回执、Agent 注册和请求、调度、旧时间线、SQLite 时间线和待递送队列。[启动恢复](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/server/src/server/agent/restart-recovery/index.ts)可以向已注册 Agent 发送恢复提示。[服务配置](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/server/src/server/config.ts)也能启用外部插件。已完成的工作区回执不能重放原生会话。未完成的原子写入、请求、进程记录和插件启动配置均须排查。密钥文件只核对外部证据。
- **Paseo 浏览器**。[行副本](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/app/src/runtime/replica-cache/row-store.web.ts)随服务端状态同步，版本转换可重建缓存。[实体变更队列](https://github.com/getpaseo/paseo/blob/v0.21.1/packages/app/src/runtime/entity-mutation-queue.ts)在进程中维护。离线可见的工作区、草稿、布局、插件包摘要或旧 Agent 标识不能单独创建服务端注册。拒绝未知后台入口和额外外部存储。插件代码从不执行。
- **T3 浏览器**。[旧存储导入器](https://github.com/pingdotgg/t3code/blob/v0.1.14-nightly.20261128.5413/apps/desktop/src/app/DesktopLegacyLocalStorage.ts)可复制另一代 Local Storage，须核对完成标记。[分拣重放](https://github.com/pingdotgg/t3code/blob/v0.1.16/packages/client-runtime/src/state/threadTriageOutbox.ts)依赖已有 shell、线程及观察状态，用于处理或稍后提醒。移动端发件箱不能据此获得桌面准入。连接和认证内容仍保密。对于官方操作，独立浏览器展示内容可以保留。核对物理边界、后台分发入口和服务端实际恢复能力。处理浏览器自身记录仍须验证其完整存储代次。

外围工具各自使用发布渠道证据。[Claude Code](https://www.npmjs.com/package/@anthropic-ai/claude-code/v/2.1.346) 和 [Pi](https://www.npmjs.com/package/@earendil-works/pi-coding-agent/v/1.10.0) 分别核对 npm 的 2.1.346 和 1.10.0。旧包 `@mariozechner/pi-coding-agent` 的 0.73.1 标签另计。[Cindy 的 Pi 更新器](https://github.com/makecindy/cindy/blob/v0.1.174/apps/desktop/src/main/agent-binaries/pi-self-update.ts#L113)会在版本后追加安装随机标识。仅在该安装来源去除版本字段中的后缀，保留原路径作物理定位。[Orca 1.4.308](https://github.com/stablyai/orca/releases/tag/v1.4.308)和 [Herdr 0.9.5](https://github.com/herdrdev/herdr/blob/v0.9.5/src/agent_resume.rs)的日志及恢复契约独立。[Antigravity 更新记录](https://antigravity.google/docs/changelog/)分别列出 App 2.40.0、CLI 1.5.16 和 IDE 2.10.0，按实际入口和渠道核对。[Skillshare 0.38.6](https://github.com/runkids/skillshare/releases/tag/v0.38.6)负责通用分发。[Magpie](https://github.com/yetone/magpie-releases/releases/tag/v0.1.6343)的索引、共享 OAuth 和 stdio 路由由其 CLI 管理。两者都不替代 Ratel 的加载核验和记录审批。
