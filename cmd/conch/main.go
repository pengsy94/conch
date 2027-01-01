package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"conch/internal/cli"
	"conch/internal/term"
	"conch/internal/update"
)

func main() {
	term.Init()
	update.CleanupOldExecutable()
	defer func() {
		if r := recover(); r != nil {
			writePanicLog(r)
			fmt.Fprintf(os.Stderr, "程序发生内部错误，详情已写入日志: %v\n", r)
			os.Exit(1)
		}
	}()

	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func writePanicLog(r any) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	logDir := filepath.Join(configDir, "conch")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(logDir, "conch.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	slog.New(slog.NewTextHandler(f, nil)).Error("panic",
		"time", time.Now().Format(time.RFC3339),
		"value", fmt.Sprint(r),
		"stack", string(debug.Stack()),
	)
}
