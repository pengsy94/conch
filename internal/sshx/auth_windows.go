//go:build windows

package sshx

import (
	"fmt"
	"os"
)

const windowsAgentPipe = `\\.\pipe\openssh-ssh-agent`

func dialAgent() (readWriteCloser, error) {
	f, err := os.OpenFile(windowsAgentPipe, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("连接 Windows ssh-agent 失败: %w", err)
	}
	return f, nil
}
