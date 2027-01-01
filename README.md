# conch · 海螺

> A shell you hold to your ear to hear the far side.
> 海螺贴耳，听见远方。

**conch（中文名：海螺）**是一个跨平台（Windows / macOS）的命令行 SSH 连接管理器，用于替代 Xshell 的日常核心场景：记住服务器、一键连上去、顺手传文件。

名字里藏了个双关：**conch** 的英文意思是海螺、海螺壳——海螺本身就是一种 **shell**，而本工具管理的正是远端的 shell；把海螺凑到耳边能听见远方，正如透过 conch 连上远处的服务器。一只管着 shell 的海螺，贴耳便闻千里之外。

## 功能规划

- **服务器记录**：SQLite 本地存储名称、分组、IP、端口、用户名、密码（加密）、私钥路径、备注
- **终端列表（TUI）**：分组、折叠/展开、实时搜索、上下翻页、`J`/`K` 调整分组与服务器顺序，500+ 条记录依然流畅
- **一键登录**：选中回车直接进入远程 shell，完整透传 PTY，`vim` / `htop` / `tmux` 等全屏程序正常工作
- **TUI 内管理**：新增、编辑、删除服务器（表单输入、密码掩码、删除二次确认）
- **SFTP 传输**：`put` / `get` 子命令与 TUI 双栏文件管理器，支持递归目录与进度条
- **安全**：密码用 AES-256-GCM 加密，主密钥存系统 keyring（macOS Keychain / Windows Credential Manager）；主机密钥 TOFU 确认后入库，指纹变更直接拒绝

## 当前状态

M4 已实现：`add` / `ls` / `rm` / `import-ssh-config` CLI、SQLite 存储（密码 AES-256-GCM 加密 + 系统 keyring）、known_hosts TOFU、bubbletea 完整 TUI（分组 / 折叠 / 实时搜索 / 滚动、`J`/`K` 调序、分组批量重命名、新增 / 编辑 / 删除表单，密码掩码、删除二次确认、鼠标滚轮）、PTY 透传与窗口尺寸同步、SFTP `put` / `get`（单文件、`-r` 递归、多文件、`-c` 断点续传、`ReadFrom` / `WriteTo` 流式传输、stderr 进度条、覆盖确认与 `-y`、跳过符号链接）、折叠状态持久化、TUI 双栏文件管理器（左本地 / 右远程，标记、递归传输、覆盖确认 / 续传、最多 3 并发传输队列与底部进度面板、鼠标滚轮）、`~/.ssh/config` 导入（按别名前缀分组）、`Makefile` 三平台打包。真实服务器上的 vim / 中文 / resize、TUI 交互、SFTP 传输与 Windows 真机手工验收待补充。设计约束与里程碑见 [AGENTS.md](AGENTS.md) 及 [docs/agents/](docs/agents/)。

> **说明**：TUI 指终端内的字符界面（Terminal User Interface），需在终端中启动（Windows 推荐 Windows Terminal，macOS 用 iTerm2 / Terminal），不是桌面 GUI 程序。

## 快速开始

开发环境要求 Go 1.27+，全部使用纯 Go 依赖（`CGO_ENABLED=0`）：

```bash
# 构建
go build ./...

# 运行校验
go vet ./...
go test ./...

# 本机编译
CGO_ENABLED=0 go build -o conch ./cmd/conch

# 交叉编译
GOOS=darwin GOARCH=arm64 go build -o conch ./cmd/conch
GOOS=windows GOARCH=amd64 go build -o conch.exe ./cmd/conch

# 在交互式终端中使用 TUI 列表（Enter 登录，a 新增，e 编辑，d 删除，/ 搜索，f 文件管理）
./conch

# CLI 辅助命令
./conch add <name> --host <host> --user <user> [--port 22] [--group <group>] [--password]
./conch ls
./conch rm <name>
./conch put <name> <local> [<local>...] <remote> [-r] [-c] [-y]
./conch get <name> <remote> [<remote>...] <local> [-r] [-c] [-y]
./conch import-ssh-config [path]

# 打包三平台产物到 dist/（darwin arm64/amd64、windows amd64）
make dist
```

## 文档

- [AGENTS.md](AGENTS.md) — 项目约束总入口
- [docs/agents/01-overview.md](docs/agents/01-overview.md) — 项目定位与范围
- [docs/agents/02-tech-stack.md](docs/agents/02-tech-stack.md) — 技术选型
- [docs/agents/07-architecture-cli.md](docs/agents/07-architecture-cli.md) — 目录规划、CLI 约定、TUI 按键
- [docs/agents/10-milestones.md](docs/agents/10-milestones.md) — 里程碑
- 其余约束文件见 [AGENTS.md](AGENTS.md) 导航表

## 路线图

| 阶段 | 内容 | 状态 |
|---|---|---|
| M0 | `add` CLI 写记录；纯文本列表 + 序号登录；PTY 透传；vim 可用 | 已完成（待真机验收） |
| M1 | bubbletea 完整 TUI（分组/折叠/搜索/滚动、增删改表单）；密码加密 + keyring；known_hosts 入库 | 已完成（待真机验收） |
| M2a | `put` / `get` 单文件 + 进度条 + 覆盖确认 | 已完成（待真机验收） |
| M2b | `-r` 递归、多文件、keepalive、Windows 实测、打包 | 已完成（Windows 实测/真机验收待补） |
| M3 | TUI 双栏文件管理器 + 传输队列进度 | 已完成（待真机验收） |
| M4 | 断点续传、并发队列、`~/.ssh/config` 导入、折叠状态持久化、鼠标滚轮、分组批量重命名 | 已完成（待真机验收） |

## 关于同名项目

本项目的 `conch` 为个人自研并开源、随缘使用，与 GitHub 上的 `MageGojo/conch`、PyPI 上的 Twisted Conch 等同名或近似项目无关。

## License

[MIT](LICENSE) © 2026 pengsy94
