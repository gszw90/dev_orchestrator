# AI Dev Orchestrator 技术方案

> 日期：2026-11-19　状态：待评审　需求：[prd.md](prd.md)
> 本文只讲方案；实现细节见 [spec.md](spec.md)。

## 1. 背景

| 事实 | 对设计的影响 |
|---|---|
| 仓库为空项目：只有 `main.go` 示例与 `go.mod`（Go 1.26），无既有模块可复用 | 从零搭建，按 [CONSTITUTION](../../CONSTITUTION.md) 最小化抽象 |
| PRD 定位为个人工具、单程序运行，多设备协同不在本期 | 不需要分布式调度、共享存储、消息队列 |
| 本机已有 `gh`、`codex 0.169`、`claude 2.1.x`；`codex exec` 支持 `--output-schema/--sandbox`，`claude -p` 支持 `--json-schema/--permission-mode` | Coding Agent 可直接产出结构化结果，可用 CLI 自带沙箱做隔离 |
| 飞书机器人可通过长连接接收卡片回调 | 不需要公网端口 |
| Issue、评论、仓库文件为不可信输入 | 验证规则、推送、合并权限必须在 Agent 改不到的地方 |

## 2. 目标与非目标

**目标**
- 跑通 PRD 全链路：Issue 同步 → AI 分析 → 飞书确认 → Agent 开发 → 验证 → Draft PR → CI → Review → 修复 → 合并审批 → 合并 → 关闭 Issue → 归档。
- 服务随时被杀、重启后不丢任务、不重复做已成功的外部操作。
- 内部 AI、Coding Agent、GitHub 身份均可通过配置切换。

**非目标**
- 多设备 / 多实例协同；Webhook；管理界面；自动合并；容器隔离；GitHub App 身份（预留配置入口，不实现）。

## 3. 技术栈（新增）

| 组件 | 用途 |
|---|---|
| SQLite（纯 Go 驱动 `modernc.org/sqlite`） | 任务、审批、执行记录持久化；无 cgo，无需部署数据库 |
| 飞书官方 Go SDK（`oapi-sdk-go/v3`） | 长连接收卡片回调、发送与更新卡片 |
| `entgo.io/ent` | ORM：表结构以 Go 代码定义并生成类型安全的查询；启动时自动迁移；后期换 MySQL/PostgreSQL 只换方言 |
| `openai-go` v3、`anthropic-sdk-go` | 内部 AI 调用的官方 SDK，分别对接 OpenAI 兼容服务与 Anthropic；各自封装为适配器，后期加协议只加适配器 |
| `go-github` v93 | GitHub REST 调用（Issue、PR、Checks、合并、评论） |
| `yaml.v3` | 配置文件解析 |

## 4. 关键设计决策

| # | 决策 | 理由 | 放弃的方案 |
|---|---|---|---|
| D1 | 单进程模块化单体 + SQLite | 个人单机，SQLite 的事务、唯一约束足以保证不重不丢；零部署 | PostgreSQL + Docker：多一个需要先启动的依赖，并发能力用不上 |
| D2 | **任务状态即队列**：任务表带 `next_run_at`，调度器按状态执行对应步骤，进程内记录正在执行的任务防并发；人工等待态不可调度 | 一张表回答"任务在哪、下一步做什么"，无需额外 job 表；单进程下重启即清空执行中标记，无需租约 | 独立 job 表：状态与作业两处维护，易不一致 |
| D3 | **每一步可安全重跑**：步骤开始前先查外部结果（PR 是否已建、提交是否已推、PR 是否已合并） | 崩溃恢复只需"把中断的那一步再跑一遍"，无需分布式事务 | Agent 进程脱离托管并重新挂接：复杂、收益小 |
| D4 | **Outbox**：飞书消息、GitHub 评论与状态迁移同事务写入 outbox，由发送器异步投递并带去重键 | 状态已变但通知没发出的情况可自动补发；重发不重复（飞书 `uuid`、评论隐藏标记） | 迁移后直接调用外部接口：崩溃时状态与通知不一致 |
| D5 | **卡片操作三重校验**：操作人必须是本人；飞书事件 ID 去重；卡片携带任务 `rev`，与当前 `rev` 和状态匹配才生效 | 防他人点击、防回调重投、防点到过期卡片（如旧版需求、旧提交） | 只按状态判断：旧卡片可能命中新状态 |
| D6 | GitHub 身份可配置（`gh` / `app`），本期只实现 `gh`：API 用 `gh auth token`，推送用本地 git 凭证 | 零额外配置；身份来源与调用分离，后期加 App 不影响业务代码 | 直接上 GitHub App：需建 App、装到每个仓库、管私钥 |
| D7 | **Agent 无推送能力**：任务工作区单独禁用 push 地址，系统用显式地址推送；Review Agent 只读 | PRD 要求推送、PR、合并只由系统执行；不依赖 Agent 自觉 | 仅靠提示词约束 Agent |
| D8 | Agent 隔离用 CLI 自带沙箱与权限模式，子进程清洗敏感环境变量 | 准入标签已限定输入来源；成本最低 | Docker 隔离：CLI 登录态难带入容器，macOS 性能差 |
| D9 | 验证规则（测试命令、受保护路径）放配置，不读仓库内文件 | Agent 能改仓库文件，不能让它决定怎么验收自己 | 约定读 `Makefile` 等：可被 Agent 篡改 |
| D10 | Review 与合并审批绑定 `head_sha` + 需求版本；合并调用带预期 `sha` | 旧审批不能放行新提交，GitHub 侧也会拒绝 SHA 不符的合并 | 只在本地比对 SHA：存在检查与合并之间的竞态 |
| D11 | 内部 AI 只实现 OpenAI 兼容与 Anthropic 两种协议，可配置多个服务，`use` 指定当前、可选 `fallback`；结构化结果本地解析校验，不合格重试一次 | 两协议覆盖 DeepSeek、OpenAI、Ollama、LM Studio、Claude；切换只改配置 | 每家接官方 SDK：依赖多、行为不一 |
| D12 | Issue 同步按 `updated` 游标拉取全部状态，本地判断准入标签 | 同一次同步可发现新 Issue、标签移除、Issue 关闭 | 按标签过滤拉取：发现不了标签被移除 |
| D13 | 查重：把同仓库近期 Issue 标题与摘要交给内部 AI 判断 | 个人仓库 Issue 量小，无需向量检索 | Embedding + 向量库：引入新组件 |
| D14 | 工作区位置与清理策略按仓库配置：清理 `none`（默认）/ `immediate` / `retain` | 用户决定；各仓库磁盘与排查需求不同，默认不删便于排查；工作区放项目内还是项目外完全由配置决定 | 全局统一策略；写死策略 |
| D15 | 本机单实例锁 | 防止同一台机器误开两个程序互相抢任务 | 不防护 |

## 5. 总体架构

### 5.1 与外部系统交互

```mermaid
flowchart LR
    subgraph 本机
        O[dev_orchestrator]
        DB[(SQLite)]
        WT[任务工作区]
        CLI[Codex / Claude CLI]
    end
    GH[GitHub API]
    FS[飞书开放平台]
    LLM[内部 AI 服务<br/>DeepSeek/OpenAI/Claude/Ollama...]
    O <--> DB
    O -- 同步 Issue、PR、CI、合并、评论 --> GH
    O -- git push --> GH
    O <-- 长连接：卡片回调 / 发送卡片 --> FS
    O -- 分析、需求、摘要 --> LLM
    O -- 启动子进程 --> CLI
    CLI -- 读写代码 --> WT
```

### 5.2 内部组件

```mermaid
flowchart TB
    subgraph 入口
        SYNC[Issue 同步器<br/>定时]
        CARD[卡片回调处理]
    end
    subgraph 核心
        WF[工作流<br/>状态迁移 + 步骤]
        SCH[调度器<br/>next_run_at / Agent 并发]
        OUT[Outbox 发送器]
        CLEAN[工作区清理器]
    end
    subgraph 适配
        GHC[GitHub 客户端<br/>身份可插拔]
        GIT[Git / Worktree]
        AG[Agent 执行器<br/>codex / claude]
        AI[内部 AI<br/>openai 兼容 / anthropic]
        FSC[飞书客户端]
    end
    ST[(Store)]
    SYNC --> WF
    CARD --> WF
    SCH --> WF
    WF --> ST
    WF --> GHC & GIT & AG & AI
    WF -- 写 outbox --> ST
    OUT --> FSC & GHC
    CLEAN --> GIT
```

- 只有工作流改任务状态；入口只负责把外部事件转成一次状态迁移。
- 外部写操作分两类：**步骤内同步执行**（推送、建 PR、合并、关闭 Issue，结果决定下一状态）与 **outbox 异步投递**（通知、进度评论，失败不影响主流程）。

## 6. 关键流程

### 6.1 Issue 受理与需求确认

```mermaid
sequenceDiagram
    participant S as 同步器
    participant W as 工作流
    participant A as 内部 AI
    participant F as 飞书
    participant U as 本人
    S->>W: 新 Issue 带准入标签且无既有任务
    W->>W: 建任务(analyzing)
    W->>A: Issue + 评论 + 近期 Issue 列表
    A-->>W: 分析 JSON（需求、验收标准、疑似重复…）
    W->>W: 存需求版本 v1，迁移 awaiting_requirement，写 outbox
    W-->>F: 发送需求卡片(rev)
    U->>F: 批准 / 修改(意见) / 暂缓 / 拒绝
    F->>W: 卡片回调
    W->>W: 校验操作人、事件去重、rev+状态 → 迁移
    W-->>F: 同步返回更新后的卡片
```

- 修改需求：意见与上一版本一起交给内部 AI，生成 v(n+1)，重新发卡片；旧卡片因 `rev` 变化失效。
- 重复策略为"自动跳过"且 AI 判定重复时，直接迁移到 `skipped`。

### 6.2 开发、验证、PR、Review

```mermaid
sequenceDiagram
    participant W as 工作流
    participant G as Git
    participant C as Coding Agent
    participant H as GitHub
    participant F as 飞书
    W->>G: 建/复用工作区（基于目标分支最新）
    W->>C: 开发（需求版本、验收标准、规范）
    C-->>W: 结构化结果
    W->>G: 验证：改动非空、受保护路径未改、测试命令通过
    alt 验证失败且未超重试
        W->>C: 带失败原因重跑开发
    end
    W->>G: 提交并推送（显式地址）
    W->>H: 查同分支 PR，无则建 Draft PR
    loop 每隔 ci_poll_interval
        W->>H: 查 head_sha 的 CI
    end
    W->>C: Review（只读，绑定 head_sha + 需求版本）
    C-->>W: Review JSON
    W-->>F: Review 卡片（outbox）
```

- 自动修复：Fix Agent 拿 Review 问题清单在原工作区修改，之后重走"验证 → 推送 → CI → Review"；修复次数、Review 轮次到上限转 `awaiting_decision`。
- Agent 返回订阅额度不足时，任务进入 `quota_paused` 并通知，由本人点"继续"恢复，不自动重试。

### 6.3 合并

```mermaid
sequenceDiagram
    participant U as 本人
    participant W as 工作流
    participant H as GitHub
    U->>W: 批准合并（卡片带 rev、head_sha）
    W->>W: 校验合并条件（需求已批、CI 通过、无阻断问题、SHA 一致）
    W->>H: Draft 转 Ready
    W->>H: Squash 合并（带预期 sha）
    alt SHA 不符 / 不可合并
        W->>W: 回到 reviewing 或 awaiting_decision
    end
    W->>H: Issue 仍打开则关闭
    W->>W: completed，按清理策略处理工作区
```

### 6.4 中断恢复原理

1. 单实例启动后，所有可调度状态的任务按当前状态立即重新调度。
2. 每一步先查外部事实再动作：工作区存在即复用；远端分支已是本地 HEAD 不再推送；按分支找到 PR 不再新建；PR 已合并直接进入关闭 Issue。
3. Agent 中断：同一工作区整步重跑，提示词告知"工作区可能已有上次未完成的改动"。
4. 外部调用失败按步骤重试（指数退避、上限），超限迁移 `failed` 并记录来源状态；失败卡片提供"重试"，从来源状态恢复。

| 故障 | 结果 |
|---|---|
| 推送后、建 PR 前崩溃 | 重启后发现远端已是 HEAD，跳过推送，按分支查 PR，不存在则创建 |
| 建 PR 成功、状态未落库前崩溃 | 重启后按分支查到 PR，直接写入，不重复创建 |
| 合并请求已发出、结果未落库 | 重启后查 PR 已合并，进入关闭 Issue |
| 飞书回调重投 | 事件 ID 去重，返回当前卡片 |
| 点击旧卡片 | `rev` 不匹配，提示"卡片已过期" |
| 通知发送失败 | outbox 退避重发，不阻塞任务 |
| 内部 AI 主服务失败 | 重试后切 `fallback`；都失败任务进 `failed` |

## 7. 业务接入

| 卡片 | 触发 | 按钮 |
|---|---|---|
| 需求确认 | 进入 `awaiting_requirement` | 批准开发、修改需求（输入框）、暂缓、拒绝、查看 Issue |
| 暂缓 / 拒绝 / 取消结果 | 对应迁移 | 恢复（暂缓）、重新发起（拒绝、取消） |
| Review 结果 | Review 完成 | AI 自动修复、重新审核、人工接管、批准合并（仅满足条件时可点） |
| 待人工决策 | CI 失败、修复到上限、验证失败到上限、结论不确定 | AI 自动修复、重新审核、人工接管 |
| 失败 / 额度暂停 | `failed` / `quota_paused` | 重试 / 继续 |
| 通知 | 准入标签移除取消、合并完成 | 无 |

- 只认配置中本人的 `open_id`；其他人点击返回"无权限"提示。
- GitHub 进度评论仅三处：受理开发、PR 已创建、已合并；评论带隐藏标记防重复。
- 收到本机不存在的任务的回调（如其他电脑的卡片）：提示"本机未找到该任务"，不执行（对应 PRD 4.2）。

## 8. 数据模型

```mermaid
erDiagram
    tasks ||--o{ requirements : 版本
    tasks ||--o{ approvals : 审批
    tasks ||--o{ agent_runs : 执行
    tasks ||--o{ reviews : 审核
    tasks ||--o{ events : 审计
    tasks ||--o{ llm_requests : 调用
    issues ||--o{ tasks : 受理
    outbox
    sync_cursors
```

| 表 | 作用 |
|---|---|
| `issues` | GitHub Issue 同步副本（含评论），供分析、查重与 Agent 输入 |
| `sync_cursors` | 每个仓库的增量同步游标 |
| `tasks` | 任务生命周期与调度（状态、`rev`、`next_run_at`、分支、PR、`head_sha`、计数器） |
| `requirements` | 需求版本，每次修改新增一行 |
| `approvals` | 本人每次卡片决策，绑定需求版本或 `head_sha` |
| `agent_runs` | Coding Agent 每次执行：角色、CLI、耗时、退出码、结构化结果、日志路径 |
| `reviews` | 每轮 Review 结果，绑定 `head_sha` 与需求版本 |
| `llm_requests` | 内部 AI 调用：服务、模型、Token、耗时、错误 |
| `events` | 审计与幂等：飞书事件 ID、状态迁移记录 |
| `outbox` | 待投递的飞书消息与 GitHub 评论 |

要点：
- 同一 Issue 只要存在任务就不再自动建任务（含已拒绝、已取消），重新发起由卡片显式触发。
- 同一 Issue 同时只能有一个非终态任务，由唯一约束兜底。
- 仓库信息只在配置中，表内以 `owner/name` 引用，不建仓库表。

## 9. 接口概览

本系统不对外提供接口，只调用外部：

| 提供方 | 接口 | 调用方 |
|---|---|---|
| GitHub REST | 列 Issue/评论、建/查 PR、查 Check Runs 与 Status、合并、关闭 Issue、发评论、删分支 | 同步器、工作流、outbox |
| GitHub GraphQL | Draft PR 转 Ready | 工作流（合并前） |
| 飞书 | 长连接卡片回调；发送消息；更新卡片 | 卡片回调处理、outbox |
| 内部 AI | OpenAI 兼容 `/chat/completions`；Anthropic `/v1/messages` | 工作流 |
| 本机 CLI | `codex exec`、`claude -p`、`git`、`gh auth token` | Agent 执行器、Git、GitHub 客户端 |

## 10. 影响范围

| 对象 | 影响 |
|---|---|
| 本机项目目录 | 只新增 `git worktree` 元数据与任务分支，不切换当前分支、不动未提交改动 |
| 本机磁盘 | 工作区目录（默认不清理，按策略配置）、Agent 日志、SQLite 文件 |
| GitHub 仓库 | 新增 `ai/issue-<n>` 分支、Draft PR、进度评论；以本人身份合并与关闭 Issue |
| 飞书群 | 机器人消息与卡片 |
| PRD | 4.1 仓库清单补充：工作区位置、清理策略、可选测试命令与受保护路径（已同步更新） |

## 11. 风险与应对

| 风险 | 影响 | 应对 |
|---|---|---|
| 分支保护要求他人审批 | 本人开的 PR 无法合并 | 合并失败转 `awaiting_decision` 并提示原因；需关闭该规则或后期改用 App 身份 |
| Codex `workspace-write` 默认禁网 | 需要下载依赖的测试在 Agent 内失败 | 系统验证阶段（不在沙箱）执行测试命令作为准绳；必要时配置允许网络 |
| 配置文件明文保存 LLM、飞书密钥 | Agent 读取后写进代码随 PR 公开 | Claude 禁读配置文件；验证阶段扫描改动中是否含密钥明文，命中即拦截转人工 |
| Agent 绕过限制推送 | 违反权限收口 | 工作区 push 地址禁用 + 推送前校验远端分支只由系统推进 |
| Issue 内容提示词注入 | Agent 执行恶意操作 | 准入标签由本人控制；Issue 内容以数据块形式传入；沙箱 + 环境清洗 |
| CLI 参数随版本变化 | 执行器失效 | 启动自检 CLI 版本与非交互调用；参数集中在执行器 |
| 订阅额度耗尽 | 任务卡住 | 识别额度错误，进入 `quota_paused` 并通知，人工继续 |
| 同时在两台电脑运行 | 重复受理、卡片串台 | PRD 声明不支持；未知任务回调提示"本机未找到该任务" |
| 仓库无 CI | 一直等 CI | 推送后超过宽限期仍无任何检查，视为"无 CI"通过 |
