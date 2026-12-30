package sshx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/crypto/ssh"

	"conch/internal/term"
)

func terminalSize(stdin, stdout *os.File) (width, height int) {
	if w, h, err := term.GetSize(int(stdout.Fd())); err == nil && w > 0 && h > 0 {
		return w, h
	}
	if w, h, err := term.GetSize(int(stdin.Fd())); err == nil && w > 0 && h > 0 {
		return w, h
	}
	return 80, 24
}

// RunShell 申请远程 PTY 并在本地 raw 模式下透传 stdin/stdout，直到远程 shell 退出。
// 无论正常退出还是出错，本地终端模式都会被恢复。
func RunShell(client *ssh.Client, stdin, stdout *os.File, stderr io.Writer) error {
	if !term.IsTerminal(int(stdin.Fd())) {
		return fmt.Errorf("标准输入不是终端，无法进入交互式 shell")
	}

	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	defer func() { _ = session.Close() }()

	width, height := terminalSize(stdin, stdout)
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", height, width, modes); err != nil {
		return fmt.Errorf("申请远程 PTY 失败: %w", err)
	}

	fd := int(stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("切换终端 raw 模式失败: %w", err)
	}
	defer func() { _ = term.Restore(fd, state) }()

	session.Stdin = stdin
	session.Stdout = stdout
	session.Stderr = stderr

	if err := session.Shell(); err != nil {
		return fmt.Errorf("启动远程 shell 失败: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go term.WatchResize(ctx, int(stdout.Fd()), func(w, h int) {
		if w > 0 && h > 0 {
			_ = session.WindowChange(h, w)
		}
	})

	if err := session.Wait(); err != nil {
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("远程会话退出（状态码 %d）", exitErr.ExitStatus())
		}
		return fmt.Errorf("远程会话异常结束: %w", err)
	}
	return nil
}
