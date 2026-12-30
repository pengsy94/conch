package sshx

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestKeyboardInteractiveAnswers(t *testing.T) {
	qs := []string{"Password:", "OTP:", "Empty echo:"}
	echos := []bool{false, false, true}
	got := keyboardInteractiveAnswers("secret", qs, echos)
	want := []string{"secret", "secret", ""}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 题 = %q, want %q", i, got[i], want[i])
		}
	}
	if got := keyboardInteractiveAnswers("secret", nil, nil); len(got) != 0 {
		t.Fatalf("无问题时返回空切片，实际 %v", got)
	}
}

func TestBuildAuthMethodsOrderingWithoutAgent(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")

	methods, err := BuildAuthMethods(Config{Password: "pw"})
	if err != nil {
		t.Fatalf("password only: %v", err)
	}
	// ssh.Password + ssh.KeyboardInteractive
	if len(methods) != 2 {
		t.Fatalf("密码认证应产生 2 个方法（password + keyboard-interactive），实际 %d", len(methods))
	}

	keyPath := writeTestIdentity(t, "")
	methods, err = BuildAuthMethods(Config{Password: "pw", Identity: keyPath})
	if err != nil {
		t.Fatalf("password+identity: %v", err)
	}
	if len(methods) != 3 {
		t.Fatalf("密码 + 私钥应产生 3 个方法，实际 %d", len(methods))
	}
}

func TestBuildAuthMethodsNoCredentials(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err := BuildAuthMethods(Config{}); err == nil {
		t.Fatal("无任何凭据且无 agent 时应报错")
	}
}

func TestBuildAuthMethodsInvalidIdentity(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err := BuildAuthMethods(Config{Identity: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("不存在的私钥应报错")
	}
}

func TestLoadIdentityEncrypted(t *testing.T) {
	keyPath := writeTestIdentity(t, "pass123")

	signer, err := loadIdentity(keyPath, func(string) (string, error) { return "pass123", nil })
	if err != nil {
		t.Fatalf("正确口令应解析成功: %v", err)
	}
	if signer == nil {
		t.Fatal("signer 不应为空")
	}

	if _, err := loadIdentity(keyPath, func(string) (string, error) { return "wrong", nil }); err == nil {
		t.Fatal("错误口令应报错")
	}

	if _, err := loadIdentity(keyPath, nil); err == nil {
		t.Fatal("无口令输入方式时应报错")
	}
}

func writeTestIdentity(t *testing.T, passphrase string) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatalf("MarshalPrivateKey: %v", err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}
