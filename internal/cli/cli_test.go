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

func TestParseTransferArgs(t *testing.T) {
	name, sources, target, recursive, resume, yes, err := parseTransferArgs("put", []string{"srv", "local.txt", "/remote/a.txt", "-y"})
	if err != nil || name != "srv" || len(sources) != 1 || sources[0] != "local.txt" || target != "/remote/a.txt" || recursive || resume || !yes {
		t.Fatalf("put 解析不符: name=%s sources=%v target=%s r=%v c=%v y=%v err=%v", name, sources, target, recursive, resume, yes, err)
	}
	name, sources, target, recursive, resume, yes, err = parseTransferArgs("get", []string{"-r", "srv", "/remote/a.txt", "local.txt"})
	if err != nil || name != "srv" || len(sources) != 1 || sources[0] != "/remote/a.txt" || target != "local.txt" || !recursive || resume || yes {
		t.Fatalf("get 解析不符: name=%s sources=%v target=%s r=%v c=%v y=%v err=%v", name, sources, target, recursive, resume, yes, err)
	}
	name, sources, target, recursive, resume, yes, err = parseTransferArgs("put", []string{"srv", "local.txt", "/remote/a.txt", "-c"})
	if err != nil || !resume || recursive || yes {
		t.Fatalf("put -c 解析不符: r=%v c=%v y=%v err=%v", recursive, resume, yes, err)
	}
	name, sources, target, _, _, _, err = parseTransferArgs("put", []string{"srv", "a.txt", "b.txt", "/remote/dir"})
	if err != nil || name != "srv" || len(sources) != 2 || sources[0] != "a.txt" || sources[1] != "b.txt" || target != "/remote/dir" {
		t.Fatalf("多文件 put 解析不符: name=%s sources=%v target=%s err=%v", name, sources, target, err)
	}
	if _, _, _, _, _, _, err := parseTransferArgs("put", []string{"srv", "only-two"}); err == nil {
		t.Fatal("参数不足应报错")
	}
	if _, _, _, _, _, _, err := parseTransferArgs("get", []string{"srv", "a", "b", "-z"}); err == nil {
		t.Fatal("未知选项应报错")
	}
}

func TestRemoteBaseAndLocalBase(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b/file.txt": "file.txt",
		"dir/sub/":      "sub",
		"~/x":           "x",
	} {
		got, err := remoteBase(in)
		if err != nil || got != want {
			t.Fatalf("remoteBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := remoteBase("/"); err == nil {
		t.Fatal("根路径应无法推导文件名")
	}
}

func TestConfirmOverwrite(t *testing.T) {
	cases := []struct {
		input       string
		yes         bool
		interactive bool
		want        bool
		wantErr     bool
	}{
		{"", true, false, true, false},      // -y 直接放行
		{"y\n", false, true, true, false},   // 交互确认
		{"yes\n", false, true, true, false}, // yes
		{"n\n", false, true, false, false},
		{"\n", false, true, false, false},
		{"", false, false, false, true}, // 非交互未 -y 报错
	}
	for _, c := range cases {
		var out bytes.Buffer
		got, err := confirmOverwrite(strings.NewReader(c.input), &out, "目标", c.yes, c.interactive)
		if (err != nil) != c.wantErr {
			t.Fatalf("input=%q yes=%v interactive=%v: err=%v wantErr=%v", c.input, c.yes, c.interactive, err, c.wantErr)
		}
		if !c.wantErr && got != c.want {
			t.Fatalf("input=%q: got %v want %v", c.input, got, c.want)
		}
		if !c.yes && c.interactive && !strings.Contains(out.String(), "已存在") {
			t.Fatalf("交互提示应说明目标已存在: %q", out.String())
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
