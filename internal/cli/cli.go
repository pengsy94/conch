// Package cli 实现 conch 的命令行入口与 TUI 登录/文件管理衔接。
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"conch/internal/crypto"
	sftpx "conch/internal/sftp"
	"conch/internal/sshx"
	"conch/internal/store"
	"conch/internal/term"
	"conch/internal/tui"
)

const usage = `conch — 海螺：命令行 SSH 连接管理器

用法:
  conch                          打开 TUI 服务器列表
  conch import-ssh-config [path] 从 ~/.ssh/config 导入服务器（按 Host 别名前缀分组；默认 ~/.ssh/config）
  conch update [-y]              检查并在线升级到最新 Release（SHA-256 校验）
  conch version                  显示版本
  conch help                     显示本帮助

服务器列表（TUI）:
  ↑↓/jk、PgUp/PgDn、Home/End    移动光标
  Enter                         组行折叠/展开；服务器行登录
  Space、←、→                   折叠/展开分组（过滤状态下组强制展开）
  J / K                         调整分组或组内服务器顺序
  /                             实时搜索（Enter 确认，Esc 清空）
  a / e / d                     新增服务器 / 编辑（组行上重命名分组）/ 删除（需确认）
  f                             打开文件管理器
  q                             退出

文件管理器（TUI）:
  Tab                           切换本地 / 远程栏
  ↑↓/jk、PgUp/PgDn、Home/End    移动光标
  Enter / Backspace             进入目录 / 返回上级
  Space                         标记 / 取消标记当前项
  u / d                         上传本地项到远程 / 下载远程项到本地
  n / m / D                     新建目录 / 重命名 / 删除（删除需确认）
  x                             取消全部传输（已写入部分保留，可续传）
  y / c / n                     覆盖确认：覆盖 / 断点续传 / 取消
  r / q                         刷新列表 / 返回服务器列表
`

// Run 是 CLI 入口：无参数进入 TUI 列表。
func Run(args []string) error {
	if len(args) == 0 {
		return runTUI()
	}
	switch args[0] {
	case "import-ssh-config", "import-ssh":
		return runImportSSHConfig(args[1:])
	case "update", "upgrade":
		return runUpdate(args[1:])
	case "version", "--version", "-v":
		fmt.Printf("conch %s (%s)\n", Version, strings.ReplaceAll(BuildDate, "T", " "))
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	default:
		return fmt.Errorf("未知子命令 %q\n\n%s", args[0], usage)
	}
}

func openDB() (*store.DB, error) {
	path, err := store.DefaultPath()
	if err != nil {
		return nil, err
	}
	return store.Open(path)
}

// runTUI 循环运行 TUI 列表：选中服务器后退出 TUI（确保 alt screen 关闭），
// 再进入 raw 模式的 PTY 会话；shell 退出后回到 TUI 列表。
func runTUI() error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("conch 的 TUI 需要在交互式终端中运行")
	}
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if maybeAutoUpdate(db) {
		return nil
	}

	for {
		result, err := tui.Run(db)
		if err != nil {
			return err
		}
		switch {
		case result.Login != nil:
			srv := result.Login
			fmt.Printf("正在连接 %s（%s@%s:%d）...\n", srv.Name, srv.Username, srv.Host, srv.Port)
			if err := LoginServer(db, srv); err != nil {
				fmt.Fprintln(os.Stderr, "登录失败:", err)
				if !waitEnter("按回车返回服务器列表...") {
					return nil
				}
			}
		case result.Files != nil:
			srv := result.Files
			fmt.Printf("正在连接 %s（%s@%s:%d）...\n", srv.Name, srv.Username, srv.Host, srv.Port)
			if err := openFileManager(db, srv); err != nil {
				fmt.Fprintln(os.Stderr, "文件管理器错误:", err)
				if !waitEnter("按回车返回服务器列表...") {
					return nil
				}
			}
		default:
			return nil
		}
	}
}

func waitEnter(prompt string) bool {
	fmt.Fprint(os.Stderr, prompt)
	reader := bufio.NewReader(os.Stdin)
	_, err := reader.ReadString('\n')
	return err == nil
}

func openFileManager(db *store.DB, srv *store.Server) error {
	client, err := connectServer(db, srv)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	sc, err := sftpx.New(client.Client)
	if err != nil {
		return err
	}
	defer func() { _ = sc.Close() }()

	return tui.RunFiles(srv, sc)
}

// connectServer 解密密码、完成认证与主机密钥校验，返回可复用的 SSH 客户端。
// 登录会话与 SFTP 文件管理共用同一套连接逻辑，不重复输入密码。
func connectServer(db *store.DB, srv *store.Server) (*sshx.Client, error) {
	var password string
	if len(srv.Password) > 0 {
		key, err := crypto.LoadOrCreateMasterKey()
		if err != nil {
			return nil, err
		}
		c, err := crypto.New(key)
		if err != nil {
			return nil, err
		}
		password, err = c.Decrypt(srv.Password)
		if err != nil {
			return nil, fmt.Errorf("解密服务器 %q 的密码失败: %w", srv.Name, err)
		}
	}

	addr := net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))
	cfg := sshx.Config{
		Host:       srv.Host,
		Port:       srv.Port,
		Username:   srv.Username,
		Password:   password,
		Identity:   srv.Identity,
		Passphrase: promptPassphrase,
		HostKeyCallback: sshx.HostKeyCallback(addr, db, func(addr, keyType, fingerprint string) (bool, error) {
			return sshx.ReadConfirm(os.Stdin, os.Stderr, addr, keyType, fingerprint)
		}),
	}
	return dialWithHostKeyReset(db, cfg)
}

// dialWithHostKeyReset 建立连接；遇到主机密钥变更时经二次确认后更新本地指纹并重试一次。
func dialWithHostKeyReset(db *store.DB, cfg sshx.Config) (*sshx.Client, error) {
	client, err := sshx.Dial(context.Background(), cfg)
	if err == nil {
		return client, nil
	}
	var mismatch *sshx.HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		return nil, err
	}
	ok, confirmErr := sshx.ConfirmHostKeyReset(os.Stdin, os.Stderr, mismatch)
	if confirmErr != nil {
		return nil, fmt.Errorf("确认主机密钥更新失败: %w", confirmErr)
	}
	if !ok {
		return nil, err
	}
	if err := db.SaveKnownHost(store.KnownHost{
		Addr:      mismatch.Addr,
		KeyType:   mismatch.NewKeyType,
		PublicKey: mismatch.NewPublicKey,
	}); err != nil {
		return nil, fmt.Errorf("更新主机密钥失败: %w", err)
	}
	return sshx.Dial(context.Background(), cfg)
}

// LoginServer 解密密码、完成认证与主机密钥校验，并进入 PTY 透传会话。
func LoginServer(db *store.DB, srv *store.Server) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("登录需要在交互式终端中运行")
	}
	client, err := connectServer(db, srv)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	return sshx.RunShell(client.Client, os.Stdin, os.Stdout, os.Stderr)
}

func promptPassphrase(prompt string) (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("当前不是交互式终端，无法读取私钥口令")
	}
	return readHidden(prompt)
}

func readHidden(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("读取隐藏输入失败: %w", err)
	}
	return string(pw), nil
}
