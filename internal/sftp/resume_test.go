package sftp

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
)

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

	// 大小一致时跳过复制并成功返回
	called := false
	n, err = c.UploadResume(local, "resume.bin", func(done, total int64) {
		called = true
		if done != int64(len(payload)) || total != int64(len(payload)) {
			t.Fatalf("跳过时应回调完整进度: %d/%d", done, total)
		}
	})
	if err != nil || n != int64(len(payload)) || !called {
		t.Fatalf("同大小续传应跳过: n=%d err=%v called=%v", n, err, called)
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

	// 远端：part.bin 只有前 50KB；complete.txt 大小一致但内容故意不同（应跳过）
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
	// 同大小文件应跳过，保留远端原内容
	if b, _ := os.ReadFile(filepath.Join(root, "mirror", "complete.txt")); string(b) != "DIFFRENT" {
		t.Fatalf("同大小文件应跳过，实际 %q", b)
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
	if b, _ := os.ReadFile(filepath.Join(dst, "complete.txt")); string(b) != "DIFFRENT" {
		t.Fatalf("递归下载 content 不符: %q", b)
	}
}
