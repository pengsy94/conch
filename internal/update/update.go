// Package update 负责检查 GitHub Release、下载安装包、SHA-256 校验并替换当前可执行文件。
package update

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	defaultAPIBaseURL = "https://api.github.com"
	defaultRepo       = "pengsy94/conch"
	checksumsAsset    = "SHA256SUMS"
)

// ErrNoRelease 表示仓库还没有发布任何 Release。
var ErrNoRelease = errors.New("暂无 Release 版本")

// Release 是 GitHub Release API 返回的最小子集。
type Release struct {
	TagName string  `json:"tag_name"`
	Name    string  `json:"name"`
	HTMLURL string  `json:"html_url"`
	Assets  []Asset `json:"assets"`
}

// Asset 是 Release 附件。
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Service 封装更新检查与下载逻辑，字段可在测试中替换。
type Service struct {
	APIBaseURL string
	Repo       string
	HTTPClient *http.Client
	GOOS       string
	GOARCH     string
}

// NewService 返回默认配置的 Service（GitHub 公共 API + 当前平台）。
func NewService() *Service {
	return &Service{
		APIBaseURL: defaultAPIBaseURL,
		Repo:       defaultRepo,
		HTTPClient: &http.Client{},
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
	}
}

func (s *Service) client() *http.Client {
	if s.HTTPClient != nil {
		return s.HTTPClient
	}
	return http.DefaultClient
}

// Version 是解析后的语义化版本。
type Version struct {
	Major int
	Minor int
	Patch int
	Pre   string
}

// ParseVersion 解析 vMAJOR.MINOR.PATCH[-pre][+build] 格式版本；非语义化版本返回错误。
func ParseVersion(s string) (Version, error) {
	orig := strings.TrimSpace(s)
	s = strings.TrimPrefix(orig, "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	pre := ""
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("无效版本号 %q", orig)
	}
	nums := make([]int, 3)
	for i, p := range parts {
		if p == "" {
			return Version{}, fmt.Errorf("无效版本号 %q", orig)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return Version{}, fmt.Errorf("无效版本号 %q", orig)
		}
		nums[i] = n
	}
	return Version{Major: nums[0], Minor: nums[1], Patch: nums[2], Pre: pre}, nil
}

// Compare 返回 -1/0/1；正式版高于同号预发布版。
func (v Version) Compare(o Version) int {
	cmpInt := func(a, b int) int {
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		default:
			return 0
		}
	}
	if c := cmpInt(v.Major, o.Major); c != 0 {
		return c
	}
	if c := cmpInt(v.Minor, o.Minor); c != 0 {
		return c
	}
	if c := cmpInt(v.Patch, o.Patch); c != 0 {
		return c
	}
	switch {
	case v.Pre == o.Pre:
		return 0
	case v.Pre == "":
		return 1
	case o.Pre == "":
		return -1
	case v.Pre < o.Pre:
		return -1
	default:
		return 1
	}
}

// NeedsUpdate 判断 latest 是否比 current 新；current 为非语义化版本（如 dev）时视为需要升级。
func NeedsUpdate(latest, current string) (bool, error) {
	lv, err := ParseVersion(latest)
	if err != nil {
		return false, err
	}
	cv, err := ParseVersion(current)
	if err != nil {
		return true, nil
	}
	return lv.Compare(cv) > 0, nil
}

// LatestRelease 请求最新 Release；尚无 Release 时返回 ErrNoRelease。
func (s *Service) LatestRelease(ctx context.Context) (*Release, error) {
	url := strings.TrimRight(s.APIBaseURL, "/") + "/repos/" + s.Repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "conch-updater")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub Release 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNoRelease
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API 返回 %s", resp.Status)
	}
	var rel Release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析 Release 响应失败: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("Release 响应缺少 tag_name")
	}
	return &rel, nil
}

// SelectAsset 按当前 GOOS/GOARCH 选择安装包（macOS 用 tar.gz，Windows 用 zip）。
func SelectAsset(rel *Release, goos, goarch string) (*Asset, error) {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	suffix := "_" + goos + "_" + goarch + ext
	for i := range rel.Assets {
		if strings.HasSuffix(rel.Assets[i].Name, suffix) {
			return &rel.Assets[i], nil
		}
	}
	return nil, fmt.Errorf("Release %s 中没有适用于 %s/%s 的安装包", rel.TagName, goos, goarch)
}

func findAsset(rel *Release, name string) *Asset {
	for i := range rel.Assets {
		if rel.Assets[i].Name == name {
			return &rel.Assets[i]
		}
	}
	return nil
}

// ParseChecksums 解析 `sha256sum` 格式的 SHA256SUMS 文本（支持文件名前的 * 二进制标记）。
func ParseChecksums(content string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != 64 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		out[name] = sum
	}
	return out
}

func (s *Service) fetchBytes(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("构造下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "conch-updater")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载附件失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载附件返回 %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取附件失败: %w", err)
	}
	return data, nil
}

// ProgressFunc 下载进度回调，total 未知时为 0。
type ProgressFunc func(downloaded, total int64)

func (s *Service) downloadAsset(ctx context.Context, asset *Asset, dst string, progress ProgressFunc) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", fmt.Errorf("构造下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "conch-updater")
	resp, err := s.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("下载安装包失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载安装包返回 %s", resp.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	hasher := sha256.New()
	total := resp.ContentLength
	if total <= 0 {
		total = asset.Size
	}
	buf := make([]byte, 32*1024)
	var downloaded int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				_ = f.Close()
				return "", fmt.Errorf("写入临时文件失败: %w", err)
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if progress != nil {
				progress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = f.Close()
			return "", fmt.Errorf("下载中断: %w", readErr)
		}
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("关闭临时文件失败: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// DownloadAndInstall 下载匹配平台的安装包、强制校验 SHA256SUMS 并替换 exePath。
// 任一步失败都不会修改旧二进制。
func (s *Service) DownloadAndInstall(ctx context.Context, rel *Release, exePath string, progress ProgressFunc) error {
	asset, err := SelectAsset(rel, s.GOOS, s.GOARCH)
	if err != nil {
		return err
	}
	checksumAsset := findAsset(rel, checksumsAsset)
	if checksumAsset == nil {
		return fmt.Errorf("Release %s 缺少 %s，无法校验安装包，已中止升级", rel.TagName, checksumsAsset)
	}
	checksumData, err := s.fetchBytes(ctx, checksumAsset.URL)
	if err != nil {
		return fmt.Errorf("下载 %s 失败: %w", checksumsAsset, err)
	}
	checksums := ParseChecksums(string(checksumData))
	want, ok := checksums[asset.Name]
	if !ok {
		return fmt.Errorf("%s 中没有 %s 的校验值，已中止升级", checksumsAsset, asset.Name)
	}

	ext := ".tar.gz"
	if s.GOOS == "windows" {
		ext = ".zip"
	}
	tmpArchive, err := os.CreateTemp("", "conch-update-*"+ext)
	if err != nil {
		return fmt.Errorf("创建临时安装包失败: %w", err)
	}
	archivePath := tmpArchive.Name()
	_ = tmpArchive.Close()
	defer func() { _ = os.Remove(archivePath) }()

	got, err := s.downloadAsset(ctx, asset, archivePath, progress)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("SHA-256 校验失败（期望 %s，实际 %s），已中止升级", want, got)
	}

	dir := filepath.Dir(exePath)
	tmpNew, err := os.CreateTemp(dir, ".conch-update-*")
	if err != nil {
		return fmt.Errorf("创建升级临时文件失败（可能目录无写权限）: %w", err)
	}
	newPath := tmpNew.Name()
	_ = tmpNew.Close()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(newPath)
		}
	}()

	if err := extractBinary(archivePath, s.GOOS, newPath); err != nil {
		return err
	}
	if err := os.Chmod(newPath, 0o755); err != nil {
		return fmt.Errorf("设置新二进制权限失败: %w", err)
	}
	if err := replaceExecutable(newPath, exePath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func extractBinary(archivePath, goos, outPath string) error {
	expected := "conch"
	if goos == "windows" {
		expected = "conch.exe"
	}
	if strings.HasSuffix(strings.ToLower(archivePath), ".zip") {
		return extractZip(archivePath, expected, outPath)
	}
	return extractTarGz(archivePath, expected, outPath)
}

func extractTarGz(archivePath, expected, outPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("打开安装包失败: %w", err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("解压安装包失败: %w", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取安装包失败: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if path.Base(strings.ReplaceAll(hdr.Name, "\\", "/")) != expected {
			continue
		}
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return fmt.Errorf("写入新二进制失败: %w", err)
		}
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		if copyErr != nil {
			return fmt.Errorf("解压二进制失败: %w", copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("关闭新二进制失败: %w", closeErr)
		}
		return nil
	}
	return fmt.Errorf("安装包中未找到 %s", expected)
}

func extractZip(archivePath, expected, outPath string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 zip 安装包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if path.Base(strings.ReplaceAll(f.Name, "\\", "/")) != expected {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("读取 zip 条目失败: %w", err)
		}
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			_ = rc.Close()
			return fmt.Errorf("写入新二进制失败: %w", err)
		}
		_, copyErr := io.Copy(out, rc)
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return fmt.Errorf("解压二进制失败: %w", copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("关闭新二进制失败: %w", closeErr)
		}
		return nil
	}
	return fmt.Errorf("zip 安装包中未找到 %s", expected)
}

// CurrentExecutable 返回当前可执行文件真实路径（解析符号链接）。
func CurrentExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("定位当前可执行文件失败: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}
