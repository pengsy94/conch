# 5. 文件传输（核心约束）

> 路径语义见 [03-terminal-session.md](03-terminal-session.md) 第 3.2 节。

## 3.5 文件传输

- 仅 SFTP；复用同一套 SSH 连接、认证与主机密钥校验逻辑，不重输密码。
- 上传用 `dst.ReadFrom`、下载用 `src.WriteTo`（并发优化），**不得整文件读入内存**。
- 远程父目录不存在时 `MkdirAll` 自动创建。
- 默认目标已存在时交互确认；批量场景提供 `-y`。
- 进度输出：CLI 模式写 stderr（不污染 stdout）；TUI 模式在 alt screen 内绘制。
- 递归传输：远程 `sc.Walk`，本地 `filepath.WalkDir`；不跟随符号链接；保留目录结构。
