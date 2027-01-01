package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// TransferEntry 描述递归传输中的一个相对条目（Rel 使用 / 分隔）。
type TransferEntry struct {
	Rel   string
	Size  int64
	IsDir bool
}

// PlanUpload 遍历本地目录，产出待上传的目录与文件条目（跳过符号链接与特殊文件）。
func (c *Client) PlanUpload(localRoot string) ([]TransferEntry, error) {
	info, err := os.Lstat(localRoot)
	if err != nil {
		return nil, fmt.Errorf("读取本地路径 %s 失败: %w", localRoot, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("本地路径 %s 是符号链接，不支持递归传输", localRoot)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("本地路径 %s 不是目录", localRoot)
	}

	var entries []TransferEntry
	err = filepath.WalkDir(localRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == localRoot {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil // 不跟随符号链接
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(localRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case info.IsDir():
			entries = append(entries, TransferEntry{Rel: rel, IsDir: true})
		case info.Mode().IsRegular():
			entries = append(entries, TransferEntry{Rel: rel, Size: info.Size()})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("遍历本地目录 %s 失败: %w", localRoot, err)
	}
	return entries, nil
}

// PlanDownload 通过 sc.Walk 遍历远程目录，产出待下载的目录与文件条目（跳过符号链接与特殊文件）。
func (c *Client) PlanDownload(remoteRoot string) ([]TransferEntry, error) {
	absRoot, err := c.ResolveRemotePath(remoteRoot)
	if err != nil {
		return nil, err
	}
	info, err := c.sc.Lstat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("读取远程目录 %s 失败: %w", absRoot, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("远程路径 %s 是符号链接，不支持递归传输", absRoot)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("远程路径 %s 不是目录", absRoot)
	}

	prefix := absRoot
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	var entries []TransferEntry
	walker := c.sc.Walk(absRoot)
	for walker.Step() {
		if err := walker.Err(); err != nil {
			return nil, fmt.Errorf("遍历远程目录 %s 失败: %w", walker.Path(), err)
		}
		p := walker.Path()
		if p == absRoot {
			continue
		}
		// 重新 Lstat 以避免服务端 readdir 跟随符号链接。
		info, err := c.sc.Lstat(p)
		if err != nil {
			return nil, fmt.Errorf("读取远程路径 %s 失败: %w", p, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			walker.SkipDir()
			continue
		}
		rel := strings.TrimPrefix(p, prefix)
		if rel == "" || strings.HasPrefix(rel, "../") || rel == ".." {
			return nil, fmt.Errorf("远程路径异常: %s", p)
		}
		switch {
		case info.IsDir():
			entries = append(entries, TransferEntry{Rel: rel, IsDir: true})
		case info.Mode().IsRegular():
			entries = append(entries, TransferEntry{Rel: rel, Size: info.Size()})
		}
	}
	return entries, nil
}

func (c *Client) statAbs(abs string) (os.FileInfo, bool, error) {
	info, err := c.sc.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("查询远程路径 %s 失败: %w", abs, err)
	}
	return info, true, nil
}

// UploadConflicts 返回递归上传时已存在的远程文件目标列表。
func (c *Client) UploadConflicts(localRoot, remoteRoot string) ([]string, error) {
	entries, err := c.PlanUpload(localRoot)
	if err != nil {
		return nil, err
	}
	absRoot, err := c.ResolveRemotePath(remoteRoot)
	if err != nil {
		return nil, err
	}
	if info, exists, err := c.statAbs(absRoot); err != nil {
		return nil, err
	} else if exists && !info.IsDir() {
		return nil, fmt.Errorf("远程目标 %s 已存在且不是目录", absRoot)
	}
	var conflicts []string
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		target := path.Join(absRoot, e.Rel)
		info, exists, err := c.statAbs(target)
		if err != nil {
			return nil, err
		}
		if exists {
			if info.IsDir() {
				return nil, fmt.Errorf("远程目标 %s 是目录，无法覆盖为文件", target)
			}
			conflicts = append(conflicts, target)
		}
	}
	return conflicts, nil
}

// DownloadConflicts 返回递归下载时已存在的本地文件目标列表。
func (c *Client) DownloadConflicts(remoteRoot, localRoot string) ([]string, error) {
	entries, err := c.PlanDownload(remoteRoot)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(localRoot); err == nil {
		if !info.IsDir() {
			return nil, fmt.Errorf("本地目标 %s 已存在且不是目录", localRoot)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("检查本地路径 %s 失败: %w", localRoot, err)
	}
	var conflicts []string
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		target := filepath.Join(localRoot, filepath.FromSlash(e.Rel))
		info, err := os.Stat(target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("检查本地路径 %s 失败: %w", target, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("本地目标 %s 是目录，无法覆盖为文件", target)
		}
		conflicts = append(conflicts, target)
	}
	return conflicts, nil
}

// UploadRecursive 将本地目录内容镜像上传到远程目录，保留目录结构与空目录，不跟随符号链接。
// progress 收到整棵目录树累计的 (done, total) 字节数。
func (c *Client) UploadRecursive(localRoot, remoteRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.uploadRecursive(context.Background(), localRoot, remoteRoot, false, progress)
}

// UploadRecursiveContext 与 UploadRecursive 相同，但支持通过 ctx 取消传输。
func (c *Client) UploadRecursiveContext(ctx context.Context, localRoot, remoteRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.uploadRecursive(ctx, localRoot, remoteRoot, false, progress)
}

// UploadRecursiveResume 递归上传并支持逐文件断点续传（远程同大小文件校验 SHA-256 一致才跳过，较小文件续传）。
func (c *Client) UploadRecursiveResume(localRoot, remoteRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.uploadRecursive(context.Background(), localRoot, remoteRoot, true, progress)
}

// UploadRecursiveResumeContext 与 UploadRecursiveResume 相同，但支持通过 ctx 取消传输。
func (c *Client) UploadRecursiveResumeContext(ctx context.Context, localRoot, remoteRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.uploadRecursive(ctx, localRoot, remoteRoot, true, progress)
}

func (c *Client) uploadRecursive(ctx context.Context, localRoot, remoteRoot string, resume bool, progress ProgressFunc) (files int, totalBytes int64, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	entries, err := c.PlanUpload(localRoot)
	if err != nil {
		return 0, 0, err
	}
	absRoot, err := c.ResolveRemotePath(remoteRoot)
	if err != nil {
		return 0, 0, err
	}
	if info, exists, err := c.statAbs(absRoot); err != nil {
		return 0, 0, err
	} else if exists && !info.IsDir() {
		return 0, 0, fmt.Errorf("远程目标 %s 已存在且不是目录", absRoot)
	}
	if err := c.sc.MkdirAll(absRoot); err != nil {
		return 0, 0, fmt.Errorf("创建远程目录 %s 失败: %w", absRoot, err)
	}

	var grandTotal int64
	for _, e := range entries {
		if !e.IsDir {
			grandTotal += e.Size
		}
	}
	tracker := newTracker(grandTotal, progress)

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return files, tracker.copied.Load(), err
		}
		target := path.Join(absRoot, e.Rel)
		if e.IsDir {
			if err := c.sc.MkdirAll(target); err != nil {
				return files, tracker.copied.Load(), fmt.Errorf("创建远程目录 %s 失败: %w", target, err)
			}
			continue
		}
		if parent := path.Dir(target); parent != "." && parent != "/" {
			if err := c.sc.MkdirAll(parent); err != nil {
				return files, tracker.copied.Load(), fmt.Errorf("创建远程目录 %s 失败: %w", parent, err)
			}
		}
		localPath := filepath.Join(localRoot, filepath.FromSlash(e.Rel))
		var offset int64
		openFlags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		if resume {
			info, exists, err := c.statAbs(target)
			if err != nil {
				return files, tracker.copied.Load(), err
			}
			if exists {
				if info.IsDir() {
					return files, tracker.copied.Load(), fmt.Errorf("远程目标 %s 是目录，无法覆盖为文件", target)
				}
				if info.Mode().IsRegular() {
					switch {
					case info.Size() == e.Size:
						if err := ctx.Err(); err != nil {
							return files, tracker.copied.Load(), err
						}
						equal, err := c.filesContentEqual(localPath, target)
						if err != nil {
							return files, tracker.copied.Load(), err
						}
						if equal {
							tracker.copied.Add(e.Size)
							files++
							continue
						}
						// 大小相同但内容不同：从头覆盖
					case info.Size() > 0 && info.Size() < e.Size:
						offset = info.Size()
						openFlags = os.O_WRONLY | os.O_CREATE
					}
				}
			}
		}

		src, err := os.Open(localPath)
		if err != nil {
			return files, tracker.copied.Load(), fmt.Errorf("打开本地文件 %s 失败: %w", localPath, err)
		}
		if offset > 0 {
			if _, err := src.Seek(offset, io.SeekStart); err != nil {
				_ = src.Close()
				return files, tracker.copied.Load(), fmt.Errorf("定位本地文件 %s 续传偏移失败: %w", localPath, err)
			}
		}
		dst, err := c.sc.OpenFile(target, openFlags)
		if err != nil {
			_ = src.Close()
			return files, tracker.copied.Load(), fmt.Errorf("打开远程文件 %s 失败: %w", target, err)
		}
		if offset > 0 {
			if _, err := dst.Seek(offset, io.SeekStart); err != nil {
				_ = src.Close()
				_ = dst.Close()
				return files, tracker.copied.Load(), fmt.Errorf("定位远程文件 %s 续传偏移失败: %w", target, err)
			}
		}
		tracker.copied.Add(offset)
		startCopied := tracker.copied.Load()
		remaining := e.Size - offset
		if remaining < 0 {
			remaining = 0
		}
		_, copyErr := dst.ReadFrom(&progressReader{ctx: ctx, r: src, tracker: tracker, remaining: remaining})
		if copyErr != nil {
			// 并发写失败可能留下空洞，截断回本次上传起点，保证续传偏移可靠。
			truncErr := dst.Truncate(offset)
			_ = dst.Close()
			_ = src.Close()
			tracker.copied.Store(startCopied)
			if truncErr != nil {
				return files, startCopied, fmt.Errorf("上传 %s -> %s 失败: %w（回滚远程文件失败: %v）", localPath, target, copyErr, truncErr)
			}
			return files, startCopied, fmt.Errorf("上传 %s -> %s 失败: %w", localPath, target, copyErr)
		}
		closeRemoteErr := dst.Close()
		_ = src.Close()
		if closeRemoteErr != nil {
			return files, tracker.copied.Load(), fmt.Errorf("关闭远程文件 %s 失败: %w", target, closeRemoteErr)
		}
		files++
	}

	done := tracker.copied.Load()
	tracker.finish(done)
	return files, done, nil
}

// DownloadRecursive 将远程目录内容镜像下载到本地目录，保留目录结构与空目录，不跟随符号链接。
// progress 收到整棵目录树累计的 (done, total) 字节数。
func (c *Client) DownloadRecursive(remoteRoot, localRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.downloadRecursive(context.Background(), remoteRoot, localRoot, false, progress)
}

// DownloadRecursiveContext 与 DownloadRecursive 相同，但支持通过 ctx 取消传输。
func (c *Client) DownloadRecursiveContext(ctx context.Context, remoteRoot, localRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.downloadRecursive(ctx, remoteRoot, localRoot, false, progress)
}

// DownloadRecursiveResume 递归下载并支持逐文件断点续传（本地同大小文件校验 SHA-256 一致才跳过，较小文件续传）。
func (c *Client) DownloadRecursiveResume(remoteRoot, localRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.downloadRecursive(context.Background(), remoteRoot, localRoot, true, progress)
}

// DownloadRecursiveResumeContext 与 DownloadRecursiveResume 相同，但支持通过 ctx 取消传输。
func (c *Client) DownloadRecursiveResumeContext(ctx context.Context, remoteRoot, localRoot string, progress ProgressFunc) (files int, totalBytes int64, err error) {
	return c.downloadRecursive(ctx, remoteRoot, localRoot, true, progress)
}

func (c *Client) downloadRecursive(ctx context.Context, remoteRoot, localRoot string, resume bool, progress ProgressFunc) (files int, totalBytes int64, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	entries, err := c.PlanDownload(remoteRoot)
	if err != nil {
		return 0, 0, err
	}
	absRemoteRoot, err := c.ResolveRemotePath(remoteRoot)
	if err != nil {
		return 0, 0, err
	}
	if info, err := os.Stat(localRoot); err == nil {
		if !info.IsDir() {
			return 0, 0, fmt.Errorf("本地目标 %s 已存在且不是目录", localRoot)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, 0, fmt.Errorf("检查本地路径 %s 失败: %w", localRoot, err)
	}
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		return 0, 0, fmt.Errorf("创建本地目录 %s 失败: %w", localRoot, err)
	}

	var grandTotal int64
	for _, e := range entries {
		if !e.IsDir {
			grandTotal += e.Size
		}
	}
	tracker := newTracker(grandTotal, progress)

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return files, tracker.copied.Load(), err
		}
		localPath := filepath.Join(localRoot, filepath.FromSlash(e.Rel))
		if e.IsDir {
			if err := os.MkdirAll(localPath, 0o755); err != nil {
				return files, tracker.copied.Load(), fmt.Errorf("创建本地目录 %s 失败: %w", localPath, err)
			}
			continue
		}
		if dir := filepath.Dir(localPath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return files, tracker.copied.Load(), fmt.Errorf("创建本地目录 %s 失败: %w", dir, err)
			}
		}
		remotePath := path.Join(absRemoteRoot, e.Rel)
		var offset int64
		openFlags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		if resume {
			info, err := os.Stat(localPath)
			if err == nil {
				if info.IsDir() {
					return files, tracker.copied.Load(), fmt.Errorf("本地目标 %s 是目录，无法覆盖为文件", localPath)
				}
				if info.Mode().IsRegular() {
					switch {
					case info.Size() == e.Size:
						if err := ctx.Err(); err != nil {
							return files, tracker.copied.Load(), err
						}
						equal, err := c.filesContentEqual(localPath, remotePath)
						if err != nil {
							return files, tracker.copied.Load(), err
						}
						if equal {
							tracker.copied.Add(e.Size)
							files++
							continue
						}
						// 大小相同但内容不同：从头覆盖
					case info.Size() > 0 && info.Size() < e.Size:
						offset = info.Size()
						openFlags = os.O_WRONLY | os.O_CREATE
					}
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return files, tracker.copied.Load(), fmt.Errorf("检查本地文件 %s 失败: %w", localPath, err)
			}
		}

		src, err := c.sc.Open(remotePath)
		if err != nil {
			return files, tracker.copied.Load(), fmt.Errorf("打开远程文件 %s 失败: %w", remotePath, err)
		}
		if offset > 0 {
			if _, err := src.Seek(offset, io.SeekStart); err != nil {
				_ = src.Close()
				return files, tracker.copied.Load(), fmt.Errorf("定位远程文件 %s 续传偏移失败: %w", remotePath, err)
			}
		}
		dst, err := os.OpenFile(localPath, openFlags, 0o644)
		if err != nil {
			_ = src.Close()
			return files, tracker.copied.Load(), fmt.Errorf("打开本地文件 %s 失败: %w", localPath, err)
		}
		if offset > 0 {
			if _, err := dst.Seek(offset, io.SeekStart); err != nil {
				_ = src.Close()
				_ = dst.Close()
				return files, tracker.copied.Load(), fmt.Errorf("定位本地文件 %s 续传偏移失败: %w", localPath, err)
			}
		}
		tracker.copied.Add(offset)
		_, copyErr := src.WriteTo(&progressWriter{ctx: ctx, w: dst, tracker: tracker})
		closeLocalErr := dst.Close()
		_ = src.Close()
		if copyErr != nil {
			return files, tracker.copied.Load(), fmt.Errorf("下载 %s -> %s 失败: %w", remotePath, localPath, copyErr)
		}
		if closeLocalErr != nil {
			return files, tracker.copied.Load(), fmt.Errorf("关闭本地文件 %s 失败: %w", localPath, closeLocalErr)
		}
		files++
	}

	done := tracker.copied.Load()
	tracker.finish(done)
	return files, done, nil
}
