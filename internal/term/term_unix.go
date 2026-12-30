//go:build !windows

package term

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// Init 在 Unix 上无需额外初始化。
func Init() {}

// WatchResize 监听 SIGWINCH，在终端尺寸变化时回调 onResize；ctx 取消时返回。
func WatchResize(ctx context.Context, fd int, onResize func(width, height int)) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	defer signal.Stop(ch)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			if w, h, err := GetSize(fd); err == nil && w > 0 && h > 0 {
				onResize(w, h)
			}
		}
	}
}
