package sshconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGroupFromAlias(t *testing.T) {
	cases := map[string]string{
		"prod-web": "prod",
		"dev.db":   "dev",
		"test_api": "test",
		"web01":    "",
		"-leading": "",
		".dot":     "",
		"a.b-c_d":  "a",
	}
	for in, want := range cases {
		if got := GroupFromAlias(in); got != want {
			t.Fatalf("GroupFromAlias(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSSHConfig(t *testing.T) {
	home, _ := os.UserHomeDir()
	content := `
# 全局默认
User defaultuser
Port 2200
IdentityFile "~/.ssh/id_default"

Host prod-web
    HostName 10.0.0.1
    IdentityFile ~/.ssh/prod_key

Host dev.db dev-db
    HostName=dev.example.com
    User=devuser
    Port=2222

Host *
    User wildcard

Host lone
    Port 22

Match host foo
    User matched

Host "quoted-alias"
    HostName h1

Host=eq-alias
    HostName=h2

Host tab-alias	# 行内注释
    HostName 3.3.3.3
    User tabuser # 注释

Host hash-alias
    HostName 4.4.4.4
    IdentityFile "/home/u/my #key"
`
	entries, err := Parse(strings.NewReader(content))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(entries) != 8 {
		t.Fatalf("entries = %d, want 8: %+v", len(entries), entries)
	}
	byAlias := map[string]Entry{}
	for _, e := range entries {
		byAlias[e.Alias] = e
	}
	pw := byAlias["prod-web"]
	if pw.HostName != "10.0.0.1" || pw.User != "defaultuser" || pw.Port != 2200 || pw.Group != "prod" ||
		pw.IdentityFile != filepath.Join(home, ".ssh", "prod_key") {
		t.Fatalf("prod-web 解析不符: %+v", pw)
	}
	dd := byAlias["dev-db"]
	if dd.HostName != "dev.example.com" || dd.User != "devuser" || dd.Port != 2222 || dd.Group != "dev" ||
		dd.IdentityFile != filepath.Join(home, ".ssh", "id_default") {
		t.Fatalf("dev-db 解析不符: %+v", dd)
	}
	lone := byAlias["lone"]
	if lone.HostName != "lone" || lone.Port != 22 || lone.User != "defaultuser" || lone.Group != "" {
		t.Fatalf("lone 解析不符: %+v", lone)
	}
	if _, ok := byAlias["*"]; ok {
		t.Fatal("通配符 Host 不应导入")
	}
	if _, ok := byAlias["foo"]; ok {
		t.Fatal("Match 块不应导入")
	}
	qa := byAlias["quoted-alias"]
	if qa.HostName != "h1" {
		t.Fatalf("引号 Host 解析不符: %+v", qa)
	}
	eq := byAlias["eq-alias"]
	if eq.HostName != "h2" {
		t.Fatalf("等号语法解析不符: %+v", eq)
	}
	tab := byAlias["tab-alias"]
	if tab.HostName != "3.3.3.3" || tab.User != "tabuser" {
		t.Fatalf("制表符行内注释解析不符: %+v", tab)
	}
	if _, ok := byAlias["#"]; ok {
		t.Fatal("行内注释不应作为 Host 别名")
	}
	hash := byAlias["hash-alias"]
	if hash.IdentityFile != "/home/u/my #key" {
		t.Fatalf("引号内 # 不应被截断: %+v", hash)
	}
}

func TestParseInvalidPort(t *testing.T) {
	_, err := Parse(strings.NewReader("Host a\nPort abc\n"))
	if err == nil {
		t.Fatal("非法端口应报错")
	}
}

func TestParseFile(t *testing.T) {
	p := t.TempDir() + "/config"
	if err := os.WriteFile(p, []byte("Host a-b\nHostName 1.1.1.1\nUser u\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := ParseFile(p)
	if err != nil || len(entries) != 1 || entries[0].Alias != "a-b" || entries[0].Group != "a" {
		t.Fatalf("ParseFile: %+v err=%v", entries, err)
	}
}
