// Package store 负责 SQLite 数据库的打开、迁移与 CRUD。
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// 各字段最大字符数（按 rune 计数）。
const (
	MaxNameLen     = 64
	MaxGroupLen    = 32
	MaxHostLen     = 255
	MaxUsernameLen = 64
	MaxIdentityLen = 512
	MaxNoteLen     = 255
)

const schemaVersion = 4

var (
	ErrNotFound      = errors.New("记录不存在")
	ErrDuplicateName = errors.New("服务器名称已存在")
)

// DB 封装 SQLite 连接。
type DB struct {
	db *sql.DB
}

// Server 对应 servers 表的一行。
type Server struct {
	ID        int64
	Name      string
	GroupName string
	Host      string
	Port      int
	Username  string
	Password  []byte // AES-256-GCM 密文；nil 表示未设置密码
	Identity  string
	Note      string
	// GroupOrder 控制分组整体顺序（同组服务器相同；未分组固定最后，不参与排序）
	GroupOrder int
	// SortOrder 控制组内服务器顺序
	SortOrder int
	CreatedAt string
	UpdatedAt string
}

// KnownHost 对应 known_hosts 表的一行。
type KnownHost struct {
	Addr      string
	KeyType   string
	PublicKey []byte
	AddedAt   string
}

// DefaultPath 返回用户配置目录下的 conch.db 路径。
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("获取用户配置目录失败: %w", err)
	}
	return filepath.Join(dir, "conch", "conch.db"), nil
}

// Open 打开（并初始化）指定路径的数据库，文件权限固定为 0600。
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("创建数据库文件失败: %w", err)
	}
	_ = f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("设置数据库文件权限失败: %w", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("设置 busy_timeout 失败: %w", err)
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{db: db}, nil
}

// Close 关闭数据库。
func (d *DB) Close() error {
	return d.db.Close()
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("读取数据库版本失败: %w", err)
	}
	if version == schemaVersion {
		return nil
	}
	if version < 0 || version > schemaVersion {
		return fmt.Errorf("不支持的数据库版本 %d（当前支持到 %d）", version, schemaVersion)
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开启迁移事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if version == 0 {
		if _, err := tx.Exec(schemaV1); err != nil {
			return fmt.Errorf("初始化数据库表失败: %w", err)
		}
	}
	if version < 2 {
		if _, err := tx.Exec(migrationV2); err != nil {
			return fmt.Errorf("迁移数据库结构到 v2 失败: %w", err)
		}
	}
	if version < 3 {
		if _, err := tx.Exec(migrationV3); err != nil {
			return fmt.Errorf("迁移数据库结构到 v3 失败: %w", err)
		}
	}
	if version < 4 {
		if _, err := tx.Exec(migrationV4); err != nil {
			return fmt.Errorf("迁移数据库结构到 v4 失败: %w", err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return fmt.Errorf("写入数据库版本失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交迁移事务失败: %w", err)
	}
	return nil
}

const migrationV2 = `
ALTER TABLE servers ADD COLUMN group_order INTEGER NOT NULL DEFAULT 0;
ALTER TABLE servers ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0;
`

const migrationV3 = `
CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`

const migrationV4 = `
CREATE TABLE known_hosts_v4 (
  addr       TEXT NOT NULL,
  key_type   TEXT NOT NULL,
  public_key BLOB NOT NULL,
  added_at   TEXT NOT NULL DEFAULT (datetime('now')),
  PRIMARY KEY (addr, key_type)
);
INSERT INTO known_hosts_v4 (addr, key_type, public_key, added_at)
  SELECT addr, key_type, public_key, added_at FROM known_hosts;
DROP TABLE known_hosts;
ALTER TABLE known_hosts_v4 RENAME TO known_hosts;
`

const schemaV1 = `
CREATE TABLE IF NOT EXISTS servers (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL UNIQUE,
  group_name TEXT NOT NULL DEFAULT '',
  host       TEXT NOT NULL,
  port       INTEGER NOT NULL DEFAULT 22,
  username   TEXT NOT NULL,
  password   BLOB,
  identity   TEXT,
  note       TEXT,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_servers_group ON servers(group_name);

CREATE TABLE IF NOT EXISTS known_hosts (
  addr       TEXT PRIMARY KEY,
  key_type   TEXT NOT NULL,
  public_key BLOB NOT NULL,
  added_at   TEXT NOT NULL DEFAULT (datetime('now'))
);
`

func validateServer(s *Server) error {
	s.Name = strings.TrimSpace(s.Name)
	s.GroupName = strings.TrimSpace(s.GroupName)
	s.Host = strings.TrimSpace(s.Host)
	s.Username = strings.TrimSpace(s.Username)
	s.Identity = strings.TrimSpace(s.Identity)
	s.Note = strings.TrimSpace(s.Note)

	if s.Name == "" {
		return fmt.Errorf("服务器名称不能为空")
	}
	if s.Host == "" {
		return fmt.Errorf("主机地址不能为空")
	}
	if s.Username == "" {
		return fmt.Errorf("用户名不能为空")
	}
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("端口必须在 1–65535 之间")
	}
	if utf8.RuneCountInString(s.Name) > MaxNameLen {
		return fmt.Errorf("名称不能超过 %d 个字符", MaxNameLen)
	}
	if utf8.RuneCountInString(s.GroupName) > MaxGroupLen {
		return fmt.Errorf("分组名不能超过 %d 个字符", MaxGroupLen)
	}
	if utf8.RuneCountInString(s.Host) > MaxHostLen {
		return fmt.Errorf("主机地址不能超过 %d 个字符", MaxHostLen)
	}
	if utf8.RuneCountInString(s.Username) > MaxUsernameLen {
		return fmt.Errorf("用户名不能超过 %d 个字符", MaxUsernameLen)
	}
	if utf8.RuneCountInString(s.Identity) > MaxIdentityLen {
		return fmt.Errorf("私钥路径不能超过 %d 个字符", MaxIdentityLen)
	}
	if utf8.RuneCountInString(s.Note) > MaxNoteLen {
		return fmt.Errorf("备注不能超过 %d 个字符", MaxNoteLen)
	}
	return nil
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func fromNullString(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

// canonicalGroup 将分组名归并到已有分组（大小写不敏感）；不存在则保留原名。
func canonicalGroup(tx *sql.Tx, group string) (string, error) {
	if group == "" {
		return "", nil
	}
	rows, err := tx.Query(`SELECT DISTINCT group_name FROM servers WHERE group_name != ''`)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	foldMatch := ""
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		if name == group {
			return group, nil
		}
		if foldMatch == "" && strings.EqualFold(name, group) {
			foldMatch = name
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if foldMatch != "" {
		return foldMatch, nil
	}
	return group, nil
}

func nextGroupOrder(tx *sql.Tx, group string) (int, error) {
	if group == "" {
		return 0, nil
	}
	var order int
	err := tx.QueryRow(`SELECT group_order FROM servers WHERE group_name = ? ORDER BY id LIMIT 1`, group).Scan(&order)
	if err == nil {
		return order, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err := tx.QueryRow(`SELECT COALESCE(MAX(group_order), -1) + 1 FROM servers WHERE group_name != ''`).Scan(&order); err != nil {
		return 0, err
	}
	return order, nil
}

func nextSortOrder(tx *sql.Tx, group string) (int, error) {
	var order int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(sort_order), -1) + 1 FROM servers WHERE group_name = ?`, group).Scan(&order); err != nil {
		return 0, err
	}
	return order, nil
}

// CreateServer 插入一条服务器记录并回填 ID 与时间戳。
// 新服务器追加到所在组末尾，新分组追加到命名分组末尾。
func (d *DB) CreateServer(s *Server) error {
	if err := validateServer(s); err != nil {
		return err
	}
	var password any
	if len(s.Password) > 0 {
		password = s.Password
	}

	tx, err := d.db.Begin()
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	canonical, err := canonicalGroup(tx, s.GroupName)
	if err != nil {
		return fmt.Errorf("规范化分组名失败: %w", err)
	}
	s.GroupName = canonical
	groupOrder, err := nextGroupOrder(tx, s.GroupName)
	if err != nil {
		return fmt.Errorf("计算分组顺序失败: %w", err)
	}
	sortOrder, err := nextSortOrder(tx, s.GroupName)
	if err != nil {
		return fmt.Errorf("计算服务器顺序失败: %w", err)
	}
	res, err := tx.Exec(
		`INSERT INTO servers (name, group_name, host, port, username, password, identity, note, group_order, sort_order)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.GroupName, s.Host, s.Port, s.Username, password,
		nullableString(s.Identity), nullableString(s.Note), groupOrder, sortOrder,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrDuplicateName
		}
		return fmt.Errorf("写入服务器记录失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("获取记录 ID 失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交服务器记录失败: %w", err)
	}
	s.ID = id
	s.GroupOrder = groupOrder
	s.SortOrder = sortOrder
	return nil
}

const serverColumns = `id, name, group_name, host, port, username, password, identity, note, group_order, sort_order, created_at, updated_at`

func scanServer(scanner interface{ Scan(...any) error }) (*Server, error) {
	var s Server
	var identity, note sql.NullString
	if err := scanner.Scan(
		&s.ID, &s.Name, &s.GroupName, &s.Host, &s.Port, &s.Username,
		&s.Password, &identity, &note, &s.GroupOrder, &s.SortOrder, &s.CreatedAt, &s.UpdatedAt,
	); err != nil {
		return nil, err
	}
	s.Identity = fromNullString(identity)
	s.Note = fromNullString(note)
	return &s, nil
}

// ListServers 返回全部服务器：未分组置底，按 group_order / sort_order 排序，
// 顺序相同再按组名与名称不区分大小写升序。
func (d *DB) ListServers() ([]*Server, error) {
	rows, err := d.db.Query(
		`SELECT ` + serverColumns + ` FROM servers
		 ORDER BY CASE WHEN group_name = '' THEN 1 ELSE 0 END,
		          group_order, lower(group_name), sort_order, lower(name), id`,
	)
	if err != nil {
		return nil, fmt.Errorf("查询服务器列表失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var list []*Server
	for rows.Next() {
		s, err := scanServer(rows)
		if err != nil {
			return nil, fmt.Errorf("读取服务器记录失败: %w", err)
		}
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历服务器列表失败: %w", err)
	}
	return list, nil
}

// UpdateServer 按 ID 更新服务器记录（Password 为空表示不设置密码，需调用方自行保留原密文）。
// 同组内更新保留原顺序；更换分组时追加到新组末尾。
func (d *DB) UpdateServer(s *Server) error {
	if s.ID <= 0 {
		return fmt.Errorf("更新服务器失败: 缺少记录 ID")
	}
	if err := validateServer(s); err != nil {
		return err
	}
	var password any
	if len(s.Password) > 0 {
		password = s.Password
	}

	tx, err := d.db.Begin()
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var oldGroup string
	var groupOrder, sortOrder int
	err = tx.QueryRow(`SELECT group_name, group_order, sort_order FROM servers WHERE id = ?`, s.ID).
		Scan(&oldGroup, &groupOrder, &sortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("读取服务器记录失败: %w", err)
	}
	canonical, err := canonicalGroup(tx, s.GroupName)
	if err != nil {
		return fmt.Errorf("规范化分组名失败: %w", err)
	}
	s.GroupName = canonical
	if s.GroupName != oldGroup {
		groupOrder, err = nextGroupOrder(tx, s.GroupName)
		if err != nil {
			return fmt.Errorf("计算分组顺序失败: %w", err)
		}
		sortOrder, err = nextSortOrder(tx, s.GroupName)
		if err != nil {
			return fmt.Errorf("计算服务器顺序失败: %w", err)
		}
	}

	_, err = tx.Exec(
		`UPDATE servers
		 SET name = ?, group_name = ?, host = ?, port = ?, username = ?,
		     password = ?, identity = ?, note = ?, group_order = ?, sort_order = ?,
		     updated_at = datetime('now')
		 WHERE id = ?`,
		s.Name, s.GroupName, s.Host, s.Port, s.Username, password,
		nullableString(s.Identity), nullableString(s.Note), groupOrder, sortOrder, s.ID,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrDuplicateName
		}
		return fmt.Errorf("更新服务器记录失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交服务器更新失败: %w", err)
	}
	s.GroupOrder = groupOrder
	s.SortOrder = sortOrder
	return nil
}

// RenameGroup 批量重命名分组（更新组内全部服务器）。
// 若 newName 已存在则合并：原组服务器按原顺序追加到目标组末尾，并沿用目标组顺序。
func (d *DB) RenameGroup(oldName, newName string) (int64, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return 0, fmt.Errorf("未分组不支持重命名")
	}
	if newName == "" {
		return 0, fmt.Errorf("新分组名不能为空")
	}
	if oldName == newName {
		return 0, nil
	}

	tx, err := d.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 大小写不敏感地查找目标分组实际名称。
	targetName := ""
	sameGroupCaseRename := false
	rowsGroups, err := tx.Query(`SELECT DISTINCT group_name FROM servers WHERE group_name != ''`)
	if err != nil {
		return 0, fmt.Errorf("查询分组列表失败: %w", err)
	}
	for rowsGroups.Next() {
		var name string
		if err := rowsGroups.Scan(&name); err != nil {
			_ = rowsGroups.Close()
			return 0, fmt.Errorf("读取分组列表失败: %w", err)
		}
		if name == oldName && strings.EqualFold(oldName, newName) {
			sameGroupCaseRename = true
		}
		if strings.EqualFold(name, newName) && !strings.EqualFold(name, oldName) {
			targetName = name
		}
	}
	if err := rowsGroups.Err(); err != nil {
		_ = rowsGroups.Close()
		return 0, fmt.Errorf("遍历分组列表失败: %w", err)
	}
	_ = rowsGroups.Close()

	if sameGroupCaseRename || targetName == "" {
		// 仅大小写改名或改到不存在的新分组：原地更新，保留组顺序与组内顺序。
		res, err := tx.Exec(
			`UPDATE servers SET group_name = ?, updated_at = datetime('now') WHERE group_name = ?`,
			newName, oldName,
		)
		if err != nil {
			return 0, fmt.Errorf("重命名分组失败: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("获取更新行数失败: %w", err)
		}
		if n == 0 {
			return 0, ErrNotFound
		}
		if err := tx.Commit(); err != nil {
			return 0, fmt.Errorf("提交分组重命名失败: %w", err)
		}
		return n, nil
	}

	var targetOrder int
	if err := tx.QueryRow(
		`SELECT group_order FROM servers WHERE group_name = ? ORDER BY id LIMIT 1`, targetName,
	).Scan(&targetOrder); err != nil {
		return 0, fmt.Errorf("查询目标分组失败: %w", err)
	}

	rows, err := tx.Query(
		`SELECT id FROM servers WHERE group_name = ? ORDER BY sort_order, lower(name), id`, oldName,
	)
	if err != nil {
		return 0, fmt.Errorf("查询旧分组服务器失败: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("读取旧分组服务器失败: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("遍历旧分组服务器失败: %w", err)
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return 0, ErrNotFound
	}

	var maxSort int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(sort_order), -1) FROM servers WHERE group_name = ?`, targetName).Scan(&maxSort); err != nil {
		return 0, fmt.Errorf("查询目标组顺序失败: %w", err)
	}
	for i, id := range ids {
		if _, err := tx.Exec(
			`UPDATE servers SET group_name = ?, group_order = ?, sort_order = ?, updated_at = datetime('now') WHERE id = ?`,
			targetName, targetOrder, maxSort+1+i, id,
		); err != nil {
			return 0, fmt.Errorf("合并分组失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交分组合并失败: %w", err)
	}
	return int64(len(ids)), nil
}

// GetSetting 读取 setting 键值；不存在返回 false。
func (d *DB) GetSetting(key string) (string, bool, error) {
	var value string
	err := d.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("读取设置 %s 失败: %w", key, err)
	}
	return value, true, nil
}

// SetSetting 写入或更新 setting 键值。
func (d *DB) SetSetting(key, value string) error {
	_, err := d.db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("保存设置 %s 失败: %w", key, err)
	}
	return nil
}

// SetGroupOrder 按给定顺序重命名分组的 group_order（未分组空字符串固定最后，不参与）。
func (d *DB) SetGroupOrder(names []string) error {
	tx, err := d.db.Begin()
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	order := 0
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, err := tx.Exec(`UPDATE servers SET group_order = ? WHERE group_name = ?`, order, name); err != nil {
			return fmt.Errorf("更新分组顺序失败: %w", err)
		}
		order++
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交分组顺序失败: %w", err)
	}
	return nil
}

// SetServerOrder 按给定 ID 顺序重写组内服务器的 sort_order。
func (d *DB) SetServerOrder(ids []int64) error {
	tx, err := d.db.Begin()
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for i, id := range ids {
		res, err := tx.Exec(`UPDATE servers SET sort_order = ? WHERE id = ?`, i, id)
		if err != nil {
			return fmt.Errorf("更新服务器顺序失败: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("获取更新行数失败: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交服务器顺序失败: %w", err)
	}
	return nil
}

// GetServerByName 按名称查询服务器。
func (d *DB) GetServerByName(name string) (*Server, error) {
	row := d.db.QueryRow(`SELECT `+serverColumns+` FROM servers WHERE name = ?`, strings.TrimSpace(name))
	s, err := scanServer(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询服务器失败: %w", err)
	}
	return s, nil
}

// DeleteServerByName 按名称删除服务器，不存在时返回 ErrNotFound。
func (d *DB) DeleteServerByName(name string) error {
	res, err := d.db.Exec(`DELETE FROM servers WHERE name = ?`, strings.TrimSpace(name))
	if err != nil {
		return fmt.Errorf("删除服务器失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("获取删除行数失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetKnownHost 按 host:port 与密钥类型查询主机密钥；不存在时返回 false。
func (d *DB) GetKnownHost(addr, keyType string) (KnownHost, bool, error) {
	var kh KnownHost
	err := d.db.QueryRow(
		`SELECT addr, key_type, public_key, added_at FROM known_hosts WHERE addr = ? AND key_type = ?`, addr, keyType,
	).Scan(&kh.Addr, &kh.KeyType, &kh.PublicKey, &kh.AddedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return KnownHost{}, false, nil
	}
	if err != nil {
		return KnownHost{}, false, fmt.Errorf("查询 known_hosts 失败: %w", err)
	}
	return kh, true, nil
}

// SaveKnownHost 按 addr + key_type 写入或更新主机密钥。
func (d *DB) SaveKnownHost(kh KnownHost) error {
	_, err := d.db.Exec(
		`INSERT INTO known_hosts (addr, key_type, public_key) VALUES (?, ?, ?)
		 ON CONFLICT(addr, key_type) DO UPDATE SET public_key = excluded.public_key,
		                                           added_at = datetime('now')`,
		kh.Addr, kh.KeyType, kh.PublicKey,
	)
	if err != nil {
		return fmt.Errorf("保存 known_hosts 失败: %w", err)
	}
	return nil
}
