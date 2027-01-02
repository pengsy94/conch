# 4. 存储与安全（核心约束 + 数据模型）

## 3.3 存储与安全

- 数据库位置：`os.UserConfigDir()` 下 `conch/conch.db`（macOS: `~/Library/Application Support/conch/`；Windows: `%AppData%\conch\`）。
- SQLite 驱动名为 `"sqlite"`（modernc）；`db.SetMaxOpenConns(1)`；`PRAGMA busy_timeout = 5000`。
- 密码加密：首次运行生成 32 字节随机主密钥存入系统 keyring，每条密码用 AES-256-GCM 加密后以 BLOB 存入 `password` 列（格式建议 `nonce || ciphertext`）。密码不得明文入库、不得写入日志或 stderr。
- 最低要求：即使加密暂未实现，DB 文件权限必须为 `0600`，并在 README/帮助中说明风险。
- 主机密钥校验：单独表存储 known_hosts，未知主机（或该主机未记录过的密钥类型）走 TOFU 交互确认后入库；已知密钥变更默认直接拒绝并明确告警，不得静默信任；仅允许用户经二次确认后更新当前密钥类型的指纹并重连（拒绝时不改库）。

## 数据模型（初版）

```sql
CREATE TABLE IF NOT EXISTS servers (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL UNIQUE,
  group_name TEXT NOT NULL DEFAULT '',  -- 分组名；空字符串表示"未分组"
  host       TEXT NOT NULL,
  port       INTEGER NOT NULL DEFAULT 22,
  username   TEXT NOT NULL,
  password   BLOB,                 -- AES-256-GCM 密文；NULL 表示使用私钥/agent
  identity   TEXT,                 -- 可选：私钥路径
  note       TEXT,
  group_order INTEGER NOT NULL DEFAULT 0, -- 分组整体顺序（同组一致；未分组固定最后）
  sort_order  INTEGER NOT NULL DEFAULT 0, -- 组内服务器顺序
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_servers_group ON servers(group_name);

CREATE TABLE IF NOT EXISTS known_hosts (
  addr       TEXT NOT NULL,        -- "host:port"
  key_type   TEXT NOT NULL,
  public_key BLOB NOT NULL,
  added_at   TEXT NOT NULL DEFAULT (datetime('now')),
  PRIMARY KEY (addr, key_type)
);

CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL              -- 键值设置（如 collapsed_groups 保存分组折叠状态 JSON）
);
```

- 分组初版**不建独立 groups 表**，`group_name` 即分组标签：保存前去除首尾空白，空串视为未分组，建议限制在 32 字符以内。
- 分组比较、排序、过滤均为大小写不敏感；新增/编辑服务器时 `canonicalGroup` 会把组名归并到已有分组（如 `prod` 归入已有 `Prod`）；分组重命名通过 `RenameGroup` 批量更新组内记录实现（TUI 组行按 `e`，改到已有组名时合并到目标组末尾、仅大小写改名原地保留顺序）；删除分组暂未提供。
- 手工排序：`group_order` 控制命名分组顺序，`sort_order` 控制组内服务器顺序；新服务器/新分组追加到各自末尾，换组时追加到新组末尾；未分组固定最后不参与分组排序。当前 `user_version = 4`；v1 旧库通过 `ALTER TABLE` 迁移补列，v2 旧库迁移新增 `settings` 表，v3 旧库迁移重建 `known_hosts` 表为 `(addr, key_type)` 复合主键并保留原有记录。
- 设置表 `settings` 当前保存 `collapsed_groups`（JSON `map[string]bool`，含命名分组与未分组键 `""`，`true` 折叠 / `false` 展开），供 TUI 重启恢复折叠状态。
- 改动 schema 时需提供兼容旧库的迁移（`PRAGMA user_version` 或类似机制），不要直接破坏已有数据。
