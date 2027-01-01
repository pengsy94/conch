# 7. 目录规划、CLI 约定与 TUI 按键

## 目录与入口规划

```
conch/
├── cmd/conch/main.go        # 入口：无参数进入 TUI；带子命令执行对应功能
├── internal/
│   ├── store/               # SQLite 打开、schema、CRUD
│   ├── crypto/              # 主密钥获取、密码加解密
│   ├── cli/                 # 子命令（add / ls / rm / put / get）
│   ├── tui/                 # bubbletea 界面
│   │   ├── list.go          # 列表视图模型：分组/折叠/搜索/滚动纯函数（可单测）
│   │   ├── form.go          # 新增/编辑表单
│   │   └── files.go         # 双栏文件管理器
│   ├── sshx/                # 连接、认证、主机密钥、PTY 透传、keepalive
│   ├── sftp/                # 上传、下载、递归、进度回调
│   └── term/                # 本地终端抽象（unix/windows build tag）
└── go.mod                   # module conch（或后续实际仓库路径）
```

## CLI 约定（初期）

```
conch                          # TUI 列表 → 回车登录
conch add <name> --host ... --port 22 --user ... [--group ...] [--password] [--identity ...] [--note ...]
conch ls
conch rm <name>
conch put <name> <local> [<local>...] <remote> [-r] [-c] [-y]
conch get <name> <remote> [<remote>...] <local> [-r] [-c] [-y]
conch import-ssh-config [path]      # 默认 ~/.ssh/config；按 Host 别名前缀分组，重复名跳过
```

- `-c/--continue` 与 `-y/--yes` 互斥；`-c` 触发断点续传时不弹覆盖确认。

日常的新增、编辑、删除**以 TUI 内操作为主**；CLI 的 `add`/`ls`/`rm` 作为脚本与批量初始化辅助保留，不是增删改的唯一入口。

## TUI 列表页按键

- 导航：`↑↓/jk` 移动光标、`PgUp/PgDn` 翻页、`Home/End` 首/尾；光标可落在组行和服务器行上
- 分组：`Space`/`Enter` 在组行上切换折叠，`←` 折叠组、`→` 展开组；服务器行 `Enter` 登录
- 搜索：`/` 进入实时过滤输入态，`Enter` 确认并退出输入态，`Esc` 清空过滤；输入态内字母键一律作为查询字符（详见 [06-tui-list.md](06-tui-list.md)）
- 操作：`f` 进入文件管理器（服务器行）；`u`/`g` 在列表页仅提示进入文件管理器后使用；`a` 新增、`e` 编辑服务器/组行重命名分组、`d` 删除、`q` 退出
- 调序：`J` 下移、`K` 上移当前光标所在分组或组内服务器（过滤状态下禁用，未分组固定最后）
- 鼠标：滚轮上下移动光标（每次 3 行）
- `a`/`e` 表单字段：名称、分组（可选已有组或输入新组名，留空为未分组）、IP、端口、用户名、密码（输入掩码，编辑时留空表示不修改）、私钥路径、备注；保存前 trim 并校验必填项与端口范围，写入 SQLite（密码加密后写入）。
- `d`：弹出确认后才删除。
- 分组排序、过滤、折叠与滚动的实现细节见 [06-tui-list.md](06-tui-list.md)。

## 文件管理页（M3）

左栏本地文件系统、右栏远程 SFTP；列表页在服务器行按 `f` 进入（`u`/`g` 在列表页仅提示进入文件管理器）。

- 导航：`Tab` 切换左右栏、`↑↓/jk` 移动、`PgUp/PgDn` 翻页、`Home/End` 首尾
- 目录：`Enter` 进入目录、`Backspace` 上级（符号链接不进入、不传输）
- 标记与传输：`空格` 标记当前项、`u` 上传本地标记项（或当前项）到远程当前目录、`d` 下载远程标记项（或当前项）到本地当前目录；目录自动递归传输
- 覆盖确认：目标已存在时弹出 `[y]` 覆盖 / `[c]` 断点续传 / `[n]` 取消（多冲突一次确认）；`r` 刷新、`q` 返回；传输进行中禁止退出
- 队列：最多 3 个任务并发执行，界面底部常驻队列面板显示首个运行任务进度条、运行/排队/完成/失败计数；鼠标滚轮移动当前栏光标；退出时恢复服务器列表 TUI
