package sshx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Config 描述一次 SSH 连接所需的参数。
type Config struct {
	Host            string
	Port            int
	Username        string
	Password        string
	Identity        string
	Passphrase      func(prompt string) (string, error)
	HostKeyCallback ssh.HostKeyCallback
	Timeout         time.Duration
	KeepAlive       time.Duration
}

func (c Config) timeout() time.Duration {
	if c.Timeout <= 0 {
		return 15 * time.Second
	}
	return c.Timeout
}

func (c Config) keepAlive() time.Duration {
	if c.KeepAlive <= 0 {
		return 30 * time.Second
	}
	return c.KeepAlive
}

// BuildAuthMethods 按约定顺序组装认证方法：
// 密码（SSH password + keyboard-interactive）→ 私钥 → 本地 ssh-agent。
func BuildAuthMethods(cfg Config) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod

	if cfg.Password != "" {
		password := cfg.Password
		methods = append(methods, ssh.Password(password))
		methods = append(methods, ssh.KeyboardInteractive(
			func(_ string, _ string, questions []string, echos []bool) ([]string, error) {
				return keyboardInteractiveAnswers(password, questions, echos), nil
			},
		))
	}

	if cfg.Identity != "" {
		signer, err := loadIdentity(cfg.Identity, cfg.Passphrase)
		if err != nil {
			return nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}

	if method := agentAuthMethod(); method != nil {
		methods = append(methods, method)
	}

	if len(methods) == 0 {
		return nil, errors.New("没有可用的认证方式（未提供密码、私钥，也未检测到 ssh-agent）")
	}
	return methods, nil
}

func keyboardInteractiveAnswers(password string, questions []string, echos []bool) []string {
	answers := make([]string, len(questions))
	for i := range questions {
		if i < len(echos) && echos[i] {
			answers[i] = ""
			continue
		}
		answers[i] = password
	}
	return answers
}

func loadIdentity(path string, passphrase func(prompt string) (string, error)) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取私钥 %s 失败: %w", path, err)
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return signer, nil
	}
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if passphrase == nil {
			return nil, fmt.Errorf("私钥 %s 已加密，但未提供口令输入方式", path)
		}
		pass, err := passphrase("请输入私钥口令: ")
		if err != nil {
			return nil, fmt.Errorf("读取私钥口令失败: %w", err)
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(strings.TrimRight(pass, "\r\n")))
		if err != nil {
			return nil, fmt.Errorf("解析加密私钥 %s 失败: %w", path, err)
		}
		return signer, nil
	}
	return nil, fmt.Errorf("解析私钥 %s 失败: %w", path, err)
}

func agentAuthMethod() ssh.AuthMethod {
	conn, err := dialAgent()
	if err != nil {
		return nil
	}
	client := agent.NewClient(conn)
	signers, err := client.Signers()
	if err != nil || len(signers) == 0 {
		_ = conn.Close()
		return nil
	}
	return ssh.PublicKeys(signers...)
}

type readWriteCloser interface {
	io.Reader
	io.Writer
	io.Closer
}
