package sshx

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"

	"conch/internal/store"
)

// KnownHostStore 抽象 known_hosts 持久化，便于测试替换。
type KnownHostStore interface {
	GetKnownHost(addr, keyType string) (store.KnownHost, bool, error)
	SaveKnownHost(kh store.KnownHost) error
}

// ConfirmFunc 在遇到未知主机时请求用户确认是否信任。
type ConfirmFunc func(addr, keyType, fingerprint string) (bool, error)

// HostKeyMismatchError 表示已知主机的密钥发生变化，必须拒绝连接。
type HostKeyMismatchError struct {
	Addr           string
	OldFingerprint string
	NewKeyType     string
	NewPublicKey   []byte
	NewFingerprint string
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf(
		"主机密钥已变更：%s 原指纹 %s，当前指纹 %s；可能存在中间人攻击，已拒绝连接",
		e.Addr, e.OldFingerprint, e.NewFingerprint,
	)
}

// HostKeyCallback 返回 TOFU 主机密钥校验回调：
// 已知主机密钥一致则放行；不一致返回 HostKeyMismatchError；
// 未知主机（或该主机未记录过的密钥类型）经 confirm 确认后写入 known_hosts。
func HostKeyCallback(addr string, ks KnownHostStore, confirm ConfirmFunc) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint := ssh.FingerprintSHA256(key)
		keyType := key.Type()
		kh, found, err := ks.GetKnownHost(addr, keyType)
		if err != nil {
			return fmt.Errorf("读取 known_hosts 失败: %w", err)
		}
		if found {
			if bytes.Equal(kh.PublicKey, key.Marshal()) {
				return nil
			}
			oldFP := "未知"
			if oldKey, parseErr := ssh.ParsePublicKey(kh.PublicKey); parseErr == nil {
				oldFP = ssh.FingerprintSHA256(oldKey)
			}
			return &HostKeyMismatchError{
				Addr:           addr,
				OldFingerprint: oldFP,
				NewKeyType:     keyType,
				NewPublicKey:   append([]byte(nil), key.Marshal()...),
				NewFingerprint: fingerprint,
			}
		}

		ok, err := confirm(addr, keyType, fingerprint)
		if err != nil {
			return fmt.Errorf("确认主机密钥失败: %w", err)
		}
		if !ok {
			return fmt.Errorf("已拒绝信任 %s 的主机密钥 %s (%s)", addr, keyType, fingerprint)
		}
		if err := ks.SaveKnownHost(store.KnownHost{
			Addr:      addr,
			KeyType:   keyType,
			PublicKey: key.Marshal(),
		}); err != nil {
			return fmt.Errorf("保存 known_hosts 失败: %w", err)
		}
		return nil
	}
}

// ReadConfirm 在终端输出主机指纹并读取 y/N 确认。
func ReadConfirm(r io.Reader, w io.Writer, addr, keyType, fingerprint string) (bool, error) {
	fmt.Fprintf(w, "\n首次连接 %s\n  主机密钥类型: %s\n  指纹: %s\n确认信任该主机密钥? [y/N]: ", addr, keyType, fingerprint)
	return readYesNo(bufio.NewReader(r))
}

// ConfirmHostKeyReset 在主机密钥变更后请求用户两次确认是否更新本地指纹。
func ConfirmHostKeyReset(r io.Reader, w io.Writer, mismatch *HostKeyMismatchError) (bool, error) {
	fmt.Fprintf(w, "\n警告: %s 的主机密钥已发生变化\n  原指纹: %s\n  新指纹: %s（%s）\n可能存在中间人攻击，仅在确认是服务器重装/迁移等预期变更后更新。\n是否信任新的主机密钥并继续? [y/N]: ",
		mismatch.Addr, mismatch.OldFingerprint, mismatch.NewFingerprint, mismatch.NewKeyType)
	br := bufio.NewReader(r)
	ok, err := readYesNo(br)
	if err != nil || !ok {
		return false, err
	}
	fmt.Fprintf(w, "请再次确认：将把 %s 的主机密钥指纹更新为 %s。\n确认更新? [y/N]: ", mismatch.Addr, mismatch.NewFingerprint)
	return readYesNo(br)
}

func readYesNo(br *bufio.Reader) (bool, error) {
	line, err := br.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}
