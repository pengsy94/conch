// Package store 负责 SQLite 数据库的打开、迁移与 CRUD。
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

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
	switch {
	case version == schemaVersion:
		return nil
	case version == 0:
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("开启迁移事务失败: %w", err)
		}
		defer func() { _ = tx.Rollback() }()

		if _, err := tx.Exec(schemaV1); err != nil {
			return fmt.Errorf("初始化数据库表失败: %w", err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			return fmt.Errorf("写入数据库版本失败: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("提交迁移事务失败: %w", err)
		}
		return nil
	case version > schemaVersion:
		return fmt.Errorf("数据库版本 %d 高于程序支持版本 %d，请升级 conch", version, schemaVersion)
	default:
		return fmt.Errorf("不支持的数据库版本 %d（当前最高 %d）", version, schemaVersion)
	}
}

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

// CreateServer 插入一条服务器记录并回填 ID 与时间戳。
func (d *DB) CreateServer(s *Server) error {
	if err := validateServer(s); err != nil {
		return err
	}
	var password any
	if len(s.Password) > 0 {
		password = s.Password
	}
	res, err := d.db.Exec(
		`INSERT INTO servers (name, group_name, host, port, username, password, identity, note)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.GroupName, s.Host, s.Port, s.Username, password,
		nullableString(s.Identity), nullableString(s.Note),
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
	s.ID = id
	return nil
}

const serverColumns = `id, name, group_name, host, port, username, password, identity, note, created_at, updated_at`

func scanServer(scanner interface{ Scan(...any) error }) (*Server, error) {
	var s Server
	var identity, note sql.NullString
	if err := scanner.Scan(
		&s.ID, &s.Name, &s.GroupName, &s.Host, &s.Port, &s.Username,
		&s.Password, &identity, &note, &s.CreatedAt, &s.UpdatedAt,
	); err != nil {
		return nil, err
	}
	s.Identity = fromNullString(identity)
	s.Note = fromNullString(note)
	return &s, nil
}

// ListServers 返回全部服务器：未分组置底，组名与名称不区分大小写升序。
func (d *DB) ListServers() ([]*Server, error) {
	rows, err := d.db.Query(
		`SELECT ` + serverColumns + ` FROM servers
		 ORDER BY CASE WHEN group_name = '' THEN 1 ELSE 0 END,
		          lower(group_name), lower(name), id`,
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
	res, err := d.db.Exec(
		`UPDATE servers
		 SET name = ?, group_name = ?, host = ?, port = ?, username = ?,
		     password = ?, identity = ?, note = ?, updated_at = datetime('now')
		 WHERE id = ?`,
		s.Name, s.GroupName, s.Host, s.Port, s.Username, password,
		nullableString(s.Identity), nullableString(s.Note), s.ID,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrDuplicateName
		}
		return fmt.Errorf("更新服务器记录失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("获取更新行数失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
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

// GetKnownHost 查询主机密钥；不存在时返回 false。
func (d *DB) GetKnownHost(addr string) (KnownHost, bool, error) {
	var kh KnownHost
	err := d.db.QueryRow(
		`SELECT addr, key_type, public_key, added_at FROM known_hosts WHERE addr = ?`, addr,
	).Scan(&kh.Addr, &kh.KeyType, &kh.PublicKey, &kh.AddedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return KnownHost{}, false, nil
	}
	if err != nil {
		return KnownHost{}, false, fmt.Errorf("查询 known_hosts 失败: %w", err)
	}
	return kh, true, nil
}

// SaveKnownHost 写入或更新主机密钥。
func (d *DB) SaveKnownHost(kh KnownHost) error {
	_, err := d.db.Exec(
		`INSERT INTO known_hosts (addr, key_type, public_key) VALUES (?, ?, ?)
		 ON CONFLICT(addr) DO UPDATE SET key_type = excluded.key_type,
		                                 public_key = excluded.public_key,
		                                 added_at = datetime('now')`,
		kh.Addr, kh.KeyType, kh.PublicKey,
	)
	if err != nil {
		return fmt.Errorf("保存 known_hosts 失败: %w", err)
	}
	return nil
}
