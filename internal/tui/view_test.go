package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"conch/internal/store"
)

func TestTruncateDisplayKeepsUTF8Valid(t *testing.T) {
	samples := []string{"中文测试服务器名称", "hello world", "😀🎉 emoji 混合中文", "a中文b"}
	for _, s := range samples {
		for width := 1; width <= 12; width++ {
			got := truncateDisplay(s, width)
			if !utf8.ValidString(got) {
				t.Fatalf("truncateDisplay(%q,%d)=%q 不是合法 UTF-8", s, width, got)
			}
			if w := runewidth.StringWidth(got); w > width {
				t.Fatalf("truncateDisplay(%q,%d)=%q 显示宽度 %d 超限", s, width, got, w)
			}
		}
	}
	if got := truncateDisplay("中文", 2); got != "…" {
		t.Fatalf("宽度 2 只能放一个字符+省略号: %q", got)
	}
	if got := truncateDisplay("中文", 4); got != "中文" {
		t.Fatalf("未超宽不应截断: %q", got)
	}
}

func TestViewNarrowHidesNoteAndMasksPassword(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "conch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.CreateServer(&store.Server{
		Name: "web", GroupName: "prod", Host: "10.0.0.1", Port: 22, Username: "root",
		Password: []byte("SUPER-SECRET-CIPHER"), Note: "NOTE-TEXT",
	}); err != nil {
		t.Fatal(err)
	}
	app, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	app.collapsed["prod"] = false
	app.rebuild()

	app.width, app.height = 120, 24
	wide := app.View().Content
	if !strings.Contains(wide, "备注") || !strings.Contains(wide, "NOTE-TEXT") {
		t.Fatalf("宽屏应显示备注列:\n%s", wide)
	}
	if !strings.Contains(wide, "******") {
		t.Fatalf("应显示密码掩码:\n%s", wide)
	}
	if strings.Contains(wide, "SUPER-SECRET-CIPHER") {
		t.Fatal("视图不得泄露密码密文/明文")
	}

	app.width, app.height = 50, 24
	narrow := app.View().Content
	if strings.Contains(narrow, "备注") || strings.Contains(narrow, "NOTE-TEXT") {
		t.Fatalf("窄屏应隐藏备注列:\n%s", narrow)
	}
	if !strings.Contains(narrow, "******") {
		t.Fatalf("窄屏仍应显示密码掩码:\n%s", narrow)
	}
	for _, line := range strings.Split(narrow, "\n") {
		if w := ansi.StringWidth(line); w > 50 {
			t.Fatalf("行宽 %d 超过终端宽度 50: %q", w, line)
		}
	}
}

func TestViewRowWidthsWithinTerminal(t *testing.T) {
	app, db := newTestApp(t)
	group := "prod-中文分组名称"
	mustAddServer(t, db, &store.Server{Name: "web-中文测试服务器名称", GroupName: group, Host: "10.0.0.1", Port: 22, Username: "root", Note: "备注内容"})
	mustAddServer(t, db, &store.Server{Name: "db", GroupName: group, Host: "10.0.0.2", Port: 22, Username: "root"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.collapsed[group] = false
	app.rebuild()
	for _, width := range []int{20, 30, 50, 80, 120} {
		app.width, app.height = width, 24
		for _, cursor := range []int{0, 1} {
			app.cursor = cursor
			view := app.View().Content
			for _, line := range strings.Split(view, "\n") {
				if w := ansi.StringWidth(line); w > width {
					t.Fatalf("width=%d cursor=%d 行宽 %d 超限: %q", width, cursor, w, line)
				}
			}
		}
	}
}

func TestViewGroupAndServerHierarchy(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "10.0.0.1", Port: 22, Username: "root"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.collapsed["prod"] = false
	app.rebuild()
	app.width, app.height = 80, 24
	view := app.View().Content

	var groupLine, serverLine, headerLine string
	for _, line := range strings.Split(view, "\n") {
		switch {
		case strings.Contains(line, "▾") && strings.Contains(line, "prod"):
			groupLine = line
		case strings.Contains(line, "web") && strings.Contains(line, "10.0.0.1"):
			serverLine = line
		case strings.Contains(line, "名称") && strings.Contains(line, "主机"):
			headerLine = line
		}
	}
	if groupLine == "" || serverLine == "" || headerLine == "" {
		t.Fatalf("未找到组行/服务器行/表头:\n%s", view)
	}
	groupIdx := displayIndex(groupLine, "prod")
	serverIdx := displayIndex(serverLine, "web")
	headerIdx := displayIndex(headerLine, "名称")
	if serverIdx <= groupIdx {
		t.Fatalf("服务器名应缩进在组名之下: group=%q server=%q", groupLine, serverLine)
	}
	if headerIdx != serverIdx {
		t.Fatalf("表头应与服务器列对齐: header=%q server=%q", headerLine, serverLine)
	}
}

func displayIndex(s, sub string) int {
	s = ansi.Strip(s)
	i := strings.Index(s, sub)
	if i < 0 {
		return -1
	}
	return runewidth.StringWidth(s[:i])
}

func TestViewNoMatchPlaceholder(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.filter = "zzz-no-match"
	app.rebuild()
	view := app.View().Content
	if !strings.Contains(view, "无匹配") {
		t.Fatalf("无匹配时应显示占位:\n%s", view)
	}
}

func TestViewRendersOnlyVisibleRows(t *testing.T) {
	servers := make([]*store.Server, 0, 200)
	for i := 0; i < 200; i++ {
		servers = append(servers, &store.Server{
			ID: int64(i + 1), Name: fmt.Sprintf("srv-%03d", i),
			GroupName: "", Host: "10.0.0.1", Port: 22, Username: "root",
		})
	}
	app := &App{servers: servers, collapsed: map[string]bool{}, width: 80, height: 12}
	app.rebuild()
	bottom := app.View().Content
	if strings.Contains(bottom, "srv-199") {
		t.Fatalf("初始视图不应渲染视口外的末尾行:\n%s", bottom)
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnd})
	view := app.View().Content
	if !strings.Contains(view, "srv-199") {
		t.Fatalf("End 后应渲染末尾行:\n%s", view)
	}
	lines := strings.Split(view, "\n")
	if len(lines) > app.height {
		t.Fatalf("渲染行数 %d 超过终端高度 %d", len(lines), app.height)
	}
}
