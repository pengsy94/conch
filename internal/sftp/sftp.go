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

// Upload 上传单个本地文件到远程路径（使用 ReadFrom 流式写入，不整文件读入内存）。
// 远程父目录不存在时自动创建；目标已存在时覆盖。
func (c *Client) Upload(localPath, remotePath string, progress ProgressFunc) (int64, error) {
	return c.uploadSingle(localPath, remotePath, false, progress)
}

// UploadResume 上传单个文件并支持断点续传：
// 若远程目标已存在且小于本地文件则从远程现有字节处续传；大小一致则跳过；否则从头覆盖。
func (c *Client) UploadResume(localPath, remotePath string, progress ProgressFunc) (int64, error) {
	return c.uploadSingle(localPath, remotePath, true, progress)
}

func (c *Client) uploadSingle(localPath, remotePath string, resume bool, progress ProgressFunc) (int64, error) {
	localInfo, err := os.Stat(localPath)
	if err != nil {
		return 0, fmt.Errorf("读取本地文件 %s 失败: %w", localPath, err)
	}
	if localInfo.IsDir() {
		return 0, fmt.Errorf("本地路径 %s 是目录，请使用递归传输", localPath)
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

	var offset int64
	openFlags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if resume {
		info, exists, err := c.statAbs(absRemote)
		if err != nil {
			return 0, err
		}
		if exists {
			if info.IsDir() {
				return 0, fmt.Errorf("远程目标 %s 是目录，无法覆盖为文件", absRemote)
			}
			if info.Mode().IsRegular() {
				switch {
				case info.Size() == localInfo.Size():
					if progress != nil {
						progress(localInfo.Size(), localInfo.Size())
					}
					return localInfo.Size(), nil
				case info.Size() > 0 && info.Size() < localInfo.Size():
					offset = info.Size()
					openFlags = os.O_WRONLY | os.O_CREATE
				}
			}
		}
	}

	src, err := os.Open(localPath)
	if err != nil {
		return 0, fmt.Errorf("打开本地文件 %s 失败: %w", localPath, err)
	}
	defer func() { _ = src.Close() }()
	if offset > 0 {
		if _, err := src.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("定位本地文件 %s 续传偏移 %d 失败: %w", localPath, offset, err)
		}
	}

	dst, err := c.sc.OpenFile(absRemote, openFlags)
	if err != nil {
		return 0, fmt.Errorf("打开远程文件 %s 失败: %w", absRemote, err)
	}
	defer func() { _ = dst.Close() }()
	if offset > 0 {
		if _, err := dst.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("定位远程文件 %s 续传偏移 %d 失败: %w", absRemote, offset, err)
		}
	}

	tracker := newTracker(localInfo.Size(), progress)
	tracker.copied.Store(offset)
	n, err := dst.ReadFrom(&progressReader{r: src, tracker: tracker})
	if err != nil {
		return offset + n, fmt.Errorf("上传 %s -> %s 失败: %w", localPath, absRemote, err)
	}
	if err := dst.Close(); err != nil {
		return offset + n, fmt.Errorf("关闭远程文件 %s 失败: %w", absRemote, err)
	}
	final := offset + n
	tracker.finish(final)
	return final, nil
}

// Download 下载远程单个文件到本地路径（使用 WriteTo 流式读取，不整文件读入内存）。
// 本地父目录不存在时自动创建；目标已存在时覆盖。
func (c *Client) Download(remotePath, localPath string, progress ProgressFunc) (int64, error) {
	return c.downloadSingle(remotePath, localPath, false, progress)
}

// DownloadResume 下载单个文件并支持断点续传：
// 若本地目标已存在且小于远程文件则从本地现有字节处续传；大小一致则跳过；否则从头覆盖。
func (c *Client) DownloadResume(remotePath, localPath string, progress ProgressFunc) (int64, error) {
	return c.downloadSingle(remotePath, localPath, true, progress)
}

func (c *Client) downloadSingle(remotePath, localPath string, resume bool, progress ProgressFunc) (int64, error) {
	absRemote, err := c.ResolveRemotePath(remotePath)
	if err != nil {
		return 0, err
	}
	remoteInfo, err := c.sc.Stat(absRemote)
	if err != nil {
		return 0, fmt.Errorf("读取远程文件 %s 失败: %w", absRemote, err)
	}
	if remoteInfo.IsDir() {
		return 0, fmt.Errorf("远程路径 %s 是目录，请使用递归传输", absRemote)
	}

	var offset int64
	openFlags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if resume {
		info, err := os.Stat(localPath)
		if err == nil {
			if info.IsDir() {
				return 0, fmt.Errorf("本地目标 %s 是目录，无法覆盖为文件", localPath)
			}
			if info.Mode().IsRegular() {
				switch {
				case info.Size() == remoteInfo.Size():
					if progress != nil {
						progress(remoteInfo.Size(), remoteInfo.Size())
					}
					return remoteInfo.Size(), nil
				case info.Size() > 0 && info.Size() < remoteInfo.Size():
					offset = info.Size()
					openFlags = os.O_WRONLY | os.O_CREATE
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, fmt.Errorf("检查本地目标 %s 失败: %w", localPath, err)
		}
	}

	src, err := c.sc.Open(absRemote)
	if err != nil {
		return 0, fmt.Errorf("打开远程文件 %s 失败: %w", absRemote, err)
	}
	defer func() { _ = src.Close() }()
	if offset > 0 {
		if _, err := src.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("定位远程文件 %s 续传偏移 %d 失败: %w", absRemote, offset, err)
		}
	}

	if dir := filepath.Dir(localPath); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, fmt.Errorf("创建本地目录 %s 失败: %w", dir, err)
		}
	}
	dst, err := os.OpenFile(localPath, openFlags, 0o644)
	if err != nil {
		return 0, fmt.Errorf("打开本地文件 %s 失败: %w", localPath, err)
	}
	defer func() { _ = dst.Close() }()
	if offset > 0 {
		if _, err := dst.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("定位本地文件 %s 续传偏移 %d 失败: %w", localPath, offset, err)
		}
	}

	tracker := newTracker(remoteInfo.Size(), progress)
	tracker.copied.Store(offset)
	n, err := src.WriteTo(&progressWriter{w: dst, tracker: tracker})
	if err != nil {
		return offset + n, fmt.Errorf("下载 %s -> %s 失败: %w", absRemote, localPath, err)
	}
	if err := dst.Close(); err != nil {
		return offset + n, fmt.Errorf("关闭本地文件 %s 失败: %w", localPath, err)
	}
	final := offset + n
	tracker.finish(final)
	return final, nil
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
