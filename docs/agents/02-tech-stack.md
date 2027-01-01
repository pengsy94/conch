# 2. 技术选型

| 用途 | 选型 |
|---|---|
| 语言 | Go（Go 1.27+） |
| SSH | `golang.org/x/crypto/ssh` |
| SFTP | `github.com/pkg/sftp` |
| 本地终端 | `golang.org/x/term` + 必要的 `golang.org/x/sys/windows` |
| SQLite | `modernc.org/sqlite`（纯 Go，**不得替换为需要 CGO 的驱动**） |
| TUI | `charm.land/bubbletea/v2` + `charm.land/bubbles/v2` + `charm.land/lipgloss/v2` |
| CLI | 标准库 `flag` 或 `spf13/cobra`（初期从简） |
| 密码加密 | `crypto/aes` + `crypto/cipher`（AES-256-GCM）+ 系统 keyring |
| 系统 keyring | `github.com/zalando/go-keyring`（macOS Keychain / Windows Credential Manager） |
| 进度条 | TUI 内按显示宽度自绘文本进度条（alt screen 底部队列面板刷新） |

选 Go 的关键原因：纯 Go SQLite 免 C 工具链、`GOOS=windows` 交叉编译简单、单文件分发。
**不要引入需要 CGO 的依赖**，除非经过明确确认。
