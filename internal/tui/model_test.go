package tui

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"conch/internal/store"
)

func runeKey(s string) tea.KeyPressMsg {
	if s == " " {
		return tea.KeyPressMsg{Code: tea.KeySpace}
	}
	r := []rune(s)
	if len(r) == 1 {
		return tea.KeyPressMsg{Code: r[0], Text: s}
	}
	return tea.KeyPressMsg{Text: s}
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

func TestDefaultGroupCollapse(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	if !app.collapsed["prod"] {
		t.Fatal("命名分组应默认折叠")
	}
	if app.collapsed[""] {
		t.Fatal("未分组应默认展开")
	}
	got := rowSummary(app.rows)
	want := []string{"> prod (1)", "v (未分组) (1)", "  u1"}
	if !equalStrings(got, want) {
		t.Fatalf("默认折叠状态不符: got %v, want %v", got, want)
	}

	// 用户展开后，reload 应保留展开状态
	keyPress(app, tea.KeyPressMsg{Code: tea.KeySpace})
	if app.collapsed["prod"] || len(app.rows) != 4 {
		t.Fatalf("按空格应展开分组: collapsed=%v rows=%d", app.collapsed["prod"], len(app.rows))
	}
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	if app.collapsed["prod"] {
		t.Fatal("reload 后不应重置用户手动展开的分组")
	}

	// 会话中新出现的命名分组默认折叠
	mustAddServer(t, db, &store.Server{Name: "new", GroupName: "beta", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	if !app.collapsed["beta"] {
		t.Fatal("新出现的命名分组应默认折叠")
	}
	if app.collapsed["prod"] {
		t.Fatal("已有分组的展开状态应保留")
	}
}

func TestCollapseMovesCursorToGroupRow(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "db", GroupName: "prod", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// 默认命名分组折叠，只剩组行
	if !app.collapsed["prod"] || len(app.rows) != 1 {
		t.Fatalf("命名分组应默认折叠: collapsed=%v rows=%d", app.collapsed["prod"], len(app.rows))
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyRight}) // 展开
	if app.collapsed["prod"] {
		t.Fatal("组应被展开")
	}
	if len(app.rows) != 3 {
		t.Fatalf("展开后应有 3 行，实际 %d", len(app.rows))
	}
	// rows: [group prod] [db] [web]
	keyPress(app, runeKey("j")) // 光标移到服务器行 db
	if row, _ := app.currentRow(); row.Kind != RowKindServer {
		t.Fatalf("应位于服务器行，实际: %+v", row)
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyLeft}) // 折叠所在组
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
}

func TestSearchInputAndFilter(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web01", GroupName: "prod", Host: "10.0.0.1", Port: 22, Username: "root", Note: "主站"})
	mustAddServer(t, db, &store.Server{Name: "db", GroupName: "prod", Host: "db.local", Port: 22, Username: "postgres"})
	mustAddServer(t, db, &store.Server{Name: "lab", GroupName: "test", Host: "192.168.1.5", Port: 22, Username: "ubuntu"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// 展开全部分组以验证过滤/清空后的行数
	app.collapsed["prod"] = false
	app.collapsed["test"] = false
	app.rebuild()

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
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if app.filter != "web" {
		t.Fatalf("Backspace 后 filter=%q", app.filter)
	}
	// Enter 退出输入态并保留过滤
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.mode != modeList || app.filter != "web" {
		t.Fatalf("Enter 后 mode=%v filter=%q", app.mode, app.filter)
	}
	// 非输入态 Esc 清空过滤
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEsc})
	if app.filter != "" || len(app.rows) != 5 { // 2 组行 + 3 服务器行
		t.Fatalf("Esc 后 filter=%q rows=%d", app.filter, len(app.rows))
	}

	// 输入态 Esc 清空过滤并退出输入态
	keyPress(app, runeKey("/"))
	keyPress(app, runeKey("l"))
	keyPress(app, runeKey("a"))
	keyPress(app, runeKey("b"))
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEsc})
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
	keyPress(app, tea.KeyPressMsg{Code: tea.KeySpace})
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
	app.collapsed["prod"] = false
	app.rebuild()
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyDown}) // 服务器行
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
	app.collapsed["prod"] = false
	app.rebuild()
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

func TestReorderGroupsWithJK(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "a1", GroupName: "alpha", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "b1", GroupName: "beta", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	got := rowSummary(app.rows)
	want := []string{"> alpha (1)", "> beta (1)", "v (未分组) (1)", "  u1"}
	if !equalStrings(got, want) {
		t.Fatalf("初始行不符: got %v want %v", got, want)
	}

	// 光标在 alpha 组行，按 J 下移，与 beta 交换，光标跟随 alpha
	keyPress(app, runeKey("J"))
	if app.status != "" {
		t.Fatalf("调整分组不应报错: %s", app.status)
	}
	got = rowSummary(app.rows)
	want = []string{"> beta (1)", "> alpha (1)", "v (未分组) (1)", "  u1"}
	if !equalStrings(got, want) {
		t.Fatalf("J 下移分组后顺序不符: got %v want %v", got, want)
	}
	row, ok := app.currentRow()
	if !ok || row.Kind != RowKindGroup || row.Group.Name != "alpha" {
		t.Fatalf("光标应跟随 alpha 组行，实际 %+v", row)
	}
	if gotDB := listOrderInTUI(t, db); !equalStrings(gotDB, []string{"beta/b1", "alpha/a1", "/u1"}) {
		t.Fatalf("分组顺序未持久化: %v", gotDB)
	}

	// 按 K 上移回原位
	keyPress(app, runeKey("K"))
	got = rowSummary(app.rows)
	if !equalStrings(got, []string{"> alpha (1)", "> beta (1)", "v (未分组) (1)", "  u1"}) {
		t.Fatalf("K 上移后顺序不符: %v", got)
	}
	// 已在最前，再按 K 提示
	keyPress(app, runeKey("K"))
	if app.status != "分组已在最前" {
		t.Fatalf("应为已在最前提示，实际 %q", app.status)
	}

	// 未分组不可移动
	app.cursor = 2
	keyPress(app, runeKey("J"))
	if app.status != "未分组固定排在最后，不能调整位置" {
		t.Fatalf("未分组应拒绝移动，实际 %q", app.status)
	}
}

func TestReorderServersWithJK(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "s1", GroupName: "g", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "s2", GroupName: "g", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "s3", GroupName: "g", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.collapsed["g"] = false
	app.rebuild()
	if !equalStrings(rowSummary(app.rows), []string{"v g (3)", "  s1", "  s2", "  s3"}) {
		t.Fatalf("初始服务器顺序不符: %v", rowSummary(app.rows))
	}

	// 光标移到 s1 后按 J 下移
	app.cursor = 1
	keyPress(app, runeKey("J"))
	if app.status != "" {
		t.Fatalf("调整服务器不应报错: %s", app.status)
	}
	if !equalStrings(rowSummary(app.rows), []string{"v g (3)", "  s2", "  s1", "  s3"}) {
		t.Fatalf("J 下移服务器后顺序不符: %v", rowSummary(app.rows))
	}
	row, ok := app.currentRow()
	if !ok || row.Server == nil || row.Server.Name != "s1" {
		t.Fatalf("光标应跟随 s1，实际 %+v", row)
	}
	// 持久化校验：重新从数据库构造视图仍保持顺序
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.collapsed["g"] = false
	app.rebuild()
	if !equalStrings(rowSummary(app.rows), []string{"v g (3)", "  s2", "  s1", "  s3"}) {
		t.Fatalf("服务器顺序未持久化: %v", rowSummary(app.rows))
	}

	// K 上移回到 s1 在 s2 前
	app.cursor = 2
	keyPress(app, runeKey("K"))
	if !equalStrings(rowSummary(app.rows), []string{"v g (3)", "  s1", "  s2", "  s3"}) {
		t.Fatalf("K 上移服务器后顺序不符: %v", rowSummary(app.rows))
	}
	// 已在最前再按 K
	app.cursor = 1
	keyPress(app, runeKey("K"))
	if app.status != "服务器已在组内最前" {
		t.Fatalf("应提示已在组内最前，实际 %q", app.status)
	}
	// 已在最后再按 J
	app.cursor = 3
	keyPress(app, runeKey("J"))
	if app.status != "服务器已在组内最后" {
		t.Fatalf("应提示已在组内最后，实际 %q", app.status)
	}
}

func TestReorderDisabledWhileFiltered(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "s1", GroupName: "g", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "s2", GroupName: "g", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	app.filter = "s"
	app.rebuild()
	app.cursor = 1 // 过滤强制展开后的服务器行
	keyPress(app, runeKey("J"))
	if app.status != "过滤状态下不能调整顺序，请先清空过滤" {
		t.Fatalf("过滤状态应禁用调序，实际 %q", app.status)
	}
	if got := listOrderInTUI(t, db); !equalStrings(got, []string{"g/s1", "g/s2"}) {
		t.Fatalf("过滤状态下顺序不应变化: %v", got)
	}
}

func TestCollapsedPersistence(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "a1", GroupName: "alpha", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "b1", GroupName: "beta", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// 默认：alpha/beta 折叠，未分组展开
	app.cursor = 0
	keyPress(app, tea.KeyPressMsg{Code: tea.KeySpace}) // 展开 alpha
	if app.collapsed["alpha"] {
		t.Fatal("按空格应展开 alpha")
	}

	// 重新创建模型，展开状态应从 SQLite 恢复
	app2, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	if app2.collapsed["alpha"] {
		t.Fatalf("alpha 展开状态应已持久化: %+v", app2.collapsed)
	}
	if !app2.collapsed["beta"] {
		t.Fatalf("beta 应保持折叠: %+v", app2.collapsed)
	}
	if !equalStrings(rowSummary(app2.rows), []string{"v alpha (1)", "  a1", "> beta (1)", "v (未分组) (1)", "  u1"}) {
		t.Fatalf("恢复后的行不符: %v", rowSummary(app2.rows))
	}

	// 再折叠 alpha 并持久化
	app2.cursor = 0
	keyPress(app2, tea.KeyPressMsg{Code: tea.KeySpace})
	app3, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	if !app3.collapsed["alpha"] {
		t.Fatalf("alpha 折叠状态应已持久化: %+v", app3.collapsed)
	}
}

func TestUngroupedCollapsePersistsReload(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "a1", GroupName: "alpha", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// rows: [alpha group] [未分组 group] [u1]
	app.cursor = 1
	keyPress(app, tea.KeyPressMsg{Code: tea.KeySpace})
	if !app.collapsed[""] {
		t.Fatal("未分组应被折叠")
	}
	// 触发 reload 后未分组折叠状态应保留
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	if !app.collapsed[""] {
		t.Fatalf("reload 后未分组折叠状态丢失: %+v", app.collapsed)
	}
	if !equalStrings(rowSummary(app.rows), []string{"> alpha (1)", "> (未分组) (1)"}) {
		t.Fatalf("reload 后行不符: %v", rowSummary(app.rows))
	}
	// 重启模型后仍应保持
	app2, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	if !app2.collapsed[""] {
		t.Fatalf("未分组折叠状态应持久化: %+v", app2.collapsed)
	}
}

func TestRenameGroupKeepsExpandedStateAndCaseMerge(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "a1", GroupName: "alpha", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "b1", GroupName: "beta", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// 展开 alpha 后重命名，展开状态应跟随到新分组名
	app.cursor = 0
	keyPress(app, tea.KeyPressMsg{Code: tea.KeySpace})
	if app.collapsed["alpha"] {
		t.Fatal("alpha 应已展开")
	}
	keyPress(app, runeKey("e"))
	app.renameInput.SetValue("gamma")
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.mode != modeList {
		t.Fatalf("重命名失败: mode=%v err=%q", app.mode, app.renameErr)
	}
	if _, exists := app.collapsed["alpha"]; exists {
		t.Fatalf("旧分组折叠状态键应被清理: %+v", app.collapsed)
	}
	if app.collapsed["gamma"] {
		t.Fatalf("gamma 应继承 alpha 的展开状态: %+v", app.collapsed)
	}
	if !equalStrings(rowSummary(app.rows), []string{"v gamma (1)", "  a1", "> beta (1)"}) {
		t.Fatalf("重命名后行不符: %v", rowSummary(app.rows))
	}

	// 把 gamma 合并到大小写不同的已有分组 BETA -> 实际合并进 beta，沿用 beta 的折叠状态
	row, _ := app.currentRow()
	if row.Group.Name != "gamma" {
		t.Fatalf("光标应在 gamma 行: %+v", row)
	}
	keyPress(app, runeKey("e"))
	app.renameInput.SetValue("BETA")
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.mode != modeList {
		t.Fatalf("合并重命名失败: mode=%v err=%q", app.mode, app.renameErr)
	}
	srv, err := db.GetServerByName("a1")
	if err != nil {
		t.Fatal(err)
	}
	if srv.GroupName != "beta" {
		t.Fatalf("应合并到已有分组 beta，实际 %q", srv.GroupName)
	}
	if !app.collapsed["beta"] {
		t.Fatalf("合并后应沿用目标分组 beta 的折叠状态: %+v", app.collapsed)
	}
	if _, exists := app.collapsed["gamma"]; exists {
		t.Fatalf("旧分组状态应清理: %+v", app.collapsed)
	}
}

func TestFormAndRenameNoSilentTruncation(t *testing.T) {
	longName := strings.Repeat("a", store.MaxNameLen+5)
	longGroup := strings.Repeat("g", store.MaxGroupLen+5)
	longIdentity := strings.Repeat("i", store.MaxIdentityLen+5)
	srv := &store.Server{
		Name: longName, GroupName: longGroup, Host: "h", Port: 22,
		Username: "u", Identity: longIdentity,
	}
	f := newForm(srv, nil, 80)
	if got := f.inputs[fieldName].Value(); got != longName {
		t.Fatalf("名称被截断: len=%d want=%d", len(got), len(longName))
	}
	if got := f.inputs[fieldGroup].Value(); got != longGroup {
		t.Fatalf("分组被截断: len=%d want=%d", len(got), len(longGroup))
	}
	if got := f.inputs[fieldIdentity].Value(); got != longIdentity {
		t.Fatalf("私钥路径被截断: len=%d want=%d", len(got), len(longIdentity))
	}

	app, _ := newTestApp(t)
	app.openRenameGroup(longGroup)
	if got := app.renameInput.Value(); got != longGroup {
		t.Fatalf("重命名输入框截断了已有分组名: len=%d want=%d", len(got), len(longGroup))
	}
	// 不改内容直接 Enter 应是 no-op，而不是把分组改成截断前缀
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.mode != modeList || app.status != "" {
		t.Fatalf("超长原名直接回车应关闭不重命名: mode=%v status=%q err=%q", app.mode, app.status, app.renameErr)
	}
}

func TestRenameGroupInTUI(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "a1", GroupName: "alpha", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "b1", GroupName: "beta", Host: "h", Port: 22, Username: "u"})
	mustAddServer(t, db, &store.Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}

	// 组行按 e 打开重命名
	app.cursor = 0
	keyPress(app, runeKey("e"))
	if app.mode != modeRenameGroup || app.renameTarget != "alpha" {
		t.Fatalf("应在重命名分组: mode=%v target=%q", app.mode, app.renameTarget)
	}
	app.renameInput.SetValue("gamma")
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.mode != modeList {
		t.Fatalf("保存后应回列表: mode=%v err=%q", app.mode, app.renameErr)
	}
	srv, err := db.GetServerByName("a1")
	if err != nil {
		t.Fatal(err)
	}
	if srv.GroupName != "gamma" {
		t.Fatalf("服务器分组未更新: %q", srv.GroupName)
	}
	row, ok := app.currentRow()
	if !ok || row.Kind != RowKindGroup || row.Group.Name != "gamma" {
		t.Fatalf("光标应定位到重命名后的分组行: %+v", row)
	}

	// Esc 取消
	keyPress(app, runeKey("e"))
	app.renameInput.SetValue("should-not-apply")
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEsc})
	if app.mode != modeList || app.status != "已取消" {
		t.Fatalf("Esc 应取消重命名: mode=%v status=%q", app.mode, app.status)
	}
	srv, _ = db.GetServerByName("a1")
	if srv.GroupName != "gamma" {
		t.Fatalf("取消后不应修改分组: %q", srv.GroupName)
	}

	// 空名称校验
	keyPress(app, runeKey("e"))
	app.renameInput.SetValue("   ")
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.mode != modeRenameGroup || !strings.Contains(app.renameErr, "不能为空") {
		t.Fatalf("空名称应校验失败: mode=%v err=%q", app.mode, app.renameErr)
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEsc})

	// 未分组不可重命名
	ungroupedIdx := -1
	for i, r := range app.rows {
		if r.Kind == RowKindGroup && r.Group.Name == "" {
			ungroupedIdx = i
		}
	}
	if ungroupedIdx < 0 {
		t.Fatalf("应存在未分组组行: %v", rowSummary(app.rows))
	}
	app.cursor = ungroupedIdx
	keyPress(app, runeKey("e"))
	if app.mode != modeList || !strings.Contains(app.status, "未分组") {
		t.Fatalf("未分组应拒绝重命名: mode=%v status=%q", app.mode, app.status)
	}

	// 过滤状态下不可重命名
	app.filter = "a1"
	app.rebuild()
	app.cursor = 0
	keyPress(app, runeKey("e"))
	if app.mode != modeList || !strings.Contains(app.status, "过滤状态") {
		t.Fatalf("过滤状态应拒绝重命名: mode=%v status=%q", app.mode, app.status)
	}
}

func TestMouseWheelMovesCursor(t *testing.T) {
	app, db := newTestApp(t)
	for i := 0; i < 10; i++ {
		mustAddServer(t, db, &store.Server{Name: "s" + itoa(i), GroupName: "", Host: "h", Port: 22, Username: "u"})
	}
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	keyPress(app, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if app.cursor != 3 {
		t.Fatalf("滚轮向下后 cursor=%d, want 3", app.cursor)
	}
	keyPress(app, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if app.cursor != 0 {
		t.Fatalf("滚轮向上后 cursor=%d, want 0", app.cursor)
	}
	// 搜索输入态下滚轮不移动光标
	keyPress(app, runeKey("/"))
	before := app.cursor
	keyPress(app, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if app.cursor != before {
		t.Fatalf("输入态滚轮不应移动光标: %d -> %d", before, app.cursor)
	}
}

func TestListOpenFileManagerKey(t *testing.T) {
	app, db := newTestApp(t)
	mustAddServer(t, db, &store.Server{Name: "web", GroupName: "", Host: "h", Port: 22, Username: "u"})
	if err := app.reload(); err != nil {
		t.Fatal(err)
	}
	// 组行上按 f 应提示移到服务器行
	app.cursor = 0
	_, cmd := app.Update(runeKey("f"))
	if cmd != nil || app.filesReq != nil || !strings.Contains(app.status, "服务器行") {
		t.Fatalf("组行按 f 不应打开文件管理器: cmd=%v req=%v status=%q", cmd, app.filesReq, app.status)
	}
	// 服务器行上按 f 请求打开文件管理器
	app.cursor = 1
	_, cmd = app.Update(runeKey("f"))
	if cmd == nil || app.filesReq == nil || app.filesReq.Name != "web" {
		t.Fatalf("服务器行按 f 应打开文件管理器: cmd=%v req=%v", cmd, app.filesReq)
	}
	// u/g 在列表页仅提示，不直接传输
	app.filesReq = nil
	app.cursor = 1
	_, cmd = app.Update(runeKey("u"))
	if cmd != nil || app.filesReq != nil || !strings.Contains(app.status, "文件管理器") {
		t.Fatalf("列表页 u 应仅提示进入文件管理器: cmd=%v status=%q", cmd, app.status)
	}
}

func listOrderInTUI(t *testing.T, db *store.DB) []string {
	t.Helper()
	list, err := db.ListServers()
	if err != nil {
		t.Fatalf("ListServers: %v", err)
	}
	var out []string
	for _, s := range list {
		out = append(out, s.GroupName+"/"+s.Name)
	}
	return out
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

	keyPress(app, tea.KeyPressMsg{Code: tea.KeyEnd})
	if app.cursor != len(app.rows)-1 {
		t.Fatalf("End 后 cursor=%d, want %d", app.cursor, len(app.rows)-1)
	}
	if app.cursor < app.offset || app.cursor >= app.offset+vh {
		t.Fatalf("End 后光标不可见: cursor=%d offset=%d vh=%d", app.cursor, app.offset, vh)
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyHome})
	if app.cursor != 0 || app.offset != 0 {
		t.Fatalf("Home 后 cursor=%d offset=%d", app.cursor, app.offset)
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if app.cursor != vh {
		t.Fatalf("PgDown 后 cursor=%d, want %d", app.cursor, vh)
	}
	keyPress(app, tea.KeyPressMsg{Code: tea.KeyPgUp})
	if app.cursor != 0 {
		t.Fatalf("PgUp 后 cursor=%d, want 0", app.cursor)
	}

	// 窗口 resize 变矮后光标仍需可见
	for i := 0; i < 15; i++ {
		keyPress(app, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	keyPress(app, tea.WindowSizeMsg{Width: 60, Height: 8})
	vh = app.visibleHeight()
	if app.cursor < app.offset || app.cursor >= app.offset+vh {
		t.Fatalf("resize 后光标不可见: cursor=%d offset=%d vh=%d", app.cursor, app.offset, vh)
	}
}
