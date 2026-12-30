# 11. 编码约定

- 面向用户的提示用中文；代码标识符、错误包装用英文；错误信息带上下文（`fmt.Errorf("...: %w", err)`）。
- 使用标准库 `log/slog`；日志不得包含密码、私钥内容、passphrase。
- 顶层捕获 panic 并写入日志文件（屏幕可能处于 alt screen / raw 模式），退出前恢复终端。
- 透传/传输 goroutine 的生命周期要可收敛：退出路径明确关闭 session/client，避免 hang。
- 不引入与当前需求无关的抽象层和框架；新增依赖需说明理由并同步更新 [02-tech-stack.md](02-tech-stack.md)。
- README 必须点出项目名 `conch` 与 shell 的双关（见 [01-overview.md](01-overview.md)），文案保持克制、点题即可。
