//go:build !windows

package update

import (
	"fmt"
	"os"
)

// replaceExecutable 用新文件原子替换旧可执行文件（Unix 允许替换正在运行的二进制）。
func replaceExecutable(newPath, exePath string) error {
	if err := os.Rename(newPath, exePath); err != nil {
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}
	return nil
}

// CleanupOldExecutable 在 Unix 上无需清理。
func CleanupOldExecutable() {}
