package sftp

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestUploadRecursiveTreeAndSymlinkSkip(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	localRoot := t.TempDir()
	mustWrite := func(p string, data []byte) {
		t.Helper()
		full := filepath.Join(localRoot, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("a.txt", []byte("hello a"))
	mustWrite("sub/b.bin", bytes.Repeat([]byte{7}, 300*1024))
	mustWrite("sub/deeper/c.txt", []byte("c"))
	if err := os.MkdirAll(filepath.Join(localRoot, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(localRoot, "sub", "deep", "empty2"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 符号链接：文件链接与目录链接都不应被上传/跟随
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(localRoot, "a.txt"), filepath.Join(localRoot, "link-a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(localRoot, "linkdir")); err != nil {
		t.Fatal(err)
	}

	entries, err := c.PlanUpload(localRoot)
	if err != nil {
		t.Fatalf("PlanUpload: %v", err)
	}
	wantTotal := int64(len("hello a") + 300*1024 + len("c"))
	var entryTotal int64
	for _, e := range entries {
		if !e.IsDir {
			entryTotal += e.Size
		}
		if e.Rel == "link-a" || e.Rel == "linkdir" || e.Rel == "linkdir/secret.txt" {
			t.Fatalf("符号链接不应进入计划: %+v", e)
		}
	}
	if entryTotal != wantTotal {
		t.Fatalf("计划字节数 = %d, want %d", entryTotal, wantTotal)
	}

	var lastDone, lastTotal int64
	files, n, err := c.UploadRecursive(localRoot, "mirror", func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("UploadRecursive: %v", err)
	}
	if files != 3 || n != wantTotal || lastDone != wantTotal || lastTotal != wantTotal {
		t.Fatalf("递归上传结果不符: files=%d n=%d done=%d total=%d", files, n, lastDone, lastTotal)
	}

	for _, p := range []string{"a.txt", "sub/b.bin", "sub/deeper/c.txt"} {
		got, err := os.ReadFile(filepath.Join(root, "mirror", filepath.FromSlash(p)))
		if err != nil {
			t.Fatalf("读取远端 %s: %v", p, err)
		}
		if !bytes.Equal(got, mustReadLocal(t, filepath.Join(localRoot, filepath.FromSlash(p)))) {
			t.Fatalf("远端 %s 内容不一致", p)
		}
	}
	for _, dir := range []string{"empty", "sub/deep/empty2"} {
		info, err := os.Stat(filepath.Join(root, "mirror", filepath.FromSlash(dir)))
		if err != nil || !info.IsDir() {
			t.Fatalf("空目录 %s 应被保留: info=%v err=%v", dir, info, err)
		}
	}
	for _, link := range []string{"link-a", "linkdir"} {
		if _, err := os.Lstat(filepath.Join(root, "mirror", link)); !os.IsNotExist(err) {
			t.Fatalf("符号链接 %s 不应出现在远端: err=%v", link, err)
		}
	}

	// 已存在的目标文件应被识别为冲突
	conflicts, err := c.UploadConflicts(localRoot, "mirror")
	if err != nil {
		t.Fatalf("UploadConflicts: %v", err)
	}
	if len(conflicts) != 3 {
		t.Fatalf("冲突数量 = %d, want 3: %v", len(conflicts), conflicts)
	}

	// 目标为已存在文件时报错
	if err := os.WriteFile(filepath.Join(root, "notadir"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.UploadRecursive(localRoot, "notadir", nil); err == nil {
		t.Fatal("远程目标为文件时应报错")
	}
}

func TestDownloadRecursiveTreeAndSymlinkSkip(t *testing.T) {
	root, addr := startTestSFTP(t)
	c := dialTestClient(t, addr)

	// 在远端准备目录树
	src := filepath.Join(root, "tree")
	mk := func(p string, data []byte) {
		t.Helper()
		full := filepath.Join(src, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("one.txt", []byte("one"))
	mk("d1/two.bin", bytes.Repeat([]byte{9}, 200*1024))
	mk("d1/d2/three.txt", []byte("three"))
	if err := os.MkdirAll(filepath.Join(src, "emptydir", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := c.sc.Symlink("one.txt", "tree/link.txt"); err != nil {
		t.Fatalf("创建远端符号链接: %v", err)
	}

	wantTotal := int64(len("one") + 200*1024 + len("three"))
	dst := filepath.Join(t.TempDir(), "下载镜像")
	files, n, err := c.DownloadRecursive("tree", dst, nil)
	if err != nil {
		t.Fatalf("DownloadRecursive: %v", err)
	}
	if files != 3 || n != wantTotal {
		t.Fatalf("递归下载结果不符: files=%d n=%d want=%d", files, n, wantTotal)
	}

	for _, p := range []string{"one.txt", "d1/two.bin", "d1/d2/three.txt"} {
		got, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(p)))
		if err != nil {
			t.Fatalf("读取本地 %s: %v", p, err)
		}
		if !bytes.Equal(got, mustReadLocal(t, filepath.Join(src, filepath.FromSlash(p)))) {
			t.Fatalf("本地 %s 内容不一致", p)
		}
	}
	for _, dir := range []string{"emptydir", "emptydir/nested"} {
		info, err := os.Stat(filepath.Join(dst, filepath.FromSlash(dir)))
		if err != nil || !info.IsDir() {
			t.Fatalf("空目录 %s 应被保留: info=%v err=%v", dir, info, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, "link.txt")); !os.IsNotExist(err) {
		t.Fatalf("远端符号链接不应下载: err=%v", err)
	}

	// 目标已有文件时报告冲突
	conflicts, err := c.DownloadConflicts("tree", dst)
	if err != nil {
		t.Fatalf("DownloadConflicts: %v", err)
	}
	if len(conflicts) != 3 {
		t.Fatalf("冲突数量 = %d, want 3: %v", len(conflicts), conflicts)
	}

	// 本地目标为已存在文件时报错
	fileDst := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(fileDst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.DownloadRecursive("tree", fileDst, nil); err == nil {
		t.Fatal("本地目标为文件时应报错")
	}
}

func mustReadLocal(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取 %s: %v", p, err)
	}
	return b
}
