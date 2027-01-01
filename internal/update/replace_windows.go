//go:build windows

package update

import (
	"fmt"
	"os"
)

// replaceExecutable 在 Windows 上先把正在运行的 exe 改名为 .old，再把新文件改名到位；
// .old 文件在下次启动时清理。
func replaceExecutable(newPath, exePath string) error {
	oldPath := exePath + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		return fmt.Errorf("重命名旧可执行文件失败: %w", err)
	}
	if err := os.Rename(newPath, exePath); err != nil {
		// 尝试回滚旧文件
		_ = os.Rename(oldPath, exePath)
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}
	return nil
}

// CleanupOldExecutable 清理上次升级遗留的 .old 文件。
func CleanupOldExecutable() {
	exe, err := CurrentExecutable()
	if err != nil {
		return
	}
	_ = os.Remove(exe + ".old")
}
