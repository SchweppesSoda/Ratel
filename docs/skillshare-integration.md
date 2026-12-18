# Skillshare 接入与交接

采用官方 Windows 可执行文件。2026-12-11 核对 [v0.38.4](https://github.com/runkids/skillshare/releases/tag/v0.38.4)，amd64 ZIP 的 SHA-256 为 `d500be70ec6acce5061dd4e2656a71fe104d9291a8d606e701a30c5b84c9ccae`。安装时按实际架构取当期稳定版和 checksums.txt，用 `Get-FileHash` 复核，解压后以绝对路径运行 `skillshare version`。Ratel 发行包独立，通用分发直接调用 Skillshare。详见[选型依据](upstream-benchmarks.md)。

## 职责与退役

| 原工作 | 去向 | 边界 |
| --- | --- | --- |
| Source、Import、Deployment、Synchronization、版本管理 | A · Skillshare | 独立源用 link，第三方用 install/update/uninstall，目标与过滤在上游配置，Git 只覆盖选定源。 |
| Discovery、Explain、Client Binding、Client Verification、Runtime Evidence | B · Ratel | 比对物理目录、同名正文、实际 BIN/Home、前端与 Python 证据。[命令与恢复](manager-integration.md) |
| Audit、Doctor、Python Dependency Audit | A/B/C · 分工 | 上游安全扫描与配置诊断。Ratel 静态检查本源的资源授权及直接依赖声明，复查客户端证据。业务源自己验证实际解释器、包和脚本。 |
| Plan、Apply、替换、收编、备份修剪、Global Delete | D · 退役 | 删除通用写入器和旧参数。上游 dry-run 供复核。修改独立业务源、移除其他来源的对象和清空历史备份各自需要授权。 |
| Manifest、Ownership、Recover | E · 保留历史读取和核对 | Ratel 对原事务做受约束的状态对账。交给 Skillshare 的目标由它独占写入。Magpie 路由入口、Antigravity 发现清单和 Cindy 私有桥接按各自写入范围核实。 |

## 按项目选择 Skillshare 或 Magpie

Ratel 采用 Skillshare 分发项目配置。可以在一份配置中按目录筛选 Skills、选择共用的 MCP 服务，或把配置和远程 Skill 锁文件随仓库提交，用于复核部署差异和版本。Magpie Library 也能按项目和 Agent 分配资源。选用 Magpie 管理某个目标前，先按交接流程明确写入归属。[Skillshare 多项目配置](https://skillshare.runkids.cc/docs/how-to/recipes/many-projects-one-config/) · [Magpie Library](https://usemagpie.ai/docs/library)

| 场景 | 管理差异 |
| --- | --- |
| Skills 较多 | Magpie 的 Skill Router 可把多个 Skill 的描述收进一个索引，Agent 按需读取，常用项可保留独立入口。Skillshare 的项目过滤决定哪些 Skills 部署到该目录。[Skill Router](https://github.com/yetone/magpie/blob/main/docs/subsystems/skill-router.md) |
| 多个 Agent 调用 MCP | Skillshare 可以分发同一个 HTTP 服务地址，登录由各客户端处理。支持的服务可在 Magpie 集中完成 OAuth 授权。开启 MCP Router 后，多个 Agent 还可复用一个本地 stdio 进程。依赖启动目录识别仓库的服务应选 direct，因为共享进程不按项目隔离。[Skillshare MCP](https://skillshare.runkids.cc/docs/how-to/daily-tasks/sharing-mcp/) · [MCP Router](https://usemagpie.ai/docs/mcp-router) |
| 跨客户端使用 Hooks | Magpie 可将通用事件及匹配条件转换成受支持客户端的原生配置。本机版本的项目 Hook 帮助明确列出 Claude Code 和 Codex 的目标文件。Skillshare 可查看各目标的原生定义，预览变更并恢复备份。[Magpie Library 实现](https://github.com/yetone/magpie/blob/main/docs/subsystems/library.md) · [Skillshare Hooks](https://skillshare.runkids.cc/docs/reference/commands/hooks/) |

2026-12-11 在本机 Windows PowerShell 运行 `magpie.com --version` 得到 `0.1.5985`，`magpie.com library project --json` 返回可解析的项目列表。以下是只读查询，`.` 指当前已登记的项目目录。

```powershell
Get-Command magpie.com
magpie.com library project help
magpie.com library project skills . --json
magpie.com library project server list . --json
magpie.com library project hook list . --json
```

项目帮助列出 `project skill add`、`project server add` 和 `project hook add`，可用 `agents=codex,claude` 指定客户端。本次核实了命令入口与只读查询，实际分配、登录复用和客户端加载仍需针对选定项目验证。

## 从独立源开始

以下示例用于新配置和已确认的空目标。已有安装先查 `skillshare target list -g --json`，核对所有物理目标、已有清单和自动任务。`init` 带目标时可立即同步。既有共享根先走下文的交接。将示例路径换成本机实际目录。

```powershell
skillshare init --source D:\AgentSources\skills --no-targets --no-copy --no-skill --no-git
skillshare link D:\Repos\Ratel\skills --name _ratel --enable -g
skillshare link D:\Repos\work-skills\skills --name _work --enable -g
skillshare target add universal D:\Profile\.agents\skills -g
skillshare target universal --target-naming standard -g
skillshare target list -g --json
skillshare sync -g --dry-run --json
```

检查 `details`、逐目标 error/warnings、顶层 warnings、预期数量和同名路径。通过后执行 `skillshare sync -g --json` 并读回实际路径。显式添加的目录要存在，非惯用结尾可能触发确认，取消时也可能退出 0。项目内用 `skillshare init -p --targets universal`，放入 `.skillshare/skills/`，先 `skillshare sync -p --dry-run --json` 再 `skillshare sync -p --json`。项目和全局 init 的参数不同。

- Windows 默认从 AppData 下的 `skillshare` 解析配置、数据、状态和缓存。各自的绝对 `XDG_CONFIG_HOME`、`XDG_DATA_HOME`、`XDG_STATE_HOME`、`XDG_CACHE_HOME` 可独立覆盖，`SKILLSHARE_CONFIG` 指定配置文件。检查 `config.yaml` 中 `sources.skills`、`follow_source_links`、`targets.<id>.skills.path/mode/target_naming` 和实际 `registry.yaml` 位置。常规加载可能迁移旧内嵌登记。备份配置、登记、日志、目标 `.skillshare-manifest.json` 和源。项目另有 `.skillshare/config.yaml`。
- 一个聚合根下一层链接到各库的 `skills/`。`link --enable` 打开跟随直接链接。默认 flat 可生成 `_work__name`，standard 在名称唯一时保留原名，适合依赖同级相对路径的业务库。冲突时可能改用长名称，先解决重复 frontmatter，复查引用和原生选择。外部 Git 源由各库维护版本，逐机重建链接。检查 `git_root`，避免把绝对路径、私有源或凭据加入共享配置。
- `merge` 逐项链接，优先用于混合根。Windows 全局通常创建 Junction，项目可用相对 SymbolicLink。`copy` 是独立目录，需核对偏差和清单。`symlink` 把整个目标指向源，仅适合专用空根。先保留既有非托管数据，冲突逐项处理。避免在混合根使用 `--force`。
- 官方 `install` 可装本地单项和 Git 源。用 `update` 更新由它跟踪的源。`uninstall` 会移入上游回收区，`--json` 会跳过确认，先检查 `--dry-run`。各库的链接源、源内容和客户端残留需分别核对。`pull` 可触发目标同步，`push` 可提交源。
- 安全审计用 `skillshare audit -g --format json` 或选定路径。检查阈值、告警和 scanErrors。`doctor -g --json` 的 `checks` 与 `summary` 需一起看。上游对跨目录引用的报告与本源逐路径许可同时核对。不要把整类告警静音。

## 客户端矩阵

下列为官方文档、[上游目标表](https://github.com/runkids/skillshare/blob/v0.38.4/internal/config/targets.yaml)、[Cindy 源码](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/src/main/maker-host/shared-global-skills.ts)及本机两库的 v3 配置所见候选。`~` 按选定运行账号解析。Ratel 自带配置只登记 Codex 观察点。业务库各 adapter 和历史证据供定位，须逐机复验。

| 客户端 | 发现和部署判断 |
| --- | --- |
| [Codex CLI](https://developers.openai.com/codex/skills) | 用户 `~/.agents/skills`，项目从当前目录到仓库根逐层查 `.agents/skills`。codex 和 universal 可同根，选一个写入。检查独立 CODEX_HOME 及旧私有入口。 |
| Codex Desktop | 业务库以共享根作观察点。按桌面包、实际 app-server、工作区和账号核实，另验菜单。 |
| [Claude Code](https://code.claude.com/docs/en/skills) | 用户 `.claude/skills` 与项目同名相对目录，核对 CLAUDE_CONFIG_DIR 和命令目录名。 |
| [Pi](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/skills.md) | 用户 Agent 根下 skills、项目 `.pi/skills`，也查共享用户及项目祖先根。业务配置将私有 Pi 目录排除。 |
| Cindy Codex | `maker-host/codex-global-skills.ts` 可在实际 Home 生成 xdt-agents、xdt-codex 桥。只向确认的共享根分发，保留产品桥。 |
| Cindy Claude Code | 共享到 Claude 的方向还取决于既有目录或会话。跨 Agent 开关只控制部分方向，项目可双向桥接。核实实际 Claude 配置根和菜单。 |
| Cindy Pi | 检查用户共享根、项目祖先和 `.pi/skills`，核实本地、访客或远程运行根。独立 Pi 的验收仅适用于该实例。 |
| [WorkBuddy](https://www.workbuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/FAQ) | 业务配置取 WORKBUDDY_HOME 下 skills，常见 `~/.workbuddy/skills`。以产品配置确认后加自定义目标，另查原生权限。 |
| [CodeBuddy Code](https://www.codebuddy.ai/docs/cli/skills) / [IDE](https://www.codebuddy.ai/docs/ide/Features/Skills) | CLI 用户及项目 `.codebuddy/skills`。IDE 有工作区依据，用户根待实测。 |
| [Antigravity](https://antigravity.google/docs/customization-discovery/) 与 T3 | 用户 `~/.gemini/config/skills.json` 和项目 `.agents/skills.json` 参与发现。CLI 另有优先级更高的目录。T3 菜单与原生清单分别验，现有清单保留给客户端。 |
| T3 Claude | 按启用实例的 settings、BIN、Home 与实际扫描根判断。 |
| [Qoder](https://docs.qoder.com/cli/Skills) / [CN CLI](https://help.aliyun.com/zh/lingma/qoder-skills) | 用户分别 `.qoder/skills`、`.qoder-cn/skills`，项目 `.qoder/skills`。 |
| [Lingma](https://help.aliyun.com/en/lingma/guide-for-using-skills) / [QoderWork](https://docs.qoder.com/qoderwork/skills) | Lingma 用户及项目 `.lingma/skills`，QoderWork 文档为 `~/.qoderwork/skills`。核对实际地区版和覆盖值。 |

MCP 源码支持独立 Codex 的 config.toml、Claude 的 .claude.json 与项目 .mcp.json、Pi 的 mcp.json 等特定格式。先核对 `skillshare sync mcp --dry-run --json`，按目标复核 transport、变量引用、条目所有者和冲突。Agents/Subagents、Hooks、Plugins 和 Instructions 按上游支持的类型、账号及作用域单独预览。`sync --all` 需另加 `--plugins` 才会调用原生插件安装器。Cindy 的数据库、加密 headers、订阅账号、会话注入与 SkillHub 由 Cindy 管理。[源码依据](upstream-benchmarks.md)

## Windows 隔离证据与升级验收

2026-12-11 在独立用户、AppData、XDG、临时目录和源副本验证。保留下面的行为作为复测断言。

- 官方包将 Ratel 与业务库完整副本按 standard 部署为原名 Junction，同级引用可达。另一个样本混合两库的入口和第三源，更新正文后链接可见，移走源后 dry-run 与实际均识别过期链接。非托管文件、实体目录、外部 Junction 及符号链接保留。同名外部目录与 Junction 有 warning 但退出 0。重复声明名可同时落盘并触发改名，原生选择待证。
- 同根 codex 与 universal 的计数按目标累加。项目测试创建了相对符号链接，全局专用 symlink 模式创建整根 Junction。普通目录 copy、内容更新、backup 和向空位置 restore 成功，非空恢复预览拒绝。
- 聚合源的第一层是 NTFS Junction、Skill 在其下一层时，0.38.4 的 copy 预览和执行均因 `failed to resolve checksum root` 返回 1，目标没有生成副本。同一源及目标切到 merge 后，正文与源文件的物理身份一致。第一层换成目录 SymbolicLink 时，copy、更新及撤回均通过。需要独立副本时可选已验证的普通目录，再用内容摘要复查。[校验根实现](https://github.com/runkids/skillshare/blob/v0.38.4/internal/sync/sync.go#L261-L269)
- 无效目标为普通文件时预演和实际都返回 1，另一目标已成功写入。逐项回读后再重试。dry-run 没有冻结审批和跨目标回滚语义。业务源完整副本触发 Doctor 的 `reference-escapes-root`，需要源策略逐条复核。路径 audit 即使有高等级告警也可能按 CRITICAL 阈值退出 0。
- 两台 GitHub 托管的 Windows VM 各用自己的凭据修改同一合成 Skill 的同一行。第二台的 `skillshare push` 保留本机提交并返回 1，`skillshare pull` 撤销冲突合并并返回 1，目标保留上次同步的正文。进入源目录用 Git 核对三个冲突阶段、合并并提交，再执行 push、pull 和同步。两端读回相同正文，合并提交保留双方父提交，各自的未托管文件保持原样。[双机验收](https://github.com/SchweppesSoda/Ratel/actions/runs/48726174970)

### Claude Code 的五类配置

Skillshare 0.38.4 与 Claude Code 2.1.337 在 Windows 上逐类使用独立目标。每次先预览并核对原文件，再同步、启动新的 Claude 进程并撤回。正文的证据来自仅接收合成请求的本地端点。

| 资源 | 客户端加载证据 | 撤回与保留项 |
| --- | --- | --- |
| MCP | 客户端与隔离的本地服务完成初始化并调用 `tools/list`。 | 新进程读回服务列表，原有配置字段保留。 |
| Hooks | `SessionStart` 通过 Git Bash 执行并写出标记文件。 | 撤回后再次启动，标记文件摘要不变，原有环境设置保留。 |
| Agents / Subagents | 指定分发的子 Agent 后，实际请求含其独有正文。 | 新进程查不到已撤回项，原有手工 Agent 仍可见。 |
| Instructions | 单文件 extra 的 `prepend` 使共享正文及原 `CLAUDE.md` 正文一起进入请求。 | 撤回后原文件逐字节恢复，新请求仅含原文。 |
| Plugins | 原生插件安装后，新进程列出插件和它的子 Agent，实际请求含插件 Agent 正文。 | 卸载后新进程的插件及 Agent 列表均无该项，独立环境字段保留。 |

Windows 全局 Instructions 的 `import` 会生成形如 `@D:\…` 的引用。同步报告成功，但该版本 Claude 的实际请求缺共享正文。同一个文件分别用正斜杠绝对路径、`~/` 或相对路径引用，客户端都加载了正文。该组合使用已验证的 `prepend`，升级后再复查生成路径。其他客户端、账号和作用域应分别核验。[上游写入实现](https://github.com/runkids/skillshare/blob/v0.38.4/internal/sync/extras_file.go#L297-L313)

## 本机交接结果

2026-12-11 已在当前 Windows 用户下从独立备份完成切换。旧记录的 24 笔事务均已结束。74 个原链接按物理身份留存。最终 Skillshare 配置直接写入共享根 21 项、WorkBuddy 18 项、Antigravity 20 项。三个目标的清单和正文摘要均已核对，最后一次预演没有待处理的变更。Codex 私有目录另保留 10 个指向同一权威正文的旧入口，供已打开的聊天按原路径读取。

Cindy 0.1.172 在现有 Claude 用户根内创建从共享根到 Claude 的投射。本机将 18 个业务入口交给该桥，保留产品新建的 3 个 Ratel 入口。今后的同步只登记上述三个 Skillshare 目标。已有 Claude 根时，即使跨客户端反向同步开关关闭，仍要核对这个方向。移除 Skillshare 目标可能将链接转换成副本，交接时应先在隔离拓扑演练并核对实际正文。[Cindy 投射实现](https://github.com/makecindy/cindy/blob/v0.1.172/apps/desktop/src/main/maker-host/shared-global-skills.ts)

| 读者 | 本机已取得的证据 | 验收边界 |
| --- | --- | --- |
| Codex CLI、Codex Desktop 包内 app-server、Cindy 包内 Codex | 各自通过原生接口列出 21 项，逐项读回正文与源摘要一致。Cindy Codex 用实际解释器跑通合成业务试算及业务库依赖检查。 | 桌面菜单和模型实际选用需单独观察。前两者的独立进程缺少 Windows 沙箱服务，未验证脚本执行。 |
| Cindy Pi | 原生 RPC 列出全部 21 个原名命令与共享根路径。 | 正文选择与业务脚本待验。 |
| Claude Code、Cindy Claude | 实机 Claude 根的 21 个投射均能定位同一源。独立 Claude 二进制在隔离 Home 的本地 SDK 列出全部 18 个业务名。 | 真实配置的初始化涉及持久状态，实际菜单、Cindy 私有会话选根和脚本待验。 |
| WorkBuddy、Antigravity | 已核对 WorkBuddy 文件投放及 Antigravity 的原生发现登记。 | WorkBuddy 只有旧菜单缓存，Antigravity 停在首次配色界面，当前菜单均待验。 |

回退先核对私有交接回执、独立源备份和同卷留存件。在副本恢复旧链接与原生发现登记时，保留已被 Cindy 投射依赖的共享入口。另一台电脑应根据其实际产品桥、菜单和运行目录重新判断。

## 交接、失败与退出

1. 停下旧写入器及其定时调用。列明源、目标、别名、所有读者、链接原语、清单和各自所有者。保存独立备份、版本、旧配置和事务证据。先按原号核对未完事务。旧 create-only 权限不能授权自动同步或修剪。
2. 在隔离副本按上述断言预演，核实每个目标都有预期结果。对同名旧链接、手工目录、Cindy 桥及共享清单逐项取得处置授权。选择单一物理写入者，在新空根或已获准交接的目标同步。禁止用整根替换来处理局部冲突。
3. 逐项读回物理对象、正文和资源，逐客户端重启或新开会话验证六类证据。失败时停止其他批次，保留成功项和失败项，先确认当前清单与内容。独立备份先还原到空位置核对，再按授权恢复所需对象。
4. 退出先冻结同步，导出配置和清单，对比独立副本修改，逐项解除已确认归属的链接，由权威源重建。保留原日志至全部读者验证完成。升级看稳定版发布说明与上述源码入口，复跑相同隔离场景并更新有变化的证据。
