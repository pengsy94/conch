// Package sftp 封装 SFTP 会话、单文件上传/下载、远程路径解析与进度回调。
package sftp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// ProgressFunc 在传输过程中被调用，done 为已传输字节数，total 为总字节数。
type ProgressFunc func(done, total int64)

// Client 包装 pkg/sftp.Client。
type Client struct {
	sc *pkgsftp.Client
}

// New 在已有的 SSH 连接上打开 SFTP 子系统。
func New(sshClient *ssh.Client) (*Client, error) {
	sc, err := pkgsftp.NewClient(sshClient)
	if err != nil {
		return nil, fmt.Errorf("创建 SFTP 会话失败（SFTP 子系统）: %w", err)
	}
	return &Client{sc: sc}, nil
}

// Close 关闭 SFTP 会话。
func (c *Client) Close() error {
	return c.sc.Close()
}

// Getwd 返回远程工作目录（通常为登录用户家目录）。
func (c *Client) Getwd() (string, error) {
	return c.sc.Getwd()
}

// ReadDir 读取远程目录条目。
func (c *Client) ReadDir(absPath string) ([]os.FileInfo, error) {
	return c.sc.ReadDir(absPath)
}

// ResolveRemotePath 将远程路径解析为绝对 POSIX 路径：
// 绝对路径直接 Clean；相对路径基于 Getwd() 拼接；不自动展开 ~。
func (c *Client) ResolveRemotePath(p string) (string, error) {
	if p == "" {
		return "", errors.New("远程路径不能为空")
	}
	if path.IsAbs(p) {
		return path.Clean(p), nil
	}
	wd, err := c.sc.Getwd()
	if err != nil {
		return "", fmt.Errorf("获取远程工作目录失败: %w", err)
	}
	return path.Join(wd, p), nil
}

// StatRemote 查询远程路径；不存在时 returns exists=false 且 err 为 nil。
func (c *Client) StatRemote(remotePath string) (os.FileInfo, bool, error) {
	abs, err := c.ResolveRemotePath(remotePath)
	if err != nil {
		return nil, false, err
	}
	info, err := c.sc.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("查询远程文件 %s 失败: %w", abs, err)
	}
	return info, true, nil
}

// EnsureRemoteDir 确保远程目录存在（不存在则 MkdirAll；已存在但不是目录则报错）。
func (c *Client) EnsureRemoteDir(remotePath string) error {
	abs, err := c.ResolveRemotePath(remotePath)
	if err != nil {
		return err
	}
	if info, exists, err := c.statAbs(abs); err != nil {
		return err
	} else if exists && !info.IsDir() {
		return fmt.Errorf("远程路径 %s 已存在且不是目录", abs)
	}
	if err := c.sc.MkdirAll(abs); err != nil {
		return fmt.Errorf("创建远程目录 %s 失败: %w", abs, err)
	}
	return nil
}

// Upload 上传单个本地文件到远程路径（使用 ReadFrom 并发写入，不整文件读入内存）。
// 远程父目录不存在时自动创建。
func (c *Client) Upload(localPath, remotePath string, progress ProgressFunc) (int64, error) {
	localInfo, err := os.Stat(localPath)
	if err != nil {
		return 0, fmt.Errorf("读取本地文件 %s 失败: %w", localPath, err)
	}
	if localInfo.IsDir() {
		return 0, fmt.Errorf("本地路径 %s 是目录，暂不支持（递归传输将在 M2b 提供）", localPath)
	}

	absRemote, err := c.ResolveRemotePath(remotePath)
	if err != nil {
		return 0, err
	}
	if parent := path.Dir(absRemote); parent != "." && parent != "/" {
		if err := c.sc.MkdirAll(parent); err != nil {
			return 0, fmt.Errorf("创建远程目录 %s 失败: %w", parent, err)
		}
	}

	src, err := os.Open(localPath)
	if err != nil {
		return 0, fmt.Errorf("打开本地文件 %s 失败: %w", localPath, err)
	}
	defer func() { _ = src.Close() }()

	dst, err := c.sc.OpenFile(absRemote, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return 0, fmt.Errorf("打开远程文件 %s 失败: %w", absRemote, err)
	}
	defer func() { _ = dst.Close() }()

	tracker := newTracker(localInfo.Size(), progress)
	n, err := dst.ReadFrom(&progressReader{r: src, tracker: tracker})
	if err != nil {
		return n, fmt.Errorf("上传 %s -> %s 失败: %w", localPath, absRemote, err)
	}
	if err := dst.Close(); err != nil {
		return n, fmt.Errorf("关闭远程文件 %s 失败: %w", absRemote, err)
	}
	tracker.finish(n)
	return n, nil
}

// Download 下载远程单个文件到本地路径（使用 WriteTo 并发读取，不整文件读入内存）。
// 本地父目录不存在时自动创建。
func (c *Client) Download(remotePath, localPath string, progress ProgressFunc) (int64, error) {
	absRemote, err := c.ResolveRemotePath(remotePath)
	if err != nil {
		return 0, err
	}
	remoteInfo, err := c.sc.Stat(absRemote)
	if err != nil {
		return 0, fmt.Errorf("读取远程文件 %s 失败: %w", absRemote, err)
	}
	if remoteInfo.IsDir() {
		return 0, fmt.Errorf("远程路径 %s 是目录，暂不支持（递归传输将在 M2b 提供）", absRemote)
	}

	src, err := c.sc.Open(absRemote)
	if err != nil {
		return 0, fmt.Errorf("打开远程文件 %s 失败: %w", absRemote, err)
	}
	defer func() { _ = src.Close() }()

	if dir := filepath.Dir(localPath); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, fmt.Errorf("创建本地目录 %s 失败: %w", dir, err)
		}
	}
	dst, err := os.OpenFile(localPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, fmt.Errorf("打开本地文件 %s 失败: %w", localPath, err)
	}
	defer func() { _ = dst.Close() }()

	tracker := newTracker(remoteInfo.Size(), progress)
	n, err := src.WriteTo(&progressWriter{w: dst, tracker: tracker})
	if err != nil {
		return n, fmt.Errorf("下载 %s -> %s 失败: %w", absRemote, localPath, err)
	}
	if err := dst.Close(); err != nil {
		return n, fmt.Errorf("关闭本地文件 %s 失败: %w", localPath, err)
	}
	tracker.finish(n)
	return n, nil
}

type tracker struct {
	total    int64
	copied   atomic.Int64
	cb       ProgressFunc
	mu       sync.Mutex
	last     time.Time
	interval time.Duration
}

func newTracker(total int64, cb ProgressFunc) *tracker {
	return &tracker{total: total, cb: cb, interval: 100 * time.Millisecond}
}

func (t *tracker) add(n int) {
	if n <= 0 {
		return
	}
	t.copied.Add(int64(n))
	if t.cb == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	if t.last.IsZero() || now.Sub(t.last) >= t.interval {
		t.last = now
		done := t.copied.Load()
		t.mu.Unlock()
		t.cb(done, t.total)
		return
	}
	t.mu.Unlock()
}

func (t *tracker) finish(done int64) {
	if t.cb == nil {
		return
	}
	t.mu.Lock()
	t.last = time.Now()
	t.mu.Unlock()
	t.cb(done, t.total)
}

type progressReader struct {
	r       io.Reader
	tracker *tracker
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.tracker.add(n)
	return n, err
}

type progressWriter struct {
	w       io.Writer
	tracker *tracker
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.tracker.add(n)
	return n, err
}
