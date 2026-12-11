# Ratel 架构决策

按改动范围查阅[上游证据](upstream-benchmarks.md)、[分发与交接](skillshare-integration.md)、[客户端与恢复](manager-integration.md)和[路线图](go-migration-roadmap.md)。日期按新加坡时间。每次改变职责、引入长期依赖或发现已发布接口不兼容时，补充日期、依据、影响及退出方法。

## 2026-12-11 · 已采用 · Windows 个人工具

少量电脑上，同一个前端可启动多个运行时，共享目录也可能被多个账号读取。主线发布独立 Go CLI，保留本地 `python-dev` 作为实验和行为对照。只在已有使用场景下增加适配。盘点只取元数据，分别记录安装渠道、实际 BIN、Agent Home、会话目录、物理对象和认证结果。

只有得到用户决策、能明确减少维护工作且有可演练退出路径的工具才成为长期运行依赖。优先稳定的官方可执行文件、配置和结构化输出。产品升级先复核本次操作涉及的字段、写入和恢复语义，在临时副本复现差异后调整适配器。版本号仅作证据。实机切换单独安排，保留原入口、状态与回执。

## 2026-12-11 · 已采用 · Skillshare 负责通用分发

安装、更新、卸载、项目范围、多目标同步、安全扫描、Git 及配置分发需要持续跟进各客户端。采用官方 [Skillshare](https://github.com/runkids/skillshare) CLI，用户及 Agent 可直接操作。新增 MCP、Agents、Hooks、Plugins、Instructions 或 Skills 需求先查当前稳定版的具体目标和作用域。复现通用缺口后优先反馈上游。仅为实际缺口增加小型适配。

权威内容留在各自 Git 库。每个物理目标及每个配置条目只有一个写入方。Ratel 负责源内路径与业务策略、实机加载证据及历史事务核对。`work-skills` 直接使用 Skillshare，业务依赖检查独立运行，移除对旧 Ratel Python 包及其启动器的依赖。普通部署退出双写，旧批准不能转换为同步授权。出现非托管对象误改、冲突处理变化、上游失维或格式封闭时暂停该目标。保留源、配置、清单、回执和独立备份，核实链接与副本差异后逐项撤回，按[交接步骤](skillshare-integration.md)从独立源恢复。

## 2026-12-11 · 已采用 · 按需使用 Magpie 路由

按仓库声明、锁定远程 Skill 版本、分发原生 MCP 与 Hook 配置，默认交给 Skillshare。多个客户端需要共用 OAuth 授权、本地 MCP 进程或精简 Skill 索引时，直接使用 Magpie CLI。已有 Magpie Library 管理的资源继续通过原入口维护。两者均为对应操作的外部工具，Ratel 的构建、源审查与加载核验可独立运行。

同一目录存在不同名称的入口时，也要检查写入范围。例如 Skillshare 的整根链接与 Magpie 在该根生成的索引会重叠。需要切换时，先核对两个工具实际写入的路径、条目和读取它们的客户端，再走既有交接流程。退出路由时用 Magpie 恢复直连，并在目标客户端核对可见工具和实际加载的 Skill 正文。[能力、命令与交接](skillshare-integration.md)

## 2026-12-11 · 已采用 · 记录操作由 Ratel 控制

前端任务、原生会话、远端执行设备及本地缓存各有生命周期。账号当前有效、文件同名或命令成功都不足以证明历史归属和完成。沿用[操作协议](agent-operation-contract.md)，冻结实际运行时、物理库、选择集和授权，原生完成后才处理前端，保留累计变更、已完成批次、锁和可重查的回执。写入受阻时保留引用，通过原操作号复核。

仅在官方接口能约束相同对象和范围、提供可独立验证的完成证据并通过中断回归后，才替换相应存储适配器。退出时先停写并查清在途操作，在副本验证新旧读回结果，按库切换唯一写入者。

### 旧契约的调用方与保留条件

2026-12-11 按现行 Go 入口、冻结的 Python 0.4.0 和本机可读交接证据复查。涉及真实存储的样本保留原号及原摘要。

| 契约 | 当前调用与最近可核对的证据 | 维护决定 |
| --- | --- | --- |
| `larj.*` 父子计划、事件和回执 | Go 的 Cindy、Paseo 和维护操作仍创建其中的格式。原号查询读取现行与历史批次。交接备份核对了 38 份父计划、61 个子批次，另以旧实现生成的合成批准检查累计变更。 | 由所属适配器核验，通用 `state` 仅压缩能验证的子日志。遇到旧 Orca v2 子计划保留原件，已存在的回执仍可读。[状态维护](state-maintenance.md) |
| `.local-agent-manager`、`lam.state-store.v1` | checkout 下的分区保存物理库绑定、锁与日志，写入器和 `state inventory` 仍使用。交接清单有 23 个分区，另有 66 个历史日志目录未能读取。 | 原 checkout 是恢复入口。不能用可读样本推断其余操作已终结。[升级与回退](cli-contract.md#upgrading-an-existing-checkout) |
| Skill 配置、清单和历史事务 | 四套旧状态共记录 22 笔 committed、2 笔 rolled_back。合成 v2 配置仍能由 `skills explain`、`skills audit` 读取。客户端绑定与验证使用 v3。 | 继续提供原事务 `skills recover` 和源内审查。通用分发及撤回直接使用 Skillshare。[事务核对](manager-integration.md) |
| Codex 聚合索引 | 当前 Go 仍能在合成库生成仅含 `repair_legacy_index` 的新计划。它绑定原文件实体、待移除行及所有保留字节。 | 保留专用写入和回执。官方会话删除未提供等价的旧索引行修复。[索引判定](findings.md) |
| Python SSH worker | Go 控制端仍能与冻结 Python 的 `lam.remote-records.v1` 通信。原生单项在真实 OpenSSH 回环中提交后丢失回包，两端组合都能按原号复核，邻居保留。 | 保留基础握手和原号读取。新联合操作继续协商 `ratel.remote-offline-codex.v1`。独立设备的验收单列在[维护路线](go-migration-roadmap.md)。 |

千问办公 SDK 可读写它自己的会话文件，Desk 绑定和原生库的提交仍需独立证明。Paseo 的在线删除按 ID 操作，T3 的在线命令不能冻结完整级联。两者继续使用已验收的离线范围。只有官方接口能在原号下复现同一保留项、累计批次和中断恢复时，才撤掉对应的 Ratel 适配。[客户端契约](adapters.md)

## 2026-12-11 · 已采用 · 对标按需复查

Skills Manager、AgentManager、LazyAgents、CC Switch、Aith、Session Steward、Agent Session Cleaner 提供设计样本。mise、uv 可在已有环境显式诊断时选用。Cindy 是直接适配对象。额外的中央库、凭据副本、安装器或记录写入者会增加交接成本。对标不引入这些程序或其内部 API。Cindy 0177 的测试夹具保留上游 SQL、来源、许可证和 NOTICE。[Cindy 存储契约](cindy-storage-contract.md)

日常维护从对应证据条目开始。目标客户端、配置格式、凭据刷新、目录绑定或回执语义变化时复查相关条目。审查新增自研逻辑的调用方和退役条件，成熟替代通过隔离验收后及时删除重复入口。若上游出现长期维护、响应或兼容性风险，验证替代成本并由用户重新决定依赖。
