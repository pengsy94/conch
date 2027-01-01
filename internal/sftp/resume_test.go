package sftp

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProgressReaderSize(t *testing.T) {
	data := bytes.Repeat([]byte{1}, 100)
	pr := &progressReader{r: bytes.NewReader(data), tracker: newTracker(100, nil), remaining: 100}
	if pr.Size() != 100 {
		t.Fatalf("Size() = %d, want 100", pr.Size())
	}
	buf := make([]byte, 40)
	n, err := pr.Read(buf)
	if err != nil || n != 40 {
		t.Fatalf("Read: n=%d err=%v", n, err)
	}
	if pr.Size() != 60 {
		t.Fatalf("Read 后 Size() = %d, want 60", pr.Size())
	}
}

func TestUploadResumeSingle(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	local := filepath.Join(t.TempDir(), "big.bin")
	payload := make([]byte, 512*1024+77)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	// 远端预置前 128KB
	partLen := 128 * 1024
	remoteOnDisk := filepath.Join(root, "resume.bin")
	if err := os.WriteFile(remoteOnDisk, payload[:partLen], 0o600); err != nil {
		t.Fatal(err)
	}

	var firstDone, lastDone, lastTotal int64
	first := true
	n, err := c.UploadResume(local, "resume.bin", func(done, total int64) {
		if first {
			firstDone = done
			first = false
		}
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("UploadResume: %v", err)
	}
	if n != int64(len(payload)) || lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("续传结果不符: n=%d lastDone=%d lastTotal=%d", n, lastDone, lastTotal)
	}
	if firstDone < int64(partLen) {
		t.Fatalf("进度应从已传部分起算，首个回调 done=%d < %d", firstDone, partLen)
	}
	got, err := os.ReadFile(remoteOnDisk)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("续传后远端内容与本地不一致")
	}

	// 大小一致且内容一致时跳过复制并成功返回
	called := false
	n, err = c.UploadResume(local, "resume.bin", func(done, total int64) {
		called = true
		if done != int64(len(payload)) || total != int64(len(payload)) {
			t.Fatalf("跳过时应回调完整进度: %d/%d", done, total)
		}
	})
	if err != nil || n != int64(len(payload)) || !called {
		t.Fatalf("同大小同内容续传应跳过: n=%d err=%v called=%v", n, err, called)
	}

	// 大小一致但内容不同：SHA-256 校验失败后应从头覆盖
	corrupt := append([]byte(nil), payload...)
	corrupt[0] ^= 0xff
	if err := os.WriteFile(remoteOnDisk, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UploadResume(local, "resume.bin", nil); err != nil {
		t.Fatalf("同大小不同内容续传覆盖失败: %v", err)
	}
	got, _ = os.ReadFile(remoteOnDisk)
	if !bytes.Equal(got, payload) {
		t.Fatal("同大小不同内容应被覆盖修复")
	}
}

func TestDownloadResumeSingle(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	payload := make([]byte, 400*1024+33)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "remote.bin"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(t.TempDir(), "local.bin")
	partLen := 96 * 1024
	if err := os.WriteFile(local, payload[:partLen], 0o600); err != nil {
		t.Fatal(err)
	}

	var firstDone, lastDone, lastTotal int64
	first := true
	n, err := c.DownloadResume("remote.bin", local, func(done, total int64) {
		if first {
			firstDone = done
			first = false
		}
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("DownloadResume: %v", err)
	}
	if n != int64(len(payload)) || lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("续传结果不符: n=%d lastDone=%d lastTotal=%d", n, lastDone, lastTotal)
	}
	if firstDone < int64(partLen) {
		t.Fatalf("进度应从已有部分起算，首个回调 done=%d < %d", firstDone, partLen)
	}
	got, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("续传后本地内容与远端不一致")
	}

	// 大小一致但本地内容不同：SHA-256 校验失败后应从头覆盖
	corrupt := append([]byte(nil), payload...)
	corrupt[len(corrupt)-1] ^= 0xff
	if err := os.WriteFile(local, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DownloadResume("remote.bin", local, nil); err != nil {
		t.Fatalf("同大小不同内容下载覆盖失败: %v", err)
	}
	got, _ = os.ReadFile(local)
	if !bytes.Equal(got, payload) {
		t.Fatal("同大小不同内容下载应被覆盖修复")
	}

	// 目标比源大时应截断重传
	if err := os.WriteFile(local, bytes.Repeat([]byte{1}, len(payload)+100), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DownloadResume("remote.bin", local, nil); err != nil {
		t.Fatalf("目标更大时应重传: %v", err)
	}
	got, _ = os.ReadFile(local)
	if !bytes.Equal(got, payload) {
		t.Fatal("目标更大重传后内容不符")
	}
}

func TestRecursiveResume(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	localRoot := t.TempDir()
	full := bytes.Repeat([]byte{5}, 200*1024)
	if err := os.MkdirAll(filepath.Join(localRoot, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localRoot, "sub", "part.bin"), full, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localRoot, "complete.txt"), []byte("complete"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 远端：part.bin 只有前 50KB；complete.txt 大小一致但内容不同（SHA-256 校验后应覆盖）
	if err := os.MkdirAll(filepath.Join(root, "mirror", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mirror", "sub", "part.bin"), full[:50*1024], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mirror", "complete.txt"), []byte("DIFFRENT"), 0o600); err != nil {
		t.Fatal(err)
	}

	files, n, err := c.UploadRecursiveResume(localRoot, "mirror", nil)
	if err != nil {
		t.Fatalf("UploadRecursiveResume: %v", err)
	}
	if files != 2 || n != int64(len(full)+len("complete")) {
		t.Fatalf("递归续传统计不符: files=%d n=%d", files, n)
	}
	got, err := os.ReadFile(filepath.Join(root, "mirror", "sub", "part.bin"))
	if err != nil || !bytes.Equal(got, full) {
		t.Fatalf("递归续传 part.bin 内容不符: err=%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "mirror", "complete.txt")); string(b) != "complete" {
		t.Fatalf("同大小不同内容应被覆盖，实际 %q", b)
	}

	// 递归下载续传：本地只有部分文件
	dst := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dst, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "sub", "part.bin"), full[:10*1024], 0o600); err != nil {
		t.Fatal(err)
	}
	files, n, err = c.DownloadRecursiveResume("mirror", dst, nil)
	if err != nil {
		t.Fatalf("DownloadRecursiveResume: %v", err)
	}
	if files != 2 || n != int64(len(full)+len("complete")) {
		t.Fatalf("递归下载续传统计不符: files=%d n=%d", files, n)
	}
	got, err = os.ReadFile(filepath.Join(dst, "sub", "part.bin"))
	if err != nil || !bytes.Equal(got, full) {
		t.Fatalf("递归下载续传内容不符: err=%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "complete.txt")); string(b) != "complete" {
		t.Fatalf("递归下载 content 不符: %q", b)
	}
}

func TestUploadCancelTruncatesToStart(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	payload := make([]byte, 1024*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(local, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	// 全新上传中途取消：并发写可能已落盘部分分片，应截断回起点 0。
	ctx, cancel := context.WithCancel(context.Background())
	_, err := c.UploadContext(ctx, local, "cancel-fresh.bin", func(done, total int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消上传应返回 context.Canceled，实际 %v", err)
	}
	info, err := os.Stat(filepath.Join(root, "cancel-fresh.bin"))
	if err != nil {
		t.Fatalf("Stat 远程文件: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("取消后远程文件应截断为 0 字节，实际 %d", info.Size())
	}

	// 续传中途取消：应截断回本次起点（已有前缀长度），前缀内容保持不变。
	partLen := 128 * 1024
	remotePath := filepath.Join(root, "cancel-resume.bin")
	if err := os.WriteFile(remotePath, payload[:partLen], 0o600); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	_, err = c.UploadResumeContext(ctx2, local, "cancel-resume.bin", func(done, total int64) { cancel2() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消续传应返回 context.Canceled，实际 %v", err)
	}
	info, err = os.Stat(remotePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(partLen) {
		t.Fatalf("取消续传后远程文件应截断回 %d 字节，实际 %d", partLen, info.Size())
	}
	got, err := os.ReadFile(remotePath)
	if err != nil || !bytes.Equal(got, payload[:partLen]) {
		t.Fatalf("取消续传后远端前缀内容被破坏: err=%v", err)
	}
}

func TestUploadRecursiveCancelTruncatesToStart(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	localRoot := t.TempDir()
	payload := make([]byte, 1024*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localRoot, "big.bin"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	_, _, err := c.UploadRecursiveContext(ctx, localRoot, "rcancel", func(done, total int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("递归上传取消应返回 context.Canceled，实际 %v", err)
	}
	info, err := os.Stat(filepath.Join(root, "rcancel", "big.bin"))
	if err != nil {
		t.Fatalf("Stat 远程文件: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("递归上传取消后远程文件应截断为 0 字节，实际 %d", info.Size())
	}
}

func TestContextCancel(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	local := filepath.Join(t.TempDir(), "file.bin")
	payload := bytes.Repeat([]byte{3}, 64*1024)
	if err := os.WriteFile(local, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "remote.bin"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.UploadContext(ctx, local, "up.bin", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("UploadContext 应返回 context.Canceled，实际 %v", err)
	}
	if _, err := c.UploadResumeContext(ctx, local, "up.bin", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("UploadResumeContext 应返回 context.Canceled，实际 %v", err)
	}
	if _, err := c.DownloadContext(ctx, "remote.bin", filepath.Join(t.TempDir(), "d.bin"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadContext 应返回 context.Canceled，实际 %v", err)
	}
	if _, _, err := c.UploadRecursiveContext(ctx, t.TempDir(), "rdir", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("UploadRecursiveContext 应返回 context.Canceled，实际 %v", err)
	}
	if _, _, err := c.DownloadRecursiveContext(ctx, "rdir", t.TempDir(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadRecursiveContext 应返回 context.Canceled，实际 %v", err)
	}
}
