//go:build !windows

package sshx

import (
	"errors"
	"net"
	"os"
)

func dialAgent() (readWriteCloser, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, errors.New("SSH_AUTH_SOCK 未设置")
	}
	return net.Dial("unix", sock)
}
