package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestParseVersionAndCompare(t *testing.T) {
	v, err := ParseVersion("v0.2.0")
	if err != nil || v.Major != 0 || v.Minor != 2 || v.Patch != 0 || v.Pre != "" {
		t.Fatalf("ParseVersion(v0.2.0) = %+v, %v", v, err)
	}
	v, err = ParseVersion("v1.2.3-rc.1+build5")
	if err != nil || v.Pre != "rc.1" {
		t.Fatalf("ParseVersion prerelease = %+v, %v", v, err)
	}
	if _, err := ParseVersion("dev"); err == nil {
		t.Fatal("dev 不应解析为语义化版本")
	}
	if _, err := ParseVersion("73332a2-dirty"); err == nil {
		t.Fatal("提交号不应解析为语义化版本")
	}

	order := []string{"v0.1.0", "v0.1.1", "v0.2.0", "v1.0.0", "v1.0.1"}
	for i := 0; i < len(order)-1; i++ {
		a, _ := ParseVersion(order[i])
		b, _ := ParseVersion(order[i+1])
		if a.Compare(b) >= 0 || b.Compare(a) <= 0 {
			t.Fatalf("%s 应小于 %s", order[i], order[i+1])
		}
	}
	pre, _ := ParseVersion("v1.0.0-rc.1")
	rel, _ := ParseVersion("v1.0.0")
	if pre.Compare(rel) >= 0 || rel.Compare(pre) <= 0 {
		t.Fatal("正式版应高于同号预发布版")
	}

	if newer, err := NeedsUpdate("v0.2.0", "v0.1.0"); err != nil || !newer {
		t.Fatalf("NeedsUpdate(v0.2.0, v0.1.0) = %v, %v", newer, err)
	}
	if newer, err := NeedsUpdate("v0.1.0", "v0.1.0"); err != nil || newer {
		t.Fatalf("NeedsUpdate 同版本应为 false: %v, %v", newer, err)
	}
	if newer, err := NeedsUpdate("v0.2.0", "dev"); err != nil || !newer {
		t.Fatalf("dev 构建应视为可升级: %v, %v", newer, err)
	}
	if _, err := NeedsUpdate("not-a-version", "v0.1.0"); err == nil {
		t.Fatal("最新版本非法应报错")
	}
}

func TestParseChecksums(t *testing.T) {
	sum := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	content := sum + "  conch_v0.2.0_darwin_arm64.tar.gz\n" +
		"ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789 *conch_v0.2.0_windows_amd64.zip\n" +
		"garbage line\n"
	got := ParseChecksums(content)
	if got["conch_v0.2.0_darwin_arm64.tar.gz"] != sum {
		t.Fatalf("解析 darwin 校验值失败: %v", got)
	}
	if got["conch_v0.2.0_windows_amd64.zip"] != "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789" {
		t.Fatalf("解析 windows 校验值失败: %v", got)
	}
}

func TestSelectAsset(t *testing.T) {
	rel := &Release{TagName: "v0.2.0", Assets: []Asset{
		{Name: "conch_v0.2.0_darwin_arm64.tar.gz"},
		{Name: "conch_v0.2.0_darwin_amd64.tar.gz"},
		{Name: "conch_v0.2.0_windows_amd64.zip"},
	}}
	a, err := SelectAsset(rel, "darwin", "arm64")
	if err != nil || a.Name != "conch_v0.2.0_darwin_arm64.tar.gz" {
		t.Fatalf("SelectAsset darwin/arm64 = %+v, %v", a, err)
	}
	a, err = SelectAsset(rel, "windows", "amd64")
	if err != nil || a.Name != "conch_v0.2.0_windows_amd64.zip" {
		t.Fatalf("SelectAsset windows/amd64 = %+v, %v", a, err)
	}
	if _, err := SelectAsset(rel, "linux", "amd64"); err == nil {
		t.Fatal("不支持的平台应报错")
	}
}

func TestLatestRelease(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/pengsy94/conch/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("缺少 User-Agent")
		}
		_ = json.NewEncoder(w).Encode(Release{
			TagName: "v0.2.0",
			Assets:  []Asset{{Name: "conch_v0.2.0_darwin_arm64.tar.gz", URL: "http://example"}},
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	svc := &Service{APIBaseURL: ts.URL, Repo: "pengsy94/conch", HTTPClient: ts.Client()}
	rel, err := svc.LatestRelease(context.Background())
	if err != nil || rel.TagName != "v0.2.0" || len(rel.Assets) != 1 {
		t.Fatalf("LatestRelease = %+v, %v", rel, err)
	}
}

func TestLatestReleaseNotFound(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	svc := &Service{APIBaseURL: ts.URL, Repo: "pengsy94/conch", HTTPClient: ts.Client()}
	if _, err := svc.LatestRelease(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("404 应返回 ErrNoRelease，实际 %v", err)
	}
}

func makeTarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "conch_v0.2.0_darwin_arm64/" + name, Mode: 0o755, Size: int64(len(content))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func makeZip(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func newUpdateTestServer(t *testing.T, assetName string, assetData []byte, checksumData []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/"+assetName, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(assetData)
	})
	mux.HandleFunc("/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(checksumData)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestDownloadAndInstallTarGz(t *testing.T) {
	newBinary := []byte("#!/bin/sh\necho new\n")
	archive := makeTarGz(t, "conch", newBinary)
	assetName := "conch_v0.2.0_darwin_arm64.tar.gz"
	checksums := []byte(sha256Hex(archive) + "  " + assetName + "\n")
	ts := newUpdateTestServer(t, assetName, archive, checksums)

	exe := filepath.Join(t.TempDir(), "conch")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	rel := &Release{TagName: "v0.2.0", Assets: []Asset{
		{Name: assetName, URL: ts.URL + "/" + assetName},
		{Name: "SHA256SUMS", URL: ts.URL + "/SHA256SUMS"},
	}}
	svc := &Service{HTTPClient: ts.Client(), GOOS: "darwin", GOARCH: "arm64"}
	var lastDone, lastTotal int64
	err := svc.DownloadAndInstall(context.Background(), rel, exe, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("DownloadAndInstall: %v", err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(got, newBinary) {
		t.Fatalf("替换后二进制内容不符: %q err=%v", got, err)
	}
	if lastDone == 0 || lastTotal == 0 {
		t.Fatalf("进度回调未触发: done=%d total=%d", lastDone, lastTotal)
	}
}

func TestDownloadAndInstallZipForWindows(t *testing.T) {
	newBinary := []byte("MZ new exe")
	archive := makeZip(t, "conch_v0.2.0_windows_amd64/conch.exe", newBinary)
	assetName := "conch_v0.2.0_windows_amd64.zip"
	checksums := []byte(sha256Hex(archive) + "  " + assetName + "\n")
	ts := newUpdateTestServer(t, assetName, archive, checksums)

	exe := filepath.Join(t.TempDir(), "conch.exe")
	if err := os.WriteFile(exe, []byte("old exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	rel := &Release{TagName: "v0.2.0", Assets: []Asset{
		{Name: assetName, URL: ts.URL + "/" + assetName},
		{Name: "SHA256SUMS", URL: ts.URL + "/SHA256SUMS"},
	}}
	svc := &Service{HTTPClient: ts.Client(), GOOS: "windows", GOARCH: "amd64"}
	if err := svc.DownloadAndInstall(context.Background(), rel, exe, nil); err != nil {
		t.Fatalf("DownloadAndInstall zip: %v", err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(got, newBinary) {
		t.Fatalf("zip 替换后内容不符: %q err=%v", got, err)
	}
}

func TestDownloadAndInstallChecksumMismatchKeepsOld(t *testing.T) {
	archive := makeTarGz(t, "conch", []byte("new"))
	assetName := "conch_v0.2.0_darwin_arm64.tar.gz"
	badChecksums := []byte("0000000000000000000000000000000000000000000000000000000000000000  " + assetName + "\n")
	ts := newUpdateTestServer(t, assetName, archive, badChecksums)

	exe := filepath.Join(t.TempDir(), "conch")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	rel := &Release{TagName: "v0.2.0", Assets: []Asset{
		{Name: assetName, URL: ts.URL + "/" + assetName},
		{Name: "SHA256SUMS", URL: ts.URL + "/SHA256SUMS"},
	}}
	svc := &Service{HTTPClient: ts.Client(), GOOS: "darwin", GOARCH: "arm64"}
	if err := svc.DownloadAndInstall(context.Background(), rel, exe, nil); err == nil {
		t.Fatal("校验失败应返回错误")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old binary" {
		t.Fatalf("校验失败后旧二进制不应被修改: %q", got)
	}
}

func TestDownloadAndInstallMissingChecksums(t *testing.T) {
	archive := makeTarGz(t, "conch", []byte("new"))
	assetName := "conch_v0.2.0_darwin_arm64.tar.gz"
	ts := newUpdateTestServer(t, assetName, archive, nil)
	exe := filepath.Join(t.TempDir(), "conch")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	rel := &Release{TagName: "v0.2.0", Assets: []Asset{{Name: assetName, URL: ts.URL + "/" + assetName}}}
	svc := &Service{HTTPClient: ts.Client(), GOOS: "darwin", GOARCH: "arm64"}
	if err := svc.DownloadAndInstall(context.Background(), rel, exe, nil); err == nil {
		t.Fatal("缺少 SHA256SUMS 应报错")
	}
}
