package sshx

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"conch/internal/store"
)

type fakeKnownHostStore struct {
	rows    map[string]store.KnownHost
	getErr  error
	saveErr error
	saves   int
}

func knownHostKey(addr, keyType string) string {
	return addr + "\x00" + keyType
}

func (f *fakeKnownHostStore) GetKnownHost(addr, keyType string) (store.KnownHost, bool, error) {
	if f.getErr != nil {
		return store.KnownHost{}, false, f.getErr
	}
	kh, ok := f.rows[knownHostKey(addr, keyType)]
	return kh, ok, nil
}

func (f *fakeKnownHostStore) SaveKnownHost(kh store.KnownHost) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saves++
	if f.rows == nil {
		f.rows = map[string]store.KnownHost{}
	}
	f.rows[knownHostKey(kh.Addr, kh.KeyType)] = kh
	return nil
}

func newTestPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("NewPublicKey: %v", err)
	}
	return sshPub
}

func newTestECDSAPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("NewPublicKey: %v", err)
	}
	return sshPub
}

const testAddr = "example.com:22"

func TestHostKeyUnknownAcceptedSaves(t *testing.T) {
	key := newTestPublicKey(t)
	ks := &fakeKnownHostStore{}
	var gotAddr, gotType, gotFP string
	cb := HostKeyCallback(testAddr, ks, func(addr, keyType, fp string) (bool, error) {
		gotAddr, gotType, gotFP = addr, keyType, fp
		return true, nil
	})

	if err := cb(testAddr, nil, key); err != nil {
		t.Fatalf("callback: %v", err)
	}
	if gotAddr != testAddr || gotType != key.Type() || gotFP != ssh.FingerprintSHA256(key) {
		t.Fatalf("确认参数不符: %s %s %s", gotAddr, gotType, gotFP)
	}
	saved, ok := ks.rows[knownHostKey(testAddr, key.Type())]
	if !ok || ks.saves != 1 {
		t.Fatalf("应写入 known_hosts: ok=%v saves=%d", ok, ks.saves)
	}
	if saved.KeyType != key.Type() || !bytes.Equal(saved.PublicKey, key.Marshal()) {
		t.Fatal("保存的公钥内容不符")
	}
}

func TestHostKeyUnknownRejected(t *testing.T) {
	key := newTestPublicKey(t)
	ks := &fakeKnownHostStore{}
	cb := HostKeyCallback(testAddr, ks, func(string, string, string) (bool, error) {
		return false, nil
	})
	err := cb(testAddr, nil, key)
	if err == nil || !strings.Contains(err.Error(), "已拒绝") {
		t.Fatalf("应拒绝未知主机，实际: %v", err)
	}
	if ks.saves != 0 {
		t.Fatal("拒绝时不应写入 known_hosts")
	}
}

func TestHostKeyMatchAcceptsWithoutConfirm(t *testing.T) {
	key := newTestPublicKey(t)
	ks := &fakeKnownHostStore{
		rows: map[string]store.KnownHost{
			knownHostKey(testAddr, key.Type()): {Addr: testAddr, KeyType: key.Type(), PublicKey: key.Marshal()},
		},
	}
	cb := HostKeyCallback(testAddr, ks, func(string, string, string) (bool, error) {
		t.Fatal("已知主机不应调用确认")
		return false, nil
	})
	if err := cb(testAddr, nil, key); err != nil {
		t.Fatalf("callback: %v", err)
	}
}

func TestHostKeyMismatchRejected(t *testing.T) {
	oldKey := newTestPublicKey(t)
	newKey := newTestPublicKey(t)
	ks := &fakeKnownHostStore{
		rows: map[string]store.KnownHost{
			knownHostKey(testAddr, oldKey.Type()): {Addr: testAddr, KeyType: oldKey.Type(), PublicKey: oldKey.Marshal()},
		},
	}
	cb := HostKeyCallback(testAddr, ks, func(string, string, string) (bool, error) {
		t.Fatal("密钥变更不应调用确认")
		return false, nil
	})
	err := cb(testAddr, nil, newKey)
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("应返回 HostKeyMismatchError，实际: %v", err)
	}
	if mismatch.OldFingerprint != ssh.FingerprintSHA256(oldKey) || mismatch.NewFingerprint != ssh.FingerprintSHA256(newKey) {
		t.Fatalf("指纹不符: %+v", mismatch)
	}
	if mismatch.NewKeyType != newKey.Type() || !bytes.Equal(mismatch.NewPublicKey, newKey.Marshal()) {
		t.Fatalf("应携带新公钥用于重置: %+v", mismatch)
	}
	if !strings.Contains(err.Error(), "中间人") {
		t.Fatalf("错误信息应明确告警: %v", err)
	}
	if ks.saves != 0 {
		t.Fatal("密钥变更时不应覆盖 known_hosts")
	}
}

func TestHostKeyOtherKeyTypeTreatedAsUnknown(t *testing.T) {
	edKey := newTestPublicKey(t)
	ecKey := newTestECDSAPublicKey(t)
	if edKey.Type() == ecKey.Type() {
		t.Fatal("测试应使用不同密钥类型")
	}
	ks := &fakeKnownHostStore{
		rows: map[string]store.KnownHost{
			knownHostKey(testAddr, edKey.Type()): {Addr: testAddr, KeyType: edKey.Type(), PublicKey: edKey.Marshal()},
		},
	}
	confirmed := false
	cb := HostKeyCallback(testAddr, ks, func(_, keyType, _ string) (bool, error) {
		confirmed = true
		if keyType != ecKey.Type() {
			t.Fatalf("确认类型不符: %s", keyType)
		}
		return true, nil
	})
	if err := cb(testAddr, nil, ecKey); err != nil {
		t.Fatalf("新密钥类型应走未知主机确认: %v", err)
	}
	if !confirmed {
		t.Fatal("应调用确认回调")
	}
	if _, ok := ks.rows[knownHostKey(testAddr, edKey.Type())]; !ok {
		t.Fatal("原有类型的记录不应被覆盖")
	}
	if _, ok := ks.rows[knownHostKey(testAddr, ecKey.Type())]; !ok {
		t.Fatal("新类型应写入 known_hosts")
	}
}

func TestHostKeyStoreErrors(t *testing.T) {
	key := newTestPublicKey(t)
	getFail := &fakeKnownHostStore{getErr: errors.New("disk boom")}
	cb := HostKeyCallback(testAddr, getFail, func(string, string, string) (bool, error) { return true, nil })
	if err := cb(testAddr, nil, key); err == nil || !strings.Contains(err.Error(), "disk boom") {
		t.Fatalf("读取失败应报错: %v", err)
	}

	saveFail := &fakeKnownHostStore{saveErr: errors.New("write boom")}
	cb = HostKeyCallback(testAddr, saveFail, func(string, string, string) (bool, error) { return true, nil })
	if err := cb(testAddr, nil, key); err == nil || !strings.Contains(err.Error(), "write boom") {
		t.Fatalf("保存失败应报错: %v", err)
	}
}

func TestReadConfirm(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"y\n", true},
		{"Y\n", true},
		{"yes\n", true},
		{"n\n", false},
		{"\n", false},
		{"whatever\n", false},
		{"y", true},
	}
	for _, c := range cases {
		var out strings.Builder
		got, err := ReadConfirm(strings.NewReader(c.input), &out, testAddr, "ssh-ed25519", "SHA256:abc")
		if err != nil {
			t.Fatalf("input %q: %v", c.input, err)
		}
		if got != c.want {
			t.Fatalf("input %q: got %v want %v", c.input, got, c.want)
		}
		if !strings.Contains(out.String(), "SHA256:abc") {
			t.Fatalf("提示应包含指纹: %q", out.String())
		}
	}
	if _, err := ReadConfirm(strings.NewReader(""), &strings.Builder{}, testAddr, "t", "f"); err == nil {
		t.Fatal("空输入 EOF 应报错")
	}
}

func TestConfirmHostKeyReset(t *testing.T) {
	mismatch := &HostKeyMismatchError{
		Addr:           testAddr,
		OldFingerprint: "SHA256:old",
		NewKeyType:     "ssh-ed25519",
		NewPublicKey:   []byte("new-pub"),
		NewFingerprint: "SHA256:new",
	}
	cases := []struct {
		input string
		want  bool
	}{
		{"y\ny\n", true},
		{"yes\nyes\n", true},
		{"y\nn\n", false},
		{"y\n\n", false},
		{"n\ny\n", false},
	}
	for _, c := range cases {
		var out strings.Builder
		got, err := ConfirmHostKeyReset(strings.NewReader(c.input), &out, mismatch)
		if err != nil {
			t.Fatalf("input %q: %v", c.input, err)
		}
		if got != c.want {
			t.Fatalf("input %q: got %v want %v", c.input, got, c.want)
		}
		if !strings.Contains(out.String(), "SHA256:old") || !strings.Contains(out.String(), "SHA256:new") {
			t.Fatalf("提示应包含新旧指纹: %q", out.String())
		}
	}
	if _, err := ConfirmHostKeyReset(strings.NewReader(""), &strings.Builder{}, mismatch); err == nil {
		t.Fatal("第一次确认 EOF 应报错")
	}
	if _, err := ConfirmHostKeyReset(strings.NewReader("y\n"), &strings.Builder{}, mismatch); err == nil {
		t.Fatal("第二次确认 EOF 应报错")
	}
}
