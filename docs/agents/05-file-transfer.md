# 5. 文件传输（核心约束）

> 路径语义见 [03-terminal-session.md](03-terminal-session.md) 第 3.2 节。

## 3.5 文件传输

- 仅 SFTP；复用同一套 SSH 连接、认证与主机密钥校验逻辑，不重输密码。
- 上传用 `dst.ReadFrom`、下载用 `src.WriteTo`（并发优化），**不得整文件读入内存**。
- 远程父目录不存在时 `MkdirAll` 自动创建。
- 默认目标已存在时交互确认；批量场景提供 `-y`。
- 进度输出：CLI 模式写 stderr（不污染 stdout）；TUI 模式在 alt screen 内绘制。
- 递归传输：远程 `sc.Walk`，本地 `filepath.WalkDir`；不跟随符号链接；保留目录结构。
- 断点续传（显式触发）：CLI `put`/`get` 提供 `-c/--continue`；文件管理器覆盖确认框提供 `[c]` 续传。目标已存在且小于源时按已有字节 `Seek` 偏移继续传输（仍走 `ReadFrom`/`WriteTo`，不整文件入内存）；大小一致视为已完成跳过；目标更大则截断覆盖。递归续传按文件逐个判断。
- TUI 传输队列：串行还是并发限制由 `internal/tui/files.go` 控制，当前最多 3 个任务并行；进度回调与完成/失败事件通过 channel 回到 bubbletea 主循环，`q` 在队列/运行任务未清空前禁止退出。
