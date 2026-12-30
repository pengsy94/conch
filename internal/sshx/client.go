package sshx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Client 包装 ssh.Client 并提供 keepalive 与收敛的 Close。
type Client struct {
	*ssh.Client
	cancel context.CancelFunc
	done   chan struct{}
}

// Dial 建立 TCP 连接并完成 SSH 握手与认证。
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	if cfg.Username == "" {
		return nil, errors.New("用户名为空")
	}
	if cfg.HostKeyCallback == nil {
		return nil, errors.New("未配置主机密钥校验回调，拒绝连接")
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	methods, err := BuildAuthMethods(cfg)
	if err != nil {
		return nil, err
	}
	timeout := cfg.timeout()

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return nil, fmt.Errorf("DNS 解析失败 %s: %w", cfg.Host, err)
		}
		return nil, fmt.Errorf("TCP 连接失败 %s: %w", addr, err)
	}

	sshCfg := &ssh.ClientConfig{
		User:            cfg.Username,
		Auth:            methods,
		HostKeyCallback: cfg.HostKeyCallback,
		Timeout:         timeout,
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	clientConn, chans, reqs, err := ssh.NewClientConn(conn, addr, sshCfg)
	if err != nil {
		_ = conn.Close()
		var mismatch *HostKeyMismatchError
		if errors.As(err, &mismatch) {
			return nil, mismatch
		}
		msg := err.Error()
		if strings.Contains(msg, "unable to authenticate") || strings.Contains(msg, "no supported methods remain") {
			return nil, fmt.Errorf("认证失败 %s@%s: %w", cfg.Username, addr, err)
		}
		return nil, fmt.Errorf("SSH 握手失败 %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Time{})

	return startKeepAlive(ssh.NewClient(clientConn, chans, reqs), cfg.keepAlive()), nil
}

func startKeepAlive(c *ssh.Client, interval time.Duration) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	out := &Client{Client: c, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(out.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); err != nil {
					_ = c.Close()
					return
				}
			}
		}
	}()
	return out
}

// Close 停止 keepalive 并关闭底层连接。
func (c *Client) Close() error {
	c.cancel()
	err := c.Client.Close()
	select {
	case <-c.done:
	case <-time.After(time.Second):
	}
	return err
}
