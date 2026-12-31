package tui

import (
	"bytes"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"conch/internal/store"
)

func runeKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func newTestApp(t *testing.T) (*App, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "conch.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	app, err := New(db)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return app, db
}

func mustAddServer(t *testing.T, db *store.DB, s *store.Server) {
	t.Helper()
	if err := db.CreateServer(s); err != nil {
		t.Fatalf("CreateServer(%s): %v", s.Name, err)
	}
}

func keyPress(a *App, msg tea.Msg) {
	_, _ = a.Update(msg)
}

func TestCollapseMovesCursorToGroupRow(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "db", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// rows: [group prod] [db] [web]
	keyPress(app, runeKey("j")) // 光标移到服务器行 db
	if row, _ := app.currentRow(); row.Kind != RowKindServer {
		t.Fatalf("应位于服务器行，实际: %+v", row)
	}
	keyPress(app, tea.KeyMsg{Type: tea.KeyLeft}) // 折叠所在组
	if !app.collapsed["prod"] {
		t.Fatal("组应被折叠")
	}
	row, ok := app.currentRow()
	if !ok || row.Kind != RowKindGroup || row.Group.Name != "prod" {
		t.Fatalf("折叠后光标应移到组行，实际: %+v", row)
	}
	if len(app.rows) != 1 {
		t.Fatalf("折叠后应只剩组行，实际 %d 行", len(app.rows))
	}

	keyPress(app, tea.KeyMsg{Type: tea.KeyRight}) // 展开
	if app.collapsed["prod"] {
		t.Fatal("组应被展开")
	}
	if len(app.rows) != 3 {
		t.Fatalf("展开后应有 3 行，实际 %d", len(app.rows))
	}
}

func TestSearchInputAndFilter(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web01", GroupName: "prod", Host: "10.0.0.1", Port: 22, Username: "root", Note: "主站"})
	mustAddServer(t, db, &store.Server{Name: "db", GroupName: "prod", Host: "db.local", Port: 22, Username: "postgres"})
	mustAddServer(t, db, &store.Server{Name: "lab", GroupName: "test", Host: "192.168.1.5", Port: 22, Username: "ubuntu"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}

	keyPress(app, runeKey("/"))
	if app.mode != modeSearch {
		t.Fatal("按 / 应进入搜索输入态")
	}
	keyPress(app, runeKey("w"))
	keyPress(app, runeKey("e"))
	keyPress(app, runeKey("b"))
	if app.filter != "web" {
		t.Fatalf("filter = %q", app.filter)
	}
	var serverNames []string
	for _, r := range app.rows {
		if r.Kind == RowKindServer {
			serverNames = append(serverNames, r.Server.Name)
		}
	}
	if len(serverNames) != 1 || serverNames[0] != "web01" {
		t.Fatalf("过滤结果不符: %v", serverNames)
	}

	// 输入态下 q 应作为查询字符，而不是退出
	keyPress(app, runeKey("q"))
	if app.filter != "webq" || app.mode != modeSearch {
		t.Fatalf("输入态下 q 应进入查询: filter=%q mode=%v", app.filter, app.mode)
	}
	// Backspace 删除一个字符
	keyPress(app, tea.KeyMsg{Type: tea.KeyBackspace})
	if app.filter != "web" {
		t.Fatalf("Backspace 后 filter=%q", app.filter)
	}
	// Enter 退出输入态并保留过滤
	keyPress(app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.mode != modeList || app.filter != "web" {
		t.Fatalf("Enter 后 mode=%v filter=%q", app.mode, app.filter)
	}
	// 非输入态 Esc 清空过滤
	keyPress(app, tea.KeyMsg{Type: tea.KeyEsc})
	if app.filter != "" || len(app.rows) != 5 { // 2 组行 + 3 服务器行
		t.Fatalf("Esc 后 filter=%q rows=%d", app.filter, len(app.rows))
	}

	// 输入态 Esc 清空过滤并退出输入态
	keyPress(app, runeKey("/"))
	keyPress(app, runeKey("l"))
	keyPress(app, runeKey("a"))
	keyPress(app, runeKey("b"))
	keyPress(app, tea.KeyMsg{Type: tea.KeyEsc})
	if app.mode != modeList || app.filter != "" {
		t.Fatalf("输入态 Esc 后 mode=%v filter=%q", app.mode, app.filter)
	}
}

func TestFilterForcesExpandedAndCollapseIgnored(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.collapsed["prod"] = true
	app.rebuild()
	app.filter = "web"
	app.rebuild()
	app.cursor = 0
	if len(app.rows) != 2 || app.rows[0].Group.Collapsed {
		t.Fatalf("过滤时应强制展开: %+v", app.rows)
	}
	keyPress(app, tea.KeyMsg{Type: tea.KeySpace})
	if !app.collapsed["prod"] {
		t.Fatal("过滤状态下折叠操作不应修改 collapsed")
	}
	if len(app.rows) != 2 {
		t.Fatalf("过滤状态下组应仍展开，实际 %d 行", len(app.rows))
	}
	// 清空过滤后恢复原折叠状态
	app.filter = ""
	app.rebuild()
	if len(app.rows) != 1 || !app.rows[0].Group.Collapsed {
		t.Fatalf("清空过滤后应恢复折叠: %+v", app.rows)
	}
}

func TestDeleteConfirmation(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	keyPress(app, tea.KeyMsg{Type: tea.KeyDown}) // 服务器行
	keyPress(app, runeKey("d"))
	if app.mode != modeConfirmDelete || app.deleteTarget == nil {
		t.Fatal("按 d 应进入删除确认")
	}
	keyPress(app, runeKey("n"))
	if app.mode != modeList {
		t.Fatal("n 应取消删除")
	}
	if _, err := db.GetServerByName("web"); err != nil {
		t.Fatalf("取消后记录应仍在: %v", err)
	}

	keyPress(app, runeKey("d"))
	keyPress(app, runeKey("y"))
	if app.mode != modeList {
		t.Fatal("y 确认后应回到列表")
	}
	if _, err := db.GetServerByName("web"); err == nil {
		t.Fatal("确认后记录应被删除")
	}
}

func TestFormAddAndEditKeepsPassword(t *testing.T) {
	app, db := newTestApp(t)

	// 新增校验失败：端口非法
	app.openForm(nil)
	app.form.inputs[fieldName].SetValue("  ")
	app.form.inputs[fieldHost].SetValue("1.2.3.4")
	app.form.inputs[fieldUsername].SetValue("root")
	if err := app.saveForm(); err == nil {
		t.Fatal("名称为空应校验失败")
	}
	if app.mode != modeForm {
		t.Fatal("校验失败应停留在表单")
	}

	// 通过表单提交新增（无密码，不走 keyring）
	app.form.inputs[fieldName].SetValue(" web ")
	app.form.inputs[fieldGroup].SetValue(" prod ")
	app.form.inputs[fieldPort].SetValue("2222")
	app.form.inputs[fieldNote].SetValue(" 备注 ")
	if err := app.saveForm(); err != nil {
		t.Fatalf("saveForm add: %v", err)
	}
	if app.mode != modeList {
		t.Fatal("保存后应回到列表")
	}
	saved, err := db.GetServerByName("web")
	if err != nil {
		t.Fatalf("GetServerByName: %v", err)
	}
	if saved.GroupName != "prod" || saved.Port != 2222 || saved.Host != "1.2.3.4" || saved.Note != "备注" || saved.Username != "root" {
		t.Fatalf("保存字段不符: %+v", saved)
	}

	// 编辑：留空密码应保留原密文
	saved.Password = []byte("existing-cipher")
	if err := db.UpdateServer(saved); err != nil {
		t.Fatalf("UpdateServer seed: %v", err)
	}
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// rows: [group prod] [web]
	app.cursor = 1
	keyPress(app, runeKey("e"))
	if app.mode != modeForm || app.form.editing == nil {
		t.Fatal("e 应打开编辑表单")
	}
	if app.form.inputs[fieldPassword].Value() != "" {
		t.Fatal("编辑表单密码应初始为空")
	}
	app.form.inputs[fieldHost].SetValue("5.6.7.8")
	if err := app.saveForm(); err != nil {
		t.Fatalf("saveForm edit: %v", err)
	}
	updated, err := db.GetServerByName("web")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Host != "5.6.7.8" {
		t.Fatalf("主机未更新: %q", updated.Host)
	}
	if !bytes.Equal(updated.Password, []byte("existing-cipher")) {
		t.Fatalf("留空密码应保留原密文，实际 %q", updated.Password)
	}

	// 重名应报错并停留在表单
	other := &store.Server{Name: "other", Host: "h", Port: 22, Username: "u"}
	mustAddServer(t, db, other)
	app.openForm(updated)
	app.form.inputs[fieldName].SetValue("other")
	if err := app.saveForm(); err == nil {
		t.Fatal("重名应报错")
	}
	if app.mode != modeForm {
		t.Fatal("重名应停留在表单")
	}
}

func TestLargeListNavigationAndScroll(t *testing.T) {
	servers := make([]*store.Server, 0, 600)
	for i := 0; i < 600; i++ {
		group := "g"
		if i%3 == 0 {
			group = "h"
		}
		servers = append(servers, &store.Server{
			ID: int64(i + 1), Name: string(rune('a'+i%26)) + string(rune('0'+i/26%10)) + "-srv",
			GroupName: group, Host: "10.0.0.1", Port: 22, Username: "root",
		})
	}
	app := &App{servers: servers, collapsed: map[string]bool{}, width: 80, height: 24}
	app.rebuild()
	vh := app.visibleHeight()
	if vh != 20 {
		t.Fatalf("visibleHeight = %d, want 20", vh)
	}
	if len(app.rows) != 602 {
		t.Fatalf("rows = %d, want 602", len(app.rows))
	}

	keyPress(app, tea.KeyMsg{Type: tea.KeyEnd})
	if app.cursor != len(app.rows)-1 {
		t.Fatalf("End 后 cursor=%d, want %d", app.cursor, len(app.rows)-1)
	}
	if app.cursor < app.offset || app.cursor >= app.offset+vh {
		t.Fatalf("End 后光标不可见: cursor=%d offset=%d vh=%d", app.cursor, app.offset, vh)
	}
	keyPress(app, tea.KeyMsg{Type: tea.KeyHome})
	if app.cursor != 0 || app.offset != 0 {
		t.Fatalf("Home 后 cursor=%d offset=%d", app.cursor, app.offset)
	}
	keyPress(app, tea.KeyMsg{Type: tea.KeyPgDown})
	if app.cursor != vh {
		t.Fatalf("PgDown 后 cursor=%d, want %d", app.cursor, vh)
	}
	keyPress(app, tea.KeyMsg{Type: tea.KeyPgUp})
	if app.cursor != 0 {
		t.Fatalf("PgUp 后 cursor=%d, want 0", app.cursor)
	}

	// 窗口 resize 变矮后光标仍需可见
	for i := 0; i < 15; i++ {
		keyPress(app, tea.KeyMsg{Type: tea.KeyDown})
	}
	keyPress(app, tea.WindowSizeMsg{Width: 60, Height: 8})
	vh = app.visibleHeight()
	if app.cursor < app.offset || app.cursor >= app.offset+vh {
		t.Fatalf("resize 后光标不可见: cursor=%d offset=%d vh=%d", app.cursor, app.offset, vh)
	}
}
