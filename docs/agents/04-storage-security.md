# 4. 存储与安全（核心约束 + 数据模型）

## 3.3 存储与安全

- 数据库位置：`os.UserConfigDir()` 下 `conch/conch.db`（macOS: `~/Library/Application Support/conch/`；Windows: `%AppData%\conch\`）。
- SQLite 驱动名为 `"sqlite"`（modernc）；`db.SetMaxOpenConns(1)`；`PRAGMA busy_timeout = 5000`。
- 密码加密：首次运行生成 32 字节随机主密钥存入系统 keyring，每条密码用 AES-256-GCM 加密后以 BLOB 存入 `password` 列（格式建议 `nonce || ciphertext`）。密码不得明文入库、不得写入日志或 stderr。
- 最低要求：即使加密暂未实现，DB 文件权限必须为 `0600`，并在 README/帮助中说明风险。
- 主机密钥校验：单独表存储 known_hosts，未知主机走 TOFU 交互确认后入库，指纹变更直接拒绝并明确告警，不得静默信任。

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
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_servers_group ON servers(group_name);

CREATE TABLE IF NOT EXISTS known_hosts (
  addr       TEXT PRIMARY KEY,     -- "host:port"
  key_type   TEXT NOT NULL,
  public_key BLOB NOT NULL,
  added_at   TEXT NOT NULL DEFAULT (datetime('now'))
);
```

- 分组初版**不建独立 groups 表**，`group_name` 即分组标签：保存前去除首尾空白，空串视为未分组，建议限制在 32 字符以内。
- 分组比较、排序、过滤均为大小写不敏感；重命名/删除分组通过批量更新组内记录实现（组级操作 UI 放 M4 可选）。
- 改动 schema 时需提供兼容旧库的迁移（`PRAGMA user_version` 或类似机制），不要直接破坏已有数据。
