package sshx

import (
	"bytes"
	"crypto/ed25519"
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

func (f *fakeKnownHostStore) GetKnownHost(addr string) (store.KnownHost, bool, error) {
	if f.getErr != nil {
		return store.KnownHost{}, false, f.getErr
	}
	kh, ok := f.rows[addr]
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
	f.rows[kh.Addr] = kh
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
	saved, ok := ks.rows[testAddr]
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
			testAddr: {Addr: testAddr, KeyType: key.Type(), PublicKey: key.Marshal()},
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
			testAddr: {Addr: testAddr, KeyType: oldKey.Type(), PublicKey: oldKey.Marshal()},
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
	if !strings.Contains(err.Error(), "中间人") {
		t.Fatalf("错误信息应明确告警: %v", err)
	}
	if ks.saves != 0 {
		t.Fatal("密钥变更时不应覆盖 known_hosts")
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
