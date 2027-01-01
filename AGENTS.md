# AGENTS.md

本文件是 `conch` 项目约束的**入口索引**。约定目标、架构、技术选型和不可违反的设计约束。
详细约束按职责拆分在 `docs/agents/` 目录下，**修改方案时请同步更新对应文件**。

## 硬规则

* **回答的时候，称呼我为总舵主。**
* **默认使用中文沟通、说明和评审。**
* 修改代码前，先给出可选方案，并等待总舵主确认。
* 未经确认，不进行实质性代码写入、删除、迁移、重构。
* 所有需要确认的地方一律用弹出选项，不用正文提问。
* 不得覆盖、回滚或污染用户已有的未提交改动。
* 上下文压缩后先看压缩摘要；需要核对时，用当前可用的上下文工具或 Read 工具只取相关范围，不要整份重读约束文档。
* 允许执行编译、类型检查、单元测试等非持续运行的验证命令。
* 所有删除操作必须二次确认，删除操作包括代码、文件、数据库表、业务数据等可能产生实际删除结果的操作。

---

## 约束文件导航

| 文件 | 职责 |
|---|---|
| [docs/agents/01-overview.md](docs/agents/01-overview.md) | 项目名称（海螺 / conch）、项目定位、命名双关、能力范围与明确不做的事 |
| [docs/agents/02-tech-stack.md](docs/agents/02-tech-stack.md) | 已定技术选型与依赖约束 |
| [docs/agents/03-terminal-session.md](docs/agents/03-terminal-session.md) | 终端透传、路径语义、SSH 认证 |
| [docs/agents/04-storage-security.md](docs/agents/04-storage-security.md) | SQLite 存储、密码加密、主机密钥校验、数据模型 |
| [docs/agents/05-file-transfer.md](docs/agents/05-file-transfer.md) | SFTP 文件传输约束 |
| [docs/agents/06-tui-list.md](docs/agents/06-tui-list.md) | TUI 列表：分组、折叠、搜索、滚动的实现约束 |
| [docs/agents/07-architecture-cli.md](docs/agents/07-architecture-cli.md) | 目录规划、CLI 约定、TUI 按键 |
| [docs/agents/08-platform.md](docs/agents/08-platform.md) | Windows / macOS 平台差异与构建 |
| [docs/agents/09-dev-verification.md](docs/agents/09-dev-verification.md) | 开发命令、测试优先级、手工验收清单 |
| [docs/agents/10-milestones.md](docs/agents/10-milestones.md) | 里程碑规划与当前状态 |
| [docs/agents/11-coding-conventions.md](docs/agents/11-coding-conventions.md) | 编码、日志、错误处理约定 |
| [docs/agents/12-git-commit.md](docs/agents/12-git-commit.md) | Git 提交规范（类型、主题、一事一提交等） |
| [docs/agents/13-update.md](docs/agents/13-update.md) | 在线更新：检查节奏、跳过版本、SHA-256 校验与可执行文件替换 |

---

## 红线速览（动手前必读）

- 纯 Go 技术栈，**不得引入需要 CGO 的依赖**；SQLite 用 `modernc.org/sqlite`（驱动名 `"sqlite"`）。
- 终端透传不解析转义序列；会话所有退出路径必须恢复终端；TUI 与透传不得同时占用终端。
- 密码不得明文入库、不得进日志/stderr；主机密钥未知走 TOFU 确认，变更直接拒绝。
- 远程路径用 `path`，本地路径用 `filepath`；SFTP 不自动展开 `~`。
- 文件传输不得整文件读入内存。
- TUI 列表用扁平 `[]Row` + 纯函数 + offset 滚动，500+ 条仍须流畅；密码列永远只显示 `******`。
- 平台相关代码用 build tag 分文件；`CGO_ENABLED=0`。
- 提交前保证 `go build ./...`、`go vet ./...`、`go test ./...` 通过。
