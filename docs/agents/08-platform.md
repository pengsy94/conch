# 8. 平台差异（Windows / macOS）

- 构建：`CGO_ENABLED=0`。交叉编译命令：
  - macOS：`GOOS=darwin GOARCH=arm64 go build -o conch ./cmd/conch`（及 `amd64`）
  - Windows：`GOOS=windows GOARCH=amd64 go build -o conch.exe ./cmd/conch`
- Windows 初始化（`term_windows.go`）：控制台输入输出代码页设为 UTF-8（`SetConsoleCP` / `SetConsoleOutputCP` 的 `CP_UTF8`）；确认 stdout 句柄启用 `ENABLE_VIRTUAL_TERMINAL_PROCESSING`；输入侧确保 raw 模式正确（VT 输入）。中文输入输出必须实测。
- Windows 终端以 Windows Terminal 为佳；旧 conhost 不保证 VT 行为，文档中注明。
- Windows 无 `SIGWINCH`，用轮询；Windows ssh-agent 是命名管道。
- 本地文件名/路径可能含中文与空格，SFTP 侧统一按 UTF-8 字节处理。
- 所有平台相关代码用 build tag 分文件，禁止在通用逻辑里散布 `runtime.GOOS` 分支（少量必要处除外）。
