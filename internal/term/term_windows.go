//go:build windows

package term

import (
	"context"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const (
	cpUTF8                   = 65001
	enableVirtualTerminalIn  = 0x0200
	enableVirtualTerminalOut = 0x0004
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procSetConsoleCP  = kernel32.NewProc("SetConsoleCP")
	procSetConsoleOut = kernel32.NewProc("SetConsoleOutputCP")
)

// Init 将控制台代码页设为 UTF-8，并启用 VT 输入/输出处理。
func Init() {
	_, _, _ = procSetConsoleCP.Call(cpUTF8)
	_, _, _ = procSetConsoleOut.Call(cpUTF8)

	var mode uint32
	out := windows.Handle(os.Stdout.Fd())
	if err := windows.GetConsoleMode(out, &mode); err == nil {
		_ = windows.SetConsoleMode(out, mode|enableVirtualTerminalOut)
	}

	var inMode uint32
	in := windows.Handle(os.Stdin.Fd())
	if err := windows.GetConsoleMode(in, &inMode); err == nil {
		_ = windows.SetConsoleMode(in, inMode|enableVirtualTerminalIn)
	}
}

// WatchResize 通过约 250ms 轮询检测终端尺寸变化；ctx 取消时返回。
func WatchResize(ctx context.Context, fd int, onResize func(width, height int)) {
	lastW, lastH, _ := GetSize(fd)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w, h, err := GetSize(fd)
			if err != nil || w <= 0 || h <= 0 {
				continue
			}
			if w != lastW || h != lastH {
				lastW, lastH = w, h
				onResize(w, h)
			}
		}
	}
}
