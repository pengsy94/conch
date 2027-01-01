package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"conch/internal/store"
	"conch/internal/term"
	"conch/internal/update"
)

const (
	settingUpdateLastCheck      = "update_last_check"
	settingUpdateSkippedVersion = "update_skipped_version"
	autoUpdateInterval          = 24 * time.Hour
	autoCheckTimeout            = 2 * time.Second
	updateDownloadTimeout       = 10 * time.Minute
)

// maybeAutoUpdate 在进入 TUI 前按 24 小时间隔静默检查更新；发现新版本时询问是否升级。
// 返回 true 表示已完成升级（调用方应退出，让用户重新启动新版本）。
func maybeAutoUpdate(db *store.DB) bool {
	if os.Getenv("CONCH_NO_UPDATE_CHECK") == "1" {
		return false
	}
	// 非语义化版本（dev / 提交号构建）或带 -dirty 的本地开发构建跳过自动检查。
	if _, err := update.ParseVersion(Version); err != nil || strings.HasSuffix(Version, "-dirty") {
		return false
	}
	now := time.Now()
	if raw, ok, err := db.GetSetting(settingUpdateLastCheck); err == nil && ok {
		if ts, err := strconv.ParseInt(raw, 10, 64); err == nil && now.Sub(time.Unix(ts, 0)) < autoUpdateInterval {
			return false
		}
	}
	// 先记录本次尝试时间，网络失败/超时也不会在 24 小时内反复打扰。
	_ = db.SetSetting(settingUpdateLastCheck, strconv.FormatInt(now.Unix(), 10))

	svc := update.NewService()
	ctx, cancel := context.WithTimeout(context.Background(), autoCheckTimeout)
	rel, err := svc.LatestRelease(ctx)
	cancel()
	if err != nil {
		return false
	}
	newer, err := update.NeedsUpdate(rel.TagName, Version)
	if err != nil || !newer {
		return false
	}
	if skipped, ok, _ := db.GetSetting(settingUpdateSkippedVersion); ok && skipped == rel.TagName {
		return false
	}

	fmt.Printf("\n发现新版本 %s（当前 %s），是否在线升级？[y/N]: ", rel.TagName, Version)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans != "y" && ans != "yes" {
		if err := db.SetSetting(settingUpdateSkippedVersion, rel.TagName); err != nil {
			fmt.Fprintln(os.Stderr, "保存跳过版本失败:", err)
		} else {
			fmt.Printf("已跳过 %s，该版本不再自动提示；可随时运行 `conch update` 手动升级。\n", rel.TagName)
		}
		return false
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), updateDownloadTimeout)
	err = performUpdate(ctx2, svc, rel)
	cancel2()
	if err != nil {
		fmt.Fprintln(os.Stderr, "升级失败:", err)
		_ = waitEnter("按回车继续使用当前版本...")
		return false
	}
	return true
}

func runUpdate(args []string) error {
	yes := false
	for _, a := range args {
		switch a {
		case "-y", "--yes":
			yes = true
		default:
			return fmt.Errorf("未知选项 %q\n用法: conch update [-y]", a)
		}
	}

	svc := update.NewService()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	fmt.Println("正在检查最新版本...")
	rel, err := svc.LatestRelease(ctx)
	if errors.Is(err, update.ErrNoRelease) {
		fmt.Println("暂无可用的 Release 版本。")
		return nil
	}
	if err != nil {
		return err
	}
	newer, err := update.NeedsUpdate(rel.TagName, Version)
	if err != nil {
		return fmt.Errorf("解析版本失败: %w", err)
	}
	if !newer {
		fmt.Printf("当前已是最新版本：%s\n", Version)
		return nil
	}
	fmt.Printf("发现新版本 %s（当前 %s）\n", rel.TagName, Version)
	if !yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("非交互环境请使用 conch update -y")
		}
		fmt.Print("是否现在升级？[y/N]: ")
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil && len(line) == 0 {
			return errors.New("已取消升级")
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Println("已取消升级。")
			return nil
		}
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), updateDownloadTimeout)
	defer cancel2()
	if err := performUpdate(ctx2, svc, rel); err != nil {
		return err
	}
	return nil
}

func performUpdate(ctx context.Context, svc *update.Service, rel *update.Release) error {
	exe, err := update.CurrentExecutable()
	if err != nil {
		return err
	}
	fmt.Printf("正在下载并校验 %s ...\n", rel.TagName)
	var last time.Time
	err = svc.DownloadAndInstall(ctx, rel, exe, func(done, total int64) {
		now := time.Now()
		if !last.IsZero() && now.Sub(last) < 100*time.Millisecond && (total <= 0 || done < total) {
			return
		}
		last = now
		if total > 0 {
			pct := done * 100 / total
			if pct > 100 {
				pct = 100
			}
			fmt.Fprintf(os.Stderr, "\r下载进度: %3d%% (%d/%d 字节)", pct, done, total)
		} else {
			fmt.Fprintf(os.Stderr, "\r已下载: %d 字节", done)
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr)
		return err
	}
	fmt.Fprintln(os.Stderr)
	fmt.Printf("升级完成：%s -> %s\n请重新启动 conch 以使用新版本。\n", Version, rel.TagName)
	return nil
}
