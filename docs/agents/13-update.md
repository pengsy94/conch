# 13. 在线更新

## 触发入口与节奏

- 自动检查只发生在启动 `conch`（进入 TUI）之前；`help` / `version` / `import-ssh-config` 不触发。
- 仅当当前 `Version` 是语义化版本（`vX.Y.Z`）且不带 `-dirty` 时自动检查；`dev`、提交号、本地 dirty 构建跳过。
- 间隔：距 `settings.update_last_check` 超过 **24 小时** 才请求一次；请求超时约 **2 秒**，失败静默跳过；每次尝试都会写入时间戳，离线时也不会每次启动卡顿/重试。
- `CONCH_NO_UPDATE_CHECK=1` 可彻底禁用自动检查。
- 发现新版本时在进入 TUI 前提示 `发现新版本 vX（当前 vY），是否在线升级？[y/N]`：
  - `y/yes`：执行下载、校验、替换；成功后提示手动重启并退出当前进程；
  - 其他：把该版本写入 `settings.update_skipped_version`，同版本不再自动提示，新版本发布后会再次提示。
- 手动命令 `conch update [-y]` 不受 24 小时间隔与跳过版本限制；非交互环境需 `-y`。交互式执行时用 ←/→ 或 ↑/↓ 在 y/n 间切换（默认选中 y）、Enter 确认、Esc 取消，无需手动输入字母；启动前的自动检查提示仍保持输入 y/N。

## 数据源与校验

- 数据源：`GET https://api.github.com/repos/pengsy94/conch/releases/latest`（公共仓库无需 token；尊重 `HTTPS_PROXY`/`HTTP_PROXY` 环境变量）。
- 安装包按 `GOOS/GOARCH` 匹配：macOS 为 `conch_*_darwin_<arch>.tar.gz`，Windows 为 `conch_*_windows_amd64.zip`。
- 强制校验：Release 必须附带 `SHA256SUMS`，下载安装包后计算 SHA-256 与之比对；文件缺失、条目缺失或不匹配都中止升级，**不得修改旧二进制**。
- 解包时只接受包内文件名恰为 `conch` / `conch.exe` 的普通文件，忽略其他路径。

## 替换策略

- 新二进制先写入当前可执行文件同目录的临时文件（权限 0755）再替换，保证同一文件系统。
- Unix（macOS/Linux）：`os.Rename(new, exe)` 原子替换（允许替换正在运行的二进制）。
- Windows：先把当前 exe 改名为 `<exe>.old`，再把新 exe 改名到位；失败回滚；下次启动调用 `CleanupOldExecutable` 清理 `.old`。
- 升级完成后当前进程提示用户手动重启，不在进程内 re-exec。

## 打包约定

- `make dist` 在生成三平台压缩包后产出 `dist/SHA256SUMS`（格式为 `sha256sum` 兼容格式），CI artifact 一并上传。
- 发布 GitHub Release 时，附件必须包含三个压缩包与 `SHA256SUMS`，否则在线升级会因缺少校验文件而中止。
- `conch update` 仅在已发布 GitHub Release 后才有目标版本；只有 tag 没有 Release 时返回「暂无可用的 Release 版本」。
