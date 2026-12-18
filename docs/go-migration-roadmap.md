# Windows 维护路线

`main` 是 Go 正式发行线，从 0.1.0 独立编号。本地 `python-dev` 用于实验和行为对照。按[架构决策](architecture-decisions.md)和[上游证据](upstream-benchmarks.md)选择改动。涉及产品或存储变化时，先核对正在使用的渠道及实际字段，仅复查相关适配。其他平台在有实际需求且用户明确要求后另行推进。

## 交接和优先级

以下 P0 交接记录对应 2026-12-11 授权的这台 Windows 电脑。本机切换日常 Go 入口时使用的是较早的 0.1.0 包。含 Cindy 0177 修复的同号发行包以本次 `SHA256SUMS` 识别。其他电脑分别核对调用方与物理目录。

| 优先级 | 工作 | 当前状态与范围 | 验收结果或后续条件 |
| --- | --- | --- | --- |
| P0 | Skill 分发逐机交接 | 本机已切换 Skillshare 0.38.4。共享根、WorkBuddy、Antigravity 共 59 项，Claude 的 21 个入口由 Cindy 从共享根投射。 | 三个 Codex 运行时的发现与正文、Pi 的命令和 Cindy Codex 的业务 Python 已核验。读者菜单与脚本覆盖见[实机交接](skillshare-integration.md#本机交接结果)。独立源与回退流程已在副本恢复。 |
| P0 | Cindy 0177 与多账号历史归属 | Windows 源码已适配。按历史账号、SQLite 行、转录和逐线程位置核对，异地和不明归属保留在未映射项。 | 在空库重放官方迁移，用合成会话验证保留项、回执、投影、同号异库、共享引用和三个进程中断时点。已提交批次可从原号核验。[存储契约](cindy-storage-contract.md) |
| P0 | Go 正式入口逐机切换 | 本机默认入口已切到 Go 0.1.0，权威 checkout 已固定。计划任务无直接调用，SSH 两端的兼容性在本地传输上验证。 | 用四份旧批准对照原号、摘要、批次和变更标志。66 个旧日志目录的内容受访问权限限制，保留原件。生产数据继续按各原号单独核验。[升级与回退](cli-contract.md#upgrading-an-existing-checkout) |
| P1 | 配置分发与 Git | Skillshare 0.38.4 与独立 Claude Code 验证了 MCP、Hooks、子 Agent、Instructions 和 Plugins 的预览、原生加载、保留项及撤回。聚合 Junction 的 copy 故障和 merge 路径都可复现。 | 两台 Windows VM 向同一合成分支提交同一行冲突，手动合并后双方提交、同步正文及各自未托管文件均已核实。[客户端与恢复](skillshare-integration.md#claude-code-的五类配置) · [双机 Git 验收](https://github.com/SchweppesSoda/Ratel/actions/runs/48726174970) |
| P1 | 前端重开及跨设备完成证明 | T3 Nightly 6042、Paseo 0.20.3 通过各自已限定的离线重开。在线写入缺少服务端范围约束。WorkBuddy 5.12.3 外部回灌、千问办公 2.5.2 三阶段及原号续查已在合成存储验证。 | 两台 Windows VM 通过 SSH 验证了合成 Pi 记录的断连恢复。WorkBuddy、千问办公的已登录桌面历史列表均未测。[双机 SSH 验收](https://github.com/SchweppesSoda/Ratel/actions/runs/48727659489) · [应用存储](#windows-本地应用存储) |
| P2 | 旧契约和重复适配 | 已核对五类契约的调用方和历史样本，保留有调用的旧批准读取、Skill 事务核对及索引写入。 | Go 删除未使用的 worker 包装、重复错误分支和不可达的旧回执生成路径。已有历史回执继续可读。按[架构决策](architecture-decisions.md#旧契约的调用方与保留条件)复查等价替代。 |

双机 SSH 验收使用两台 GitHub 托管的 Windows VM、仅含这两个成员的临时私网和各端单独生成的密钥。两端核对 VM 硬件标识、物理存储和 SSH 公钥。Go 执行端在选中的合成 Pi 会话提交后中断 SSH，控制端得到 `unknown`。按原号执行 `status`、`verify` 并重试 `apply` 均为 `complete`，父子号一致。执行端收到两次 `apply` 请求，持久日志只记录一次实际变更。保留文件的内容、文件身份和修改时间均一致。[双端回执](https://github.com/SchweppesSoda/Ratel/actions/runs/48727659489)

其他组合在本机 OpenSSH 回环中验证。Go 控制端与 Python 0.4.0 worker 的 T3→Claude、Paseo→Pi 两组在提交后丢弃回包，原号重试只发送 `status` 和 `verify`，每组只派发一次 `apply`。Cindy 与 Orca 的 Go 双端分别保留了 2 个、3 个已完成子号，控制端与执行端各自持有批准，未选中的记录保持原样。这两组使用计数替身提供 Codex RPC。

## 版本交接

固定对照版本和样本。在各自独立副本里比较 CLI、JSON、退出码和实际变更。Windows CI 检查模块、测试、静态分析、ZIP、资源和空 PATH 下的入口。Herdr 的 Rust 对照值、来源与许可在 `internal/herdr/testdata`。真实运行时与隔离样本分别验收。每次发布和机器切换单独记录。

保留 `.agent-manager-state`、`.local-agent-manager`、`larj.*`、`lam.*`、旧计划原字节与物理身份。检查 `LOCAL_AGENT_MANAGER_LOCK_DIR` 和已选择的 `LARJ_LEVELDB_RUNTIME`。SSH 先用只读请求确认两端协议，失联后用原号查询。原实现和新实现各用独立测试副本，生产同一物理库只允许一个写入方。

## 离线联合删除的实施与验收

用户在一份本地计划中审阅并批准选中的前端会话、原生历史和关联引用，关闭相关前端后执行。Ratel 可以按需启动已核实的原生程序，例如 Codex app-server。在线删除通过运行中的前端服务执行。启用前，T3 需要在删除时核对获批的完整级联集合，Paseo 需要在删除时核对获批的原文件实体。旧操作号的查询、核验和防止重复派发始终纳入回归。

按冻结版在 Windows 上支持的前端、引擎和动作逐项验收。每组都需要从公开入口成功执行、重开验证和故障恢复的证据。只读预览、安全拒绝和单端成功分别记入对应的测试项。[会话样本](session-acceptance.md) · [各端存储与运行时](adapters.md#executables-and-data-directories)

| 顺序 | 实施范围 | 通过条件 |
| --- | --- | --- |
| 1 | Windows 本机 Cindy 与 Codex | 在同名、同项目的 A 和 B 中，`records` 能说明每条会话的归属。用 A 的前端 ID 和原生 ID 生成计划，覆盖原生会话、前端会话和引用。执行后用新进程重开两端，确认 A 消失、B 可读且原生文件逐字节一致。 |
| 2 | Cindy 的其他已支持组合和共享引用 | 加入 Codex 完整父子树、多账号同号、Claude 文件清单、Pi 软删残留、Antigravity 绑定及自动化历史。测试同一原生会话被多个前端引用。存在未获批准的保护性引用时，在首次原生写入前拦截。 |
| 3 | Paseo 和 T3 Code | 从带原生句柄的单条会话开始，逐项验证 Codex、Claude、Pi 和 Antigravity 的绑定。检查 Paseo 注册文件、T3 投影、事件及各自的恢复来源。重开产品后核对选中项和保留项。 |
| 4 | Herdr、Codex Desktop、Orca 和 Magpie | 验证 Herdr 面板与恢复副本、Desktop 多库与共享 JSON、Orca 日志与工作区版本。只有明确选入 Magpie 时，才在原生与前端完成后处理其配置和缓存。[关联范围](operation-cli.md#magpie-companion-cleanup) |
| 5 | 跨主机联合操作 | 在已通过的本地组合上接入 SSH。T3、Paseo 由所属执行机核验两层结果。Cindy、Orca 保留控制端和执行端各自的批准，控制端按原号独立取得执行端完成证明。覆盖新旧两端组合、错主机、断连及回包丢失。 |

**执行顺序**

1. 从 `records` 的同一份关系数据生成 `delete plan`。独立解析每台机器、账号和实例的可执行文件、Agent home 与会话目录。冻结物理库、完整 ID、依赖关系、应保留的记录及恢复来源。每个子批次绑定父操作、存储、动作和摘要。新出现的子会话或引用使相关批准失效。
2. `delete apply` 校验原号、摘要和关闭确认，按固定顺序取得各库的写入保护，复查进程、文件身份、数据库版本及共享引用。从首次原生写入前到前端提交期间，持续防止并发替换和新增引用。先持久记录执行意图，再派发原生批次。结合原操作的提交证据和重新读取的存储确认结果。
3. 原生依赖全部确认完成后，在前端事务内复查批准范围，提交选中的会话及引用，核对保留项。各库分别记账。对一次操作涉及的多个原生批次，只要还有结果未明的依赖，就保留相应前端引用。一步式 `delete run` 复用同一执行顺序。
4. 中断后用原号运行 `operation status` 和 `operation verify`。已完成的批次直接跳过，已派发且结果未知的批次只核验。仅在原批准仍有效且能证明剩余批次尚未开始时续做。证据不足时记录 `unknown`，保留已完成的批次、`modified` 和 `mutation_started`。范围变动时只对剩余目标重新制订计划并取得批准。[联合锁恢复](operation-cli.md#joint-cli-reservation-recovery) · [T3 部分完成后的恢复](operation-cli.md#partial-t3-recovery)

**每组必测的中断点**包括原生派发后丢失回包、原生完成后前端提交前退出、前端提交后回执写完前退出。重启后核对实际派发次数、两端数据和原号累计结果。另测两个进程同时执行、同路径换实体、未选记录变化和新增引用。完整成功要求所有批准的批次均已核实，所有保留项通过复查。

### Windows 本地 Codex 联合计划

Go 入口使用 `records` 确认前端与原生 ID 的对应关系。沿用同一组绝对路径，给 `delete plan` 增加 `--engine codex --codex-bin <exe>` 和精确的 `--record-id`。每份计划只覆盖一个已核实的物理 Codex home 和一棵会话树。前端绑定与选择方式如下。

| 前端 | 显式绑定 | 选择与限制 |
| --- | --- | --- |
| `--client cindy` | `--cindy-root <profile> --cindy-db <db> --cindy-codex-home <home>`，查询时也传 `--engine codex` | 分别传入当前前端会话 ID 和原生根 ID，有后代时逐一追加原生 ID。要求单库。外置 home 使用目录排他保护。内嵌 home 在原生执行期间监测配置根下的直接成员，核实原生完成后冻结目录成员，重新核对账号与恢复证据，再提交前端数据库和完成事件。 |
| `--client paseo` | `--paseo-bindings <json>` | 选择一个已绑定的 agent ID。要求平铺的注册文件、独立的运行程序和存储目录。 |
| `--client t3code` | `--t3code-bindings <json>` | 选择绑定中的前端线程 ID。逐个核对实例设置、原生句柄、投影、事件和工作流依赖。 |
| `--client herdr` | `--herdr-bindings <json>` | 选择完整原生 ID 或精确面板定位符。核对当前布局、历史和可恢复快照。未选的同号面板会阻止执行。 |
| `--client orca` | `--orca-root <profile>` | 选择完整前端会话 ID。`records` 归并已核实的离线配置、工作区、标签和恢复来源，列出来源文件和修订号。未知布局、额外恢复文件或归属证据不足时报告不完整。联合写入另行核对托管账号、其他配置、工作区版本、自动化引用及原生线程。 |
| `--client native`（Codex Desktop） | `--codex-home <home>` | 传入原生树中每个完整 UUID。核对本地目录库、全局 JSON 及备份、全局 SQLite 及其退役副本。保留远端同号记录。 |

计划在当前 checkout 的状态目录保存原件。`--out <plan.json>` 在所有参与存储目录外生成同一份批准的副本。核对 `selection`、`frontend`、`actions` 和 `child_batches` 后，用父号和父摘要执行。已授权一步执行时，`delete run` 接受相同选择及 `--yes --clients-closed`，并生成 `.run.json` 回执。

T3 Web 的旧链接可以从浏览器 IndexedDB 重新显示正文。要将一个本地浏览器缓存纳入 Windows 离线联合删除，在 `larj.t3code-bindings.v1` 顶层显式加入 `web_cache` 对象。将 `browser_binary` 设为实际浏览器程序的绝对路径，将 `database` 设为该浏览器配置目录下 `IndexedDB/http_127.0.0.1_<端口>/` 中 `t3code:connection-runtime` 对应的 SQLite 文件绝对路径。先关闭浏览器和 T3。核对计划中 `frontend.web_cache` 的文件、`actions` 中的环境 ID、线程 ID 和命中行数。新绑定需要重新生成计划并批准。

执行器按环境 ID 和完整前端线程 ID 定位 `thread` 缓存键，在私有副本上验证其余行的摘要。只有原生批次确认完成后，才将浏览器缓存、T3 数据库与前端回执一并提交。绑定文件省略 `web_cache` 时，浏览器缓存保留在批准范围外。其他浏览器配置、来源、LevelDB 和 Electron 桌面缓存需要各自的绑定与验证。遇到活动侧车、文件替换或未知结构时，先按原号核验执行状态。

如需同时处理 Magpie，先从待审计划用 `environment magpie-cleanup prepare` 绑定明确的配置根、缓存根与实际运行文件，再以原选择加 `--magpie-bindings <json>` 生成新计划。核对 `magpie_evidence.counts` 和新增的各库批次，使用新父摘要授权。原生与前端均确认完成后，才按库处理选中的 Magpie 数据。原号核验会分别列出这些批次及累计变更。[Magpie 绑定和影响范围](operation-cli.md#magpie-companion-cleanup)

```text
ratel delete apply --operation-id <parent-id> --plan <plan.json> --authorized-plan-sha256 <parent-sha256> --clients-closed --json
ratel operation status --operation-id <parent-id> --json
ratel operation verify --operation-id <parent-id> --json
```

前端取得排他保护并复查范围后才允许派发原生子号 `-1`。只有原生存储与原号完成证据相符，前端子号 `-2` 才能提交。中断后保留默认计划、原号日志和锁。原号 `verify` 可重新核实已派发的批次。若 `-1` 完成而 `-2` 缺少提交证据，查看两批的 `status`、`modified` 和 `mutation_started`，保留前端引用。原号仍为 `unknown` 时，先查明已提交范围，再对剩余目标取得新的批准。

### Windows 本地 Claude、Pi 和 Antigravity 联合计划

使用上表对应前端的配置根、数据库或绑定清单。用 `records` 复核映射，按下表选择一个引擎并为每个准确 ID 重复传入 `--record-id`。原生侧与前端侧分别确认运行文件、物理存储和保留项。Paseo 与 T3 从各自启动配置及实例设置取得运行文件，显式覆盖值必须与已核实的绑定一致。

| 引擎 | 前端与选择 |
| --- | --- |
| `--engine claude` | Paseo 选 agent，T3 选线程。Herdr 使用 `--claude-bin` 和原生 UUID。Cindy 提供 `--claude-config-dir`、`--claude-bin` 及前端和原生两个 ID，核对历史 Anthropic 绑定、转录和伴随文件。Orca 指定 `--claude-bin` 和前端会话 ID，核对本地启动账号、句柄链及单条无分叉转录的末尾游标。 |
| `--engine pi` | Paseo 选 agent，T3 选线程。Herdr 使用 `--pi-bin` 和原生 UUID。Cindy 指定单库、`--pi-bin`、前端 ID 和原生 UUID。核对启动配置中的 Agent 目录、独立会话目录、会话路径、文件头和保留文件。已删除的 Cindy 行缺少指针时，必须分别选中前端行和无引用的转录。 |
| `--engine antigravity` | Paseo 选 agent，T3 选线程。Cindy 使用 `--antigravity-root`、`--antigravity-bin` 和本地桌面插件会话 ID。核对安装身份、会话索引、轨迹及恢复文件。 |

按相同父号执行、查询和核验。原生子号已有派发迹象时先核验，无法证明完成则保留前端引用和累计变更。缺少原目录物理见证的历史 Pi 操作可以在 `status` 中保留已完成的历史结果，当前 `verify` 和重试仍可能返回 `unknown`。远端 Codex 计划另见 [SSH 控制端与执行端](operation-cli.md)。

### Windows 本地应用存储

千问办公用 `--client qwenwork --qwenwork-root <profile> --qwenwork-sdk-root <sdk>` 查询，以完整 Desk 聊天 ID 生成计划。CN 2.5.2 的 SDK 1.0.55 可在新进程读回保留会话和消息。Go 按 `sdk`（文件）、`native`（会话库）和 `app`（Desk 应用库）保存三个子批次。应用事务回滚后前两个子号仍为 complete，Desk 绑定可继续显示 accepted。按原父号和摘要续做已在合成库验证，只有应用阶段再次提交。[厂商版本](https://docs.qwenwork.cn/release-notes/desktop)

WorkBuddy 以 `WORKBUDDY_CONFIG_DIR` 绑定启动首根，逐根传入 `--workbuddy-root`，同号时选择完整的 `record_key.value`。Windows 5.12.3 的历史迁移服务还可从 `%APPDATA%\WorkBuddy\codebuddy-sessions.vscdb` 恢复当前库中缺席的记录，扩展历史目录缺失时仍会写入。新批准冻结这一路径。文件已存在或不可核实时保留预览，文件在规划后出现则停止写入。已完成的旧批准保留历史结果和累计批次，缺少原漫游路径时重新核验返回 unknown。[厂商版本](https://www.workbuddy.cn/docs/workbuddy/Changelog)
