package crypto

import (
	"bytes"
	"errors"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	c, err := New(key)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, plaintext := range []string{"", "secret", "包含中文与符号 !@#$%^&*()"} {
		blob, err := c.Encrypt(plaintext)
		if err != nil {
			t.Fatalf("Encrypt(%q): %v", plaintext, err)
		}
		if bytes.Contains(blob, []byte(plaintext)) && plaintext != "" {
			t.Fatalf("密文中不应包含明文")
		}
		got, err := c.Decrypt(blob)
		if err != nil {
			t.Fatalf("Decrypt: %v", err)
		}
		if got != plaintext {
			t.Fatalf("Decrypt = %q, want %q", got, plaintext)
		}
	}
}

func TestEncryptUsesRandomNonce(t *testing.T) {
	key, _ := GenerateKey()
	c, _ := New(key)
	a, err := c.Encrypt("same")
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Encrypt("same")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Fatal("两次加密相同明文应产生不同密文（随机 nonce）")
	}
}

func TestDecryptDetectsTampering(t *testing.T) {
	key, _ := GenerateKey()
	c, _ := New(key)
	blob, err := c.Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}

	for i := range blob {
		tampered := append([]byte(nil), blob...)
		tampered[i] ^= 0xff
		if _, err := c.Decrypt(tampered); !errors.Is(err, ErrTampered) {
			t.Fatalf("篡改第 %d 字节后应返回 ErrTampered，实际: %v", i, err)
		}
	}
}

func TestDecryptWithWrongKey(t *testing.T) {
	key1, _ := GenerateKey()
	key2, _ := GenerateKey()
	c1, _ := New(key1)
	c2, _ := New(key2)

	blob, err := c1.Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Decrypt(blob); !errors.Is(err, ErrTampered) {
		t.Fatalf("错误密钥应返回 ErrTampered，实际: %v", err)
	}
}

func TestDecryptShortBlob(t *testing.T) {
	key, _ := GenerateKey()
	c, _ := New(key)
	for _, blob := range [][]byte{nil, {}, make([]byte, 10)} {
		if _, err := c.Decrypt(blob); !errors.Is(err, ErrTampered) {
			t.Fatalf("短密文应返回 ErrTampered，实际: %v", err)
		}
	}
}

func TestNewRejectsBadKeyLength(t *testing.T) {
	if _, err := New(make([]byte, 16)); err == nil {
		t.Fatal("非 32 字节密钥应报错")
	}
}
