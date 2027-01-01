// Package cli 实现 conch 的命令行子命令与 TUI 登录入口。
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"conch/internal/crypto"
	sftpx "conch/internal/sftp"
	"conch/internal/sshx"
	"conch/internal/store"
	"conch/internal/term"
	"conch/internal/tui"
)

const usage = `conch — 海螺：命令行 SSH 连接管理器

用法:
  conch                                          打开 TUI 服务器列表，Enter 登录
  conch add <name> --host <host> --user <user> [选项]
  conch ls                                       列出所有服务器
  conch rm <name>                                删除指定服务器
  conch put <name> <local> <remote> [-r] [-c] [-y]  上传文件或目录（多源时目标为目录）
  conch get <name> <remote> <local> [-r] [-c] [-y]  下载文件或目录（多源时目标为目录）
  conch import-ssh-config [path]                 从 ~/.ssh/config 导入服务器（按别名前缀分组）
  conch version                                  显示版本
  conch help                                     显示本帮助

add 选项:
  --host <host>        主机地址（必填）
  --port <port>        SSH 端口（默认 22）
  --user <user>        用户名（必填）
  --group <group>      分组名（可选，默认未分组）
  --password           在终端隐藏输入密码
  --password-stdin     从标准输入读取密码（适合脚本/管道）
  --identity <path>    私钥路径（可选）
  --note <note>        备注（可选）

put/get 选项:
  -r, --recursive      递归传输目录（目标即镜像目录）
  -c, --continue       断点续传（已存在且小于源的文件接着传，不弹覆盖确认）
  -y, --yes            直接覆盖已存在目标，不再询问
`

// Run 是 CLI 入口：无参数进入 TUI 列表。
func Run(args []string) error {
	if len(args) == 0 {
		return runTUI()
	}
	switch args[0] {
	case "add":
		return runAdd(args[1:])
	case "ls", "list":
		return runList()
	case "rm", "delete":
		return runRemove(args[1:])
	case "put":
		return runPut(args[1:])
	case "get":
		return runGet(args[1:])
	case "import-ssh-config", "import-ssh":
		return runImportSSHConfig(args[1:])
	case "version", "--version", "-v":
		fmt.Printf("conch %s\n", Version)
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

func runAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var host, user, group, identity, note string
	var port int
	var passwordPrompt, passwordStdin bool
	fs.StringVar(&host, "host", "", "主机地址")
	fs.IntVar(&port, "port", 22, "SSH 端口")
	fs.StringVar(&user, "user", "", "用户名")
	fs.StringVar(&group, "group", "", "分组名")
	fs.BoolVar(&passwordPrompt, "password", false, "隐藏输入密码")
	fs.BoolVar(&passwordStdin, "password-stdin", false, "从标准输入读取密码")
	fs.StringVar(&identity, "identity", "", "私钥路径")
	fs.StringVar(&note, "note", "", "备注")

	name, flagArgs := splitAddArgs(args)
	if err := fs.Parse(flagArgs); err != nil {
		return fmt.Errorf("参数错误: %w", err)
	}
	if fs.NArg() != 0 || strings.TrimSpace(name) == "" {
		return errors.New("用法: conch add <name> --host <host> --user <user> [选项]")
	}
	if passwordPrompt && passwordStdin {
		return errors.New("--password 与 --password-stdin 不能同时使用")
	}
	name = strings.TrimSpace(name)

	var password string
	var havePassword bool
	if passwordPrompt {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("--password 需要在交互式终端中使用；脚本请改用 --password-stdin")
		}
		pw, err := readHidden("请输入密码（输入不回显）: ")
		if err != nil {
			return err
		}
		if pw == "" {
			return errors.New("密码不能为空")
		}
		password, havePassword = pw, true
	} else if passwordStdin {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("读取标准输入密码失败: %w", err)
		}
		pw := strings.TrimRight(string(data), "\r\n")
		if pw == "" {
			return errors.New("从标准输入读取到的密码为空")
		}
		password, havePassword = pw, true
	}

	var blob []byte
	if havePassword {
		key, err := crypto.LoadOrCreateMasterKey()
		if err != nil {
			return err
		}
		c, err := crypto.New(key)
		if err != nil {
			return err
		}
		blob, err = c.Encrypt(password)
		if err != nil {
			return fmt.Errorf("加密密码失败: %w", err)
		}
	}

	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	srv := &store.Server{
		Name:      name,
		GroupName: group,
		Host:      host,
		Port:      port,
		Username:  user,
		Password:  blob,
		Identity:  identity,
		Note:      note,
	}
	if err := db.CreateServer(srv); err != nil {
		if errors.Is(err, store.ErrDuplicateName) {
			return fmt.Errorf("服务器 %q 已存在", name)
		}
		return err
	}
	fmt.Printf("已添加服务器: %s\n", srv.Name)
	return nil
}

var addValueFlags = map[string]bool{
	"host": true, "port": true, "user": true, "group": true,
	"identity": true, "note": true,
}

// splitAddArgs 允许名称出现在选项之前或之后（标准 flag 包只解析首个非选项参数之前的选项）。
func splitAddArgs(args []string) (name string, flagArgs []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flagArgs = append(flagArgs, a)
			trimmed := strings.TrimLeft(a, "-")
			if strings.Contains(trimmed, "=") {
				continue
			}
			if addValueFlags[trimmed] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		if name == "" {
			name = a
			continue
		}
		flagArgs = append(flagArgs, a)
	}
	return name, flagArgs
}

func runList() error {
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	list, err := db.ListServers()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("暂无服务器记录，请使用 `conch add` 添加。")
		return nil
	}
	printServerTable(os.Stdout, list)
	return nil
}

func runRemove(args []string) error {
	if len(args) != 1 {
		return errors.New("用法: conch rm <name>")
	}
	name := strings.TrimSpace(args[0])
	if name == "" {
		return errors.New("用法: conch rm <name>")
	}
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if err := db.DeleteServerByName(name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("服务器 %q 不存在", name)
		}
		return err
	}
	fmt.Printf("已删除服务器: %s\n", name)
	return nil
}

func printServerTable(w io.Writer, list []*store.Server) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "序号\t名称\t分组\t主机\t端口\t用户名\t密码\t备注")
	for i, s := range list {
		group := s.GroupName
		if group == "" {
			group = "(未分组)"
		}
		password := "-"
		if len(s.Password) > 0 {
			password = "******"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n",
			i+1, s.Name, group, s.Host, s.Port, s.Username, password, s.Note)
	}
	_ = tw.Flush()
}

// runTUI 循环运行 TUI 列表：选中服务器后退出 TUI（确保 alt screen 关闭），
// 再进入 raw 模式的 PTY 会话；shell 退出后回到 TUI 列表。
func runTUI() error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("conch 的 TUI 需要在交互式终端中运行；非交互环境请使用 conch ls / add / rm")
	}
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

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
// 登录会话与 SFTP 传输共用同一套连接逻辑，不重复输入密码。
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
