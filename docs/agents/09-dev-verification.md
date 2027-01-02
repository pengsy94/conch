# 9. 开发与验证

日常开发与提交前校验：

```bash
go build ./...
go vet ./...
go test ./...
make build   # 注入 git 版本号与构建时间
make dist    # 交叉编译三平台产物到 dist/
```

CI（`.github/workflows/ci.yml`）：在 ubuntu / macOS / Windows 三个 runner 上跑 `go build`、`go vet`、`go test -count=1 ./...`；`dist` job 在 Linux 上执行 `make dist` 并把三平台压缩包上传为 artifact。Windows runner 上依赖 POSIX 路径/符号链接的进程内 SFTP 集成测试会自动跳过，权限位断言也会跳过。

## 测试优先级

1. `internal/crypto`：加解密往返、篡改检测。
2. `internal/store`：CRUD、迁移（v1→v2→v3→v4）、唯一约束、字段长度校验、分组调序/重命名合并、settings 键值、known_hosts 按 `addr + key_type` 存取。
3. `internal/tui`：`BuildRows` / `ClampCursor` / `EnsureVisible` 纯函数——分组排序、未分组置底、折叠隐藏、过滤自动展开、无命中占位、光标收敛、滚动窗口计算、窗口 resize；调序、重命名、折叠持久化、鼠标滚轮、表单校验。
4. `internal/sshx`：认证组合构造、known_hosts 校验逻辑（可用内存假实现/表驱动测试，不依赖真实服务器）。
5. `internal/sftp`：进程内 SSH+SFTP 服务器集成测试——上传/下载往返、递归、断点续传、并发写探测。
6. `internal/sshconfig`：ssh config 解析、别名前缀分组。
7. `internal/update`：版本比较、附件选择、SHA256SUMS 解析、tar.gz/zip 解包安装、校验失败保留旧二进制。
8. 透传与文件管理器以手工验收为主；可对本地 `sshd`（或容器）做集成测试。

提交前至少保证 `go build ./...`、`go vet ./...`、`go test ./...` 通过。改动核心约束相关代码时，同步更新对应约束文件。

## 手工验收清单

- 列表正确显示名称/IP/端口/用户名/密码（掩码）/分组/备注，按分组排列
- 组可折叠/展开；折叠状态下光标在组内时自动回到组行；过滤时命中组强制展开、清空过滤后恢复折叠状态
- `/` 实时搜索能按名称、IP、分组、用户名、备注命中；`Esc` 清空；无匹配显示占位提示
- 构造 500+ 条记录（多分组）时上下移动、翻页流畅，光标始终可见，`PgUp/PgDn`、`Home/End` 正确
- 窗口从宽拖到窄时列截断正常、中文不被劈坏、自动隐藏备注列；密码始终只显示 `******`
- 在 TUI 内完成新增、编辑、删除（可指定分组；删除有确认），重启后数据仍在
- 选择后回车直接进入 shell，无需再次输密码
- `vim /tmp/a.txt` 插入、方向键、`:wq`、`:set number` 正常；中文输入输出无乱码；颜色正常
- 拖动窗口大小后 `stty size` 跟随变化，vim 布局重排
- `Ctrl+C` 能打断远程 `sleep 100`；`exit` 后本地终端完全恢复
- 密码错误、连接超时、host key 变更提示明确，且不残留 raw 模式；host key 变更时仅二次确认后才更新指纹并重连，拒绝或中途取消则连接失败且不改库
- 文件管理器上传/下载单文件与递归目录，内容一致（可对比 sha256），中文/空格文件名正常；覆盖确认、断点续传、并发队列进度正常
- 大文件传输内存占用平稳；传输中按 `Ctrl+C` 不卡死
- 旧版本启动时按 24 小时间隔提示新版本；选 N 后同版本不再提示；`conch update` 能下载、校验 SHA256 并替换可执行文件，重启后 `conch version` 更新；校验失败不动旧二进制
- Windows 与 macOS 双端均通过
