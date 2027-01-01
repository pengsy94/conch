package sftp

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func startTestSFTP(t *testing.T) (root, addr string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("进程内 SFTP 集成测试依赖 POSIX 路径/符号链接语义，Windows 上跳过")
	}
	root = t.TempDir()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey: %v", err)
	}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if meta.User() == "test" && string(pass) == "pw" {
				return nil, nil
			}
			return nil, fmt.Errorf("permission denied")
		},
	}
	serverCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveTestConn(conn, serverCfg, root)
		}
	}()
	return root, ln.Addr().String()
}

func serveTestConn(conn net.Conn, cfg *ssh.ServerConfig, root string) {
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

func dialTestClient(t *testing.T, addr string) *Client {
	t.Helper()
	sshClient, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "test",
		Auth:            []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh.Dial: %v", err)
	}
	t.Cleanup(func() { _ = sshClient.Close() })
	c, err := New(sshClient)
	if err != nil {
		t.Fatalf("sftp.New: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestResolveRemotePath(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	if got, err := c.ResolveRemotePath("/a/b/../c"); err != nil || got != "/a/c" {
		t.Fatalf("绝对路径解析 = %q, %v", got, err)
	}
	got, err := c.ResolveRemotePath("dir/file.txt")
	if err != nil {
		t.Fatalf("相对路径解析: %v", err)
	}
	if got != filepath.ToSlash(filepath.Join(root, "dir", "file.txt")) {
		t.Fatalf("相对路径解析 = %q, want under %q", got, root)
	}
	// 不自动展开 ~
	got, err = c.ResolveRemotePath("~/x")
	if err != nil {
		t.Fatalf("~ 路径解析: %v", err)
	}
	wantTilde := filepath.ToSlash(filepath.Join(root, "~", "x"))
	if got != wantTilde {
		t.Fatalf("~ 不应展开为家目录，got %q want %q", got, wantTilde)
	}
	if _, err := c.ResolveRemotePath(""); err == nil {
		t.Fatal("空路径应报错")
	}
}

func TestUploadDownloadRoundTrip(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	payload := make([]byte, 2*1024*1024+123)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	localSrc := filepath.Join(t.TempDir(), "源 文件.bin")
	if err := os.WriteFile(localSrc, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, exists, err := c.StatRemote("nested/dir/remote.bin"); err != nil || exists {
		t.Fatalf("上传前远端不应存在: exists=%v err=%v", exists, err)
	}

	var upDone, upTotal int64
	upCalls := 0
	n, err := c.Upload(localSrc, "nested/dir/remote.bin", func(done, total int64) {
		upCalls++
		upDone, upTotal = done, total
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if n != int64(len(payload)) || upDone != int64(len(payload)) || upTotal != int64(len(payload)) {
		t.Fatalf("上传进度/字节数不符: n=%d done=%d total=%d calls=%d", n, upDone, upTotal, upCalls)
	}
	remoteOnDisk := filepath.Join(root, "nested", "dir", "remote.bin")
	gotRemote, err := os.ReadFile(remoteOnDisk)
	if err != nil {
		t.Fatalf("读取远端落盘文件: %v", err)
	}
	if !bytes.Equal(gotRemote, payload) {
		t.Fatal("上传后远端内容与本地不一致")
	}

	info, exists, err := c.StatRemote("nested/dir/remote.bin")
	if err != nil || !exists || info.Size() != int64(len(payload)) {
		t.Fatalf("StatRemote: exists=%v info=%v err=%v", exists, info, err)
	}

	localDst := filepath.Join(t.TempDir(), "下载目录", "子目录", "local.bin")
	var downDone, downTotal int64
	downCalls := 0
	n, err = c.Download("nested/dir/remote.bin", localDst, func(done, total int64) {
		downCalls++
		downDone, downTotal = done, total
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if n != int64(len(payload)) || downDone != int64(len(payload)) || downTotal != int64(len(payload)) {
		t.Fatalf("下载进度/字节数不符: n=%d done=%d total=%d calls=%d", n, downDone, downTotal, downCalls)
	}
	gotLocal, err := os.ReadFile(localDst)
	if err != nil {
		t.Fatalf("读取下载文件: %v", err)
	}
	if !bytes.Equal(gotLocal, payload) {
		t.Fatal("下载内容与远端不一致")
	}
}

func TestTransferErrors(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	if _, err := c.Upload(filepath.Join(root, "missing-local"), "x", nil); err == nil {
		t.Fatal("本地文件不存在应报错")
	}
	if _, err := c.Upload(root, "x", nil); err == nil {
		t.Fatal("上传目录应提示不支持")
	}
	if err := os.MkdirAll(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Download("adir", filepath.Join(t.TempDir(), "out"), nil); err == nil {
		t.Fatal("下载目录应提示不支持")
	}
	if _, err := c.Download("no-such-file", filepath.Join(t.TempDir(), "out"), nil); err == nil {
		t.Fatal("下载不存在文件应报错")
	}
	if _, exists, err := c.StatRemote("no-such-file"); err != nil || exists {
		t.Fatalf("StatRemote 不存在应返回 exists=false err=nil: exists=%v err=%v", exists, err)
	}
}

func TestUploadEmptyFile(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	local := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(local, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var lastDone, lastTotal int64
	n, err := c.Upload(local, "empty.txt", func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("Upload empty: %v", err)
	}
	if n != 0 || lastDone != 0 || lastTotal != 0 {
		t.Fatalf("空文件结果不符: n=%d done=%d total=%d", n, lastDone, lastTotal)
	}
	if _, err := os.Stat(filepath.Join(root, "empty.txt")); err != nil {
		t.Fatalf("空文件应已创建: %v", err)
	}
}
