# dev_orchestrator

个人使用的本地 AI 开发流水线：把 GitHub Issue、飞书群和本机已登录的 Codex / Claude Code 串起来，关键节点由本人在飞书里把关。

```mermaid
flowchart LR
    A[GitHub Issue<br/>带准入标签] --> B[内部 AI 分析<br/>需求+验收标准+查重]
    B --> C{飞书确认需求}
    C -- 修改 --> B
    C -- 批准 --> D[Coding Agent 开发<br/>本机独立工作区]
    D --> E[本地验证]
    E --> F[创建 Draft PR]
    F --> G[CI]
    G --> H[Review Agent 审核]
    H --> I{飞书决策}
    I -- 自动修复 --> J[Fix Agent 修复] --> E
    I -- 批准合并 --> K[合并 PR]
    K --> L[关闭 Issue + 归档清理]
```

## 功能

- 多仓库接入，定时同步带准入标签的 Issue
- 内部 AI（OpenAI 兼容或 Anthropic 协议）分析 Issue，生成需求与验收标准，判断重复
- 飞书卡片确认需求：批准 / 修改 / 暂缓 / 拒绝
- Coding Agent 在独立 git worktree 中开发，本地验证后创建 Draft PR
- 跟踪 CI，独立 Agent 做 Review，结果推送飞书
- 自动修复与重新审核，有次数上限
- 飞书审批合并，关闭 Issue，清理工作区；关键节点回写 Issue 评论

## 依赖

- Go 1.26+
- `git`，以及已登录的 `gh`（使用 `gh auth token` 的身份）
- 本机已登录的 `codex` 和/或 `claude` CLI
- 一个飞书自建应用，以及接收通知的群
- 至少一个内部 AI 模型服务（DeepSeek、OpenAI、Anthropic、Ollama 等）

## 快速开始

```bash
cp etc/example_config.yaml etc/config.yaml
# 编辑 etc/config.yaml：填写仓库、模型服务、飞书应用等

make build
./bin/dev_orchestrator                       # 默认读取 ./etc/config.yaml
./bin/dev_orchestrator -config path/to.yaml  # 指定配置文件
```

配置项说明见 [etc/example_config.yaml](etc/example_config.yaml)。配置文件含明文密钥，不要提交到仓库（`etc/config.yaml` 已在 `.gitignore` 中）。

默认数据库为 `./.data/do.sql`（SQLite），同目录存放实例锁和 Agent 日志；同一数据目录只能运行一个实例。

## 开发

```bash
make all       # generate + lint + test -race + build
make generate  # 修改 internal/ent/schema 后重新生成 ent 代码
make test
make lint      # 需要 golangci-lint
```

目录结构：

| 路径 | 说明 |
|---|---|
| `cmd/` | 程序入口 |
| `internal/biz/` | 业务流程 |
| `internal/repo/` | 数据访问（唯一引用 ent 的包） |
| `internal/ent/` | ent schema 与生成代码 |
| `internal/dto/`、`internal/enum/` | 数据结构与枚举 |
| `internal/ai/` | 内部 AI 调用、Coding Agent 调用、提示词 |
| `internal/platform/` | GitHub、飞书、git 适配 |
| `internal/config/` | 配置加载与校验 |
| `doc/` | 开发规范与设计文档 |

开发规范见 [doc/AGENTS.md](doc/AGENTS.md) 与 [doc/CONSTITUTION.md](doc/CONSTITUTION.md)，设计文档见 [doc/design/](doc/design/)。
