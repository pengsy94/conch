# 3. 终端会话、SSH 认证与路径语义（核心约束）

> 本节约束违反视为 bug。

## 3.1 终端透传，不自己解析转义序列

- 登录会话 = 本地终端进入 raw 模式后，stdin/stdout 与远程 PTY 字节双向透传。
- 远程 PTY：`RequestPty("xterm-256color", height, width, ...)`，TERM 固定 `xterm-256color`。
- 本地窗口尺寸变化必须同步给远程：Unix 监听 `SIGWINCH`；Windows 无该信号，用定时轮询（约 250ms）比较尺寸后调 `WindowChange`。放在带 build tag 的独立文件里（`resize_unix.go` / `resize_windows.go`）。
- 本地不得截获 `Ctrl+C` / `Ctrl+Z` / `Ctrl+D`，原样发送给远程。
- 会话结束、连接失败、panic 等所有路径都必须恢复终端模式（`defer term.Restore` + 顶层兜底）。
- TUI 与透传**不得同时占用终端**：必须等 `tea.Program.Run()` 完全返回并退出 alt screen 后再 `MakeRaw`。

## 3.2 路径语义

- 远程路径一律使用 `path` 包（POSIX 语义）；本地路径使用 `filepath` 包。
- 严禁用 `filepath.Join` 等拼接远程路径（Windows 下会产出 `\`）。
- SFTP 不自动展开 `~`：需要先 `sc.Getwd()` 获取远程家目录再拼接。

## 3.4 认证

- 认证方法按顺序组装：存储的密码（`ssh.Password` **同时**显式加 `ssh.KeyboardInteractive`，因为部分服务器只走 keyboard-interactive）→ 配置的私钥（加密私钥交互输入 passphrase）→ 本地 ssh-agent（Unix `SSH_AUTH_SOCK`，Windows `\\.\pipe\openssh-ssh-agent`）。
- 每次连接设置合理超时（建议 10–15s）；长会话和长传输开启 keepalive（约 30s）。
- 错误信息要能定位阶段（DNS/TCP/认证/主机密钥/SFTP 子系统）。
