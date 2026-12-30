# 6. TUI 列表：分组、折叠、搜索与滚动（核心约束）

列表页是项目的核心界面，必须支持大量记录（500+ 条仍流畅可用），不得退化为一次性打印全部行。

## 数据与排序

- 分组以 `servers.group_name` 表示：空字符串为"未分组"，永远是独立组且排在最后；其余组按组名（`strings.ToLower` 后比较）升序排列。
- 组内服务器按 `name`（`strings.ToLower` 后比较）升序，`id` 兜底。
- 折叠状态只保存在运行期内存，默认全部展开；持久化折叠状态、鼠标滚轮属于 M4 可选增强。

## 扁平化视图模型（核心实现）

- 不直接遍历渲染组和服务器，而是每次状态变化时把数据扁平化为可见行 `[]Row`：
  - `RowGroup{Name string, Count int, Collapsed bool}`
  - `RowServer{Server}`
- 生成规则：按上述排序遍历组 → 每个非空组先产出组行 → 组处于展开状态（或过滤模式）时紧跟其服务器行；折叠时省略组内服务器行。
- 派生逻辑全部实现为**无副作用纯函数**（放 `internal/tui/list.go`），便于单测：
  - `BuildRows(servers, collapsed, filter) []Row`
  - `ClampCursor(cursor, n int) int`
  - `EnsureVisible(cursor, offset, height int) int`（或等价的 `ScrollWindow`）
- 光标 `cursor` 始终指向一个可见行；折叠含光标的组、过滤结果变化、窗口 resize 后必须重新 clamp，不能指向越界或已隐藏的行。

## 折叠/展开

- 组行上：`Space` / `Enter` 切换折叠，`→` 展开，`←` 折叠；服务器行：`Enter` 登录。
- 折叠当前组且光标位于该组内服务器时，光标移到该组行。
- 过滤状态下所有命中组**强制展开**，折叠操作不生效且不修改 `collapsed`；清空过滤后恢复原折叠状态。

## 搜索过滤

- `/` 进入输入态，键入时实时过滤（大小写不敏感子串匹配）；匹配字段：`name`、`host`、`group_name`、`username`、`note`。
- 只展示命中的服务器及其所在组；无命中的组隐藏；全部无命中时显示"无匹配"占位行。
- 输入态下所有字母/数字/空格键都作为查询字符输入，命令快捷键不生效；`Backspace` 删字符；`Enter` 退出输入态并保留过滤；`Esc` 清空过滤并退出输入态。
- 非输入态下 `Esc`：存在过滤则清空，否则无操作。
- 每次按键全量重算（O(n)，几百到几千条足够快），不做 debounce。

## 滚动与视口

- 可视高度 = 终端高度 − 表头/过滤提示行 − 底部状态栏；收到 `tea.WindowSizeMsg` 时重算并 clamp 光标与偏移。
- 只渲染 `offset` 到 `offset+height` 的可见行；光标移动后调用 `EnsureVisible` 保证光标在窗口内；`PgUp/PgDn` 按页移动；`Home/End` 到首/尾（**不使用 `g`/`G`**，`g` 已是下载快捷键）。
- 渲染用 `strings.Builder`，禁止每帧拼接全量列表；列宽随终端宽度调整，超宽内容按显示宽度截断（中文/emoji 不能劈坏 UTF-8），窄屏下隐藏"备注"列，密码列永远只显示 `******`。
- 鼠标滚轮为 M4 可选：开启 `tea.WithMouseCellMotion` 后滚轮移动视口，不得影响键盘操作。

## 不直接用 `bubbles/list` 的原因

- `bubbles/list` 是一维列表，不原生支持"组标题 + 组内项"两级结构、组折叠以及过滤后自动展开；自建扁平 `[]Row` + offset 更简单可控。`bubbles/viewport` 可用可不用，滚动逻辑推荐自己实现（几十行）。
