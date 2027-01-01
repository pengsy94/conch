package tui

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	sftpx "conch/internal/sftp"
	"conch/internal/store"
)

func TestSortFileEntries(t *testing.T) {
	entries := []fileEntry{
		{name: "b.txt"},
		{name: "zdir", isDir: true},
		{name: "A.txt"},
		{name: "adir", isDir: true},
		{name: "link", isSymlink: true},
	}
	sortFileEntries(entries)
	var got []string
	for _, e := range entries {
		got = append(got, e.name)
	}
	want := []string{"adir", "zdir", "A.txt", "b.txt", "link"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("排序结果 = %v, want %v", got, want)
	}
}

func TestFormatSize(t *testing.T) {
	cases := map[int64]string{
		-1:                     "0 B",
		0:                      "0 B",
		1023:                   "1023 B",
		1024:                   "1.0 KB",
		1536:                   "1.5 KB",
		1024 * 1024:            "1.0 MB",
		5 * 1024 * 1024 * 1024: "5.0 GB",
	}
	for in, want := range cases {
		if got := formatSize(in); got != want {
			t.Fatalf("formatSize(%d) = %q, want %q", in, got, want)
		}
	}
}

func startTUITestSFTP(t *testing.T) (root string, sc *sftpx.Client) {
	t.Helper()
	root = t.TempDir()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if meta.User() == "test" && string(pass) == "pw" {
				return nil, nil
			}
			return nil, fmt.Errorf("permission denied")
		},
	}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveTUITestConn(conn, cfg, root)
		}
	}()

	sshClient, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		Auth:            []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sshClient.Close() })
	sc, err = sftpx.New(sshClient)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sc.Close() })
	return root, sc
}

func serveTUITestConn(conn net.Conn, cfg *ssh.ServerConfig, root string) {
	sconn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer func() { _ = sconn.Close() }()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, requests, err := newCh.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer func() { _ = ch.Close() }()
			for req := range requests {
				if req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp" {
					_ = req.Reply(true, nil)
					svr, err := pkgsftp.NewServer(ch, pkgsftp.WithServerWorkingDirectory(root))
					if err == nil {
						_ = svr.Serve()
					}
					return
				}
				_ = req.Reply(false, nil)
			}
		}()
	}
}

func newTestFileModel(t *testing.T, localDir string) (*FileModel, string) {
	t.Helper()
	root, sc := startTUITestSFTP(t)
	srv := &store.Server{Name: "test", Host: "127.0.0.1", Port: 22, Username: "test"}
	fm, err := NewFileModel(srv, sc)
	if err != nil {
		t.Fatalf("NewFileModel: %v", err)
	}
	fm.width, fm.height = 120, 30
	fm.changeDir(0, localDir)
	if fm.status != "" {
		t.Fatalf("切换本地目录失败: %s", fm.status)
	}
	return fm, root
}

func setPaneCursor(t *testing.T, fm *FileModel, idx int, name string) {
	t.Helper()
	p := fm.pane(idx)
	for i, e := range p.entries {
		if e.name == name {
			p.cursor = i
			return
		}
	}
	t.Fatalf("目录中找不到条目 %q: %+v", name, p.entries)
}

func pumpTransfers(t *testing.T, fm *FileModel, cmd tea.Cmd) {
	t.Helper()
	for steps := 0; cmd != nil; steps++ {
		if steps > 1000 {
			t.Fatal("传输事件循环次数过多")
		}
		msg := cmd()
		if msg == nil {
			break
		}
		_, next := fm.Update(msg)
		cmd = next
	}
}

func TestFileManagerUploadDownloadQueue(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "info.txt"), []byte("hello upload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(localDir, "sub", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "sub", "nested.txt"), []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 本地符号链接应被跳过
	if err := os.Symlink(filepath.Join(localDir, "info.txt"), filepath.Join(localDir, "link.txt")); err != nil {
		t.Fatal(err)
	}

	fm, root := newTestFileModel(t, localDir)

	// 单文件上传（标记后 u）
	setPaneCursor(t, fm, 0, "info.txt")
	fm.Update(tea.KeyMsg{Type: tea.KeySpace})
	_, cmd := fm.Update(runeKey("u"))
	pumpTransfers(t, fm, cmd)
	if fm.done != 1 || fm.failed != 0 {
		t.Fatalf("单文件上传计数不符: done=%d failed=%d status=%q", fm.done, fm.failed, fm.status)
	}
	got, err := os.ReadFile(filepath.Join(root, "info.txt"))
	if err != nil || string(got) != "hello upload" {
		t.Fatalf("远端文件内容不符: %q err=%v", got, err)
	}
	if !strings.Contains(fm.status, "已完成: info.txt") {
		t.Fatalf("状态应提示完成: %q", fm.status)
	}
	foundRemote := false
	for _, e := range fm.right.entries {
		if e.name == "info.txt" {
			foundRemote = true
		}
	}
	if !foundRemote {
		t.Fatal("上传后远程列表应刷新出新文件")
	}

	// 取消标记 info.txt，标记 sub 目录递归上传
	setPaneCursor(t, fm, 0, "info.txt")
	fm.Update(tea.KeyMsg{Type: tea.KeySpace})
	setPaneCursor(t, fm, 0, "sub")
	fm.Update(tea.KeyMsg{Type: tea.KeySpace})
	_, cmd = fm.Update(runeKey("u"))
	pumpTransfers(t, fm, cmd)
	if fm.done != 2 || fm.failed != 0 {
		t.Fatalf("递归上传计数不符: done=%d failed=%d status=%q", fm.done, fm.failed, fm.status)
	}
	if b, err := os.ReadFile(filepath.Join(root, "sub", "nested.txt")); err != nil || string(b) != "nested" {
		t.Fatalf("递归上传嵌套文件失败: %q err=%v", b, err)
	}
	if info, err := os.Stat(filepath.Join(root, "sub", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("递归上传应保留空目录: %v", err)
	}

	// 下载：远端文件覆盖本地已存在文件，触发确认
	if err := os.WriteFile(filepath.Join(root, "remote.txt"), []byte("from remote"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fm.refreshPane(1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "remote.txt"), []byte("old local"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fm.refreshPane(0); err != nil {
		t.Fatal(err)
	}
	fm.Update(tea.KeyMsg{Type: tea.KeyTab})
	if fm.active != 1 {
		t.Fatal("Tab 应切到远程栏")
	}
	setPaneCursor(t, fm, 1, "remote.txt")
	_, cmd = fm.Update(runeKey("d"))
	if cmd != nil || fm.confirm == nil {
		t.Fatalf("目标已存在应弹出覆盖确认: confirm=%v cmd=%v", fm.confirm, cmd)
	}
	// 取消覆盖
	fm.Update(runeKey("n"))
	if fm.confirm != nil || fm.status != "已取消传输" {
		t.Fatalf("取消覆盖状态不符: confirm=%v status=%q", fm.confirm, fm.status)
	}
	if b, _ := os.ReadFile(filepath.Join(localDir, "remote.txt")); string(b) != "old local" {
		t.Fatalf("取消后本地文件不应变化: %q", b)
	}
	// 再次下载并确认覆盖
	_, cmd = fm.Update(runeKey("d"))
	if fm.confirm == nil {
		t.Fatal("应再次弹出覆盖确认")
	}
	_, cmd = fm.Update(runeKey("y"))
	pumpTransfers(t, fm, cmd)
	if fm.done != 3 || fm.failed != 0 {
		t.Fatalf("下载计数不符: done=%d failed=%d status=%q", fm.done, fm.failed, fm.status)
	}
	if b, err := os.ReadFile(filepath.Join(localDir, "remote.txt")); err != nil || string(b) != "from remote" {
		t.Fatalf("覆盖下载内容不符: %q err=%v", b, err)
	}

	// 目录进入 / 返回
	fm.Update(tea.KeyMsg{Type: tea.KeyTab}) // 切回本地
	setPaneCursor(t, fm, 0, "sub")
	fm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if fm.left.path != filepath.Join(localDir, "sub") {
		t.Fatalf("Enter 进入目录失败: %s", fm.left.path)
	}
	fm.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if fm.left.path != localDir {
		t.Fatalf("Backspace 返回上级失败: %s", fm.left.path)
	}
}

func TestFileManagerViewAndQuitGuard(t *testing.T) {
	fm, _ := newTestFileModel(t, t.TempDir())
	fm.width, fm.height = 100, 30
	view := fm.View()
	for _, want := range []string{"本地", "远程", "队列", "Tab 切栏"} {
		if !strings.Contains(view, want) {
			t.Fatalf("视图缺少 %q:\n%s", want, view)
		}
	}
	if lines := strings.Split(view, "\n"); len(lines) > fm.height {
		t.Fatalf("视图行数 %d 超过高度 %d", len(lines), fm.height)
	}

	// 传输进行中显示进度
	fm.running = &queuedJob{kind: kindUpload, display: "big.bin", done: 50, total: 100}
	view = fm.View()
	for _, want := range []string{"队列: 上传", "50%"} {
		if !strings.Contains(view, want) {
			t.Fatalf("进度视图缺少 %q:\n%s", want, view)
		}
	}
	// 传输进行中 q 被阻止
	_, cmd := fm.Update(runeKey("q"))
	if cmd != nil || !strings.Contains(fm.status, "传输进行中") {
		t.Fatalf("传输中 q 应被阻止: cmd=%v status=%q", cmd, fm.status)
	}
	fm.running = nil
	// 队列空闲后 q 退出
	_, cmd = fm.Update(runeKey("q"))
	if cmd == nil {
		t.Fatal("空闲时 q 应退出")
	}
}
