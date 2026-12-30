package cli

import (
	"bytes"
	"strings"
	"testing"

	"conch/internal/store"
)

func TestSplitAddArgs(t *testing.T) {
	cases := []struct {
		args     []string
		wantName string
		wantFlag []string
	}{
		{
			[]string{"demo", "--host", "1.2.3.4", "--user", "root"},
			"demo",
			[]string{"--host", "1.2.3.4", "--user", "root"},
		},
		{
			[]string{"--host", "1.2.3.4", "demo", "--password", "--group", "g"},
			"demo",
			[]string{"--host", "1.2.3.4", "--password", "--group", "g"},
		},
		{
			[]string{"demo", "--host=1.2.3.4", "--port=2222"},
			"demo",
			[]string{"--host=1.2.3.4", "--port=2222"},
		},
		{
			[]string{"--note", "含空格 备注", "demo"},
			"demo",
			[]string{"--note", "含空格 备注"},
		},
	}
	for _, c := range cases {
		name, flags := splitAddArgs(c.args)
		if name != c.wantName {
			t.Fatalf("args %v: name = %q, want %q", c.args, name, c.wantName)
		}
		if strings.Join(flags, "|") != strings.Join(c.wantFlag, "|") {
			t.Fatalf("args %v: flags = %v, want %v", c.args, flags, c.wantFlag)
		}
	}
}

func TestPrintServerTableMasksPassword(t *testing.T) {
	var buf bytes.Buffer
	printServerTable(&buf, []*store.Server{
		{Name: "a", Host: "h", Port: 22, Username: "u", Password: []byte("cipher"), GroupName: "g", Note: "n"},
		{Name: "b", Host: "h2", Port: 22, Username: "u"},
	})
	out := buf.String()
	if strings.Contains(out, "cipher") {
		t.Fatal("列表中不得出现密文或明文密码")
	}
	if !strings.Contains(out, "******") {
		t.Fatal("已设置密码的服务器应显示 ******")
	}
	if !strings.Contains(out, "(未分组)") {
		t.Fatal("未分组应显示占位")
	}
}
