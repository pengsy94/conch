package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"conch/internal/crypto"
	"conch/internal/store"
)

const collapsedSettingKey = "collapsed_groups"

type mode int

const (
	modeList mode = iota
	modeSearch
	modeForm
	modeConfirmDelete
	modeRenameGroup
)

// App 是 TUI 列表页的 bubbletea 模型。
type App struct {
	db        *store.DB
	servers   []*store.Server
	rows      []Row
	collapsed map[string]bool

	filter string
	cursor int
	offset int
	width  int
	height int

	mode         mode
	form         *Form
	deleteTarget *store.Server

	renameTarget string
	renameInput  textinput.Model
	renameErr    string

	status   string
	selected *store.Server
	filesReq *store.Server
}

// New 创建 TUI 模型并从数据库加载服务器与持久化的折叠状态。
func New(db *store.DB) (*App, error) {
	a := &App{
		db:        db,
		collapsed: make(map[string]bool),
		width:     80,
		height:    24,
	}
	if raw, ok, err := db.GetSetting(collapsedSettingKey); err == nil && ok {
		var saved map[string]bool
		if json.Unmarshal([]byte(raw), &saved) == nil && saved != nil {
			a.collapsed = saved
		}
	}
	if err := a.reload(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *App) saveCollapsed() {
	if a.db == nil {
		return
	}
	data, err := json.Marshal(a.collapsed)
	if err != nil {
		return
	}
	_ = a.db.SetSetting(collapsedSettingKey, string(data))
}

func (a *App) reload() error {
	list, err := a.db.ListServers()
	if err != nil {
		return err
	}
	a.servers = list
	// 命名分组默认折叠（保留用户已展开的 false 状态），未分组默认展开（保留用户的折叠状态）。
	current := make(map[string]bool)
	hasUngrouped := false
	for _, s := range a.servers {
		if s.GroupName == "" {
			hasUngrouped = true
			continue
		}
		if _, seen := current[s.GroupName]; seen {
			continue
		}
		if v, ok := a.collapsed[s.GroupName]; ok {
			current[s.GroupName] = v
		} else {
			current[s.GroupName] = true
		}
	}
	if hasUngrouped {
		if v, ok := a.collapsed[""]; ok {
			current[""] = v
		}
	}
	a.collapsed = current
	a.saveCollapsed()
	a.rebuild()
	return nil
}

func (a *App) rebuild() {
	a.rows = BuildRows(a.servers, a.collapsed, a.filter)
	a.cursor = ClampCursor(a.cursor, len(a.rows))
	height := a.visibleHeight()
	a.offset = EnsureVisible(a.cursor, a.offset, height)
	a.offset = ClampOffset(a.offset, len(a.rows), height)
}

// visibleHeight 返回列表区域可显示行数：终端高度 − 标题/表头/过滤行 − 底部状态栏。
func (a *App) visibleHeight() int {
	h := a.height
	if h <= 0 {
		h = 24
	}
	h -= 4
	if h < 0 {
		return 0
	}
	return h
}

func (a *App) Init() tea.Cmd { return nil }

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		if a.form != nil {
			a.form.setWidth(msg.Width)
		}
		if a.mode == modeRenameGroup {
			a.renameInput.SetWidth(renameInputWidth(msg.Width))
		}
		a.rebuild()
		return a, nil
	case tea.MouseWheelMsg:
		if a.mode == modeList {
			switch msg.Button {
			case tea.MouseWheelUp:
				a.moveCursor(-3)
			case tea.MouseWheelDown:
				a.moveCursor(3)
			}
		}
		return a, nil
	case tea.KeyPressMsg:
		switch a.mode {
		case modeList:
			return a.updateList(msg)
		case modeSearch:
			return a.updateSearch(msg)
		case modeForm:
			return a.updateForm(msg)
		case modeConfirmDelete:
			return a.updateDeleteConfirm(msg)
		case modeRenameGroup:
			return a.updateRenameGroup(msg)
		}
	}
	if a.mode == modeForm && a.form != nil {
		return a, a.form.Forward(msg)
	}
	if a.mode == modeRenameGroup {
		var cmd tea.Cmd
		a.renameInput, cmd = a.renameInput.Update(msg)
		return a, cmd
	}
	return a, nil
}

func (a *App) currentRow() (Row, bool) {
	if a.cursor < 0 || a.cursor >= len(a.rows) {
		return Row{}, false
	}
	return a.rows[a.cursor], true
}

func (a *App) moveCursor(delta int) {
	a.cursor = ClampCursor(a.cursor+delta, len(a.rows))
	height := a.visibleHeight()
	a.offset = EnsureVisible(a.cursor, a.offset, height)
	a.offset = ClampOffset(a.offset, len(a.rows), height)
	a.status = ""
}

func (a *App) updateList(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		return a, tea.Quit
	case "up", "k":
		a.moveCursor(-1)
	case "down", "j":
		a.moveCursor(1)
	case "pgup":
		a.moveCursor(-a.visibleHeight())
	case "pgdown":
		a.moveCursor(a.visibleHeight())
	case "home":
		a.moveCursor(-len(a.rows))
	case "end":
		a.moveCursor(len(a.rows))
	case "/":
		a.mode = modeSearch
		a.status = ""
	case "esc":
		if a.filter != "" {
			a.filter = ""
			a.rebuild()
			a.status = "已清空过滤"
		}
	case "a":
		a.openForm(nil)
	case "e":
		row, ok := a.currentRow()
		if !ok {
			return a, nil
		}
		if row.Kind == RowKindGroup {
			a.openRenameGroup(row.Group.Name)
			return a, nil
		}
		a.openForm(row.Server)
	case "d":
		row, ok := a.currentRow()
		if !ok {
			return a, nil
		}
		if row.Kind != RowKindServer {
			a.status = "请将光标移到服务器行再删除"
			return a, nil
		}
		a.deleteTarget = row.Server
		a.mode = modeConfirmDelete
		a.status = ""
	case "space", "enter":
		row, ok := a.currentRow()
		if !ok {
			return a, nil
		}
		if row.Kind == RowKindGroup {
			a.toggleGroup(row.Group.Name)
			return a, nil
		}
		if msg.String() == "enter" {
			a.selected = row.Server
			return a, tea.Quit
		}
		a.toggleGroup(row.Server.GroupName)
	case "left":
		row, ok := a.currentRow()
		if !ok {
			return a, nil
		}
		if row.Kind == RowKindGroup {
			a.setGroupCollapsed(row.Group.Name, true)
		} else {
			a.setGroupCollapsed(row.Server.GroupName, true)
		}
	case "right":
		row, ok := a.currentRow()
		if !ok {
			return a, nil
		}
		if row.Kind == RowKindGroup {
			a.setGroupCollapsed(row.Group.Name, false)
		} else {
			a.setGroupCollapsed(row.Server.GroupName, false)
		}
	case "J":
		a.moveCurrentRow(1)
	case "K":
		a.moveCurrentRow(-1)
	case "f":
		row, ok := a.currentRow()
		if !ok {
			return a, nil
		}
		if row.Kind != RowKindServer {
			a.status = "请将光标移到服务器行再按 f"
			return a, nil
		}
		a.filesReq = row.Server
		return a, tea.Quit
	case "u", "g":
		a.status = "请在服务器行按 f 进入文件管理器后使用 u/d 传输"
	}
	return a, nil
}

func (a *App) moveCurrentRow(delta int) {
	if a.filter != "" {
		a.status = "过滤状态下不能调整顺序，请先清空过滤"
		return
	}
	row, ok := a.currentRow()
	if !ok {
		return
	}
	switch row.Kind {
	case RowKindGroup:
		a.moveGroup(row.Group.Name, delta)
	case RowKindServer:
		a.moveServer(row.Server, delta)
	}
}

func (a *App) moveGroup(name string, delta int) {
	if name == "" {
		a.status = "未分组固定排在最后，不能调整位置"
		return
	}
	var names []string
	pos := -1
	for _, r := range a.rows {
		if r.Kind == RowKindGroup && r.Group.Name != "" {
			if r.Group.Name == name {
				pos = len(names)
			}
			names = append(names, r.Group.Name)
		}
	}
	if pos < 0 {
		return
	}
	target := pos + delta
	if target < 0 || target >= len(names) {
		if delta < 0 {
			a.status = "分组已在最前"
		} else {
			a.status = "分组已在最后"
		}
		return
	}
	names[pos], names[target] = names[target], names[pos]
	if err := a.db.SetGroupOrder(names); err != nil {
		a.status = "调整分组顺序失败: " + err.Error()
		return
	}
	if err := a.reload(); err != nil {
		a.status = "刷新列表失败: " + err.Error()
		return
	}
	a.focusGroupRow(name)
	a.status = ""
}

func (a *App) moveServer(srv *store.Server, delta int) {
	var ids []int64
	pos := -1
	for _, r := range a.rows {
		if r.Kind == RowKindServer && r.Server.GroupName == srv.GroupName {
			if r.Server.ID == srv.ID {
				pos = len(ids)
			}
			ids = append(ids, r.Server.ID)
		}
	}
	if pos < 0 {
		return
	}
	target := pos + delta
	if target < 0 || target >= len(ids) {
		if delta < 0 {
			a.status = "服务器已在组内最前"
		} else {
			a.status = "服务器已在组内最后"
		}
		return
	}
	ids[pos], ids[target] = ids[target], ids[pos]
	if err := a.db.SetServerOrder(ids); err != nil {
		a.status = "调整服务器顺序失败: " + err.Error()
		return
	}
	if err := a.reload(); err != nil {
		a.status = "刷新列表失败: " + err.Error()
		return
	}
	a.focusServerRow(srv.ID)
	a.status = ""
}

func (a *App) focusGroupRow(name string) {
	for i, r := range a.rows {
		if r.Kind == RowKindGroup && r.Group.Name == name {
			a.cursor = i
			a.ensureCursorVisible()
			return
		}
	}
}

func (a *App) focusServerRow(id int64) {
	for i, r := range a.rows {
		if r.Kind == RowKindServer && r.Server.ID == id {
			a.cursor = i
			a.ensureCursorVisible()
			return
		}
	}
}

func (a *App) ensureCursorVisible() {
	a.cursor = ClampCursor(a.cursor, len(a.rows))
	height := a.visibleHeight()
	a.offset = EnsureVisible(a.cursor, a.offset, height)
	a.offset = ClampOffset(a.offset, len(a.rows), height)
}

func (a *App) toggleGroup(groupName string) {
	if a.filter != "" {
		a.status = "过滤状态下组保持展开，清空过滤后可折叠"
		return
	}
	a.setGroupCollapsed(groupName, !a.collapsed[groupName])
}

func (a *App) setGroupCollapsed(groupName string, collapse bool) {
	if a.filter != "" {
		a.status = "过滤状态下组保持展开，清空过滤后可折叠"
		return
	}
	if a.collapsed[groupName] == collapse {
		return
	}
	a.collapsed[groupName] = collapse
	a.saveCollapsed()
	a.rebuild()
	// 折叠/展开后把光标定位到该组行，避免指向被隐藏的服务器行。
	for i, r := range a.rows {
		if r.Kind == RowKindGroup && r.Group.Name == groupName {
			a.cursor = i
			break
		}
	}
	a.cursor = ClampCursor(a.cursor, len(a.rows))
	height := a.visibleHeight()
	a.offset = EnsureVisible(a.cursor, a.offset, height)
	a.offset = ClampOffset(a.offset, len(a.rows), height)
	a.status = ""
}

func renameInputWidth(width int) int {
	w := width - 20
	if w < 10 {
		w = 10
	}
	if w > 60 {
		w = 60
	}
	return w
}

func (a *App) openRenameGroup(name string) {
	if name == "" {
		a.status = "未分组不能重命名"
		return
	}
	if a.filter != "" {
		a.status = "过滤状态下不能重命名分组，请先清空过滤"
		return
	}
	a.renameTarget = name
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetWidth(renameInputWidth(a.width))
	ti.SetValue(name)
	ti.CharLimit = store.MaxGroupLen
	a.renameInput = ti
	a.renameErr = ""
	_ = a.renameInput.Focus()
	a.mode = modeRenameGroup
	a.status = ""
}

func (a *App) updateRenameGroup(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return a, tea.Quit
	case "esc":
		a.mode = modeList
		a.renameTarget = ""
		a.renameErr = ""
		a.status = "已取消"
		return a, nil
	case "enter":
		newName := strings.TrimSpace(a.renameInput.Value())
		if newName == "" {
			a.renameErr = "分组名不能为空"
			return a, nil
		}
		oldName := a.renameTarget
		if newName == oldName {
			a.mode = modeList
			a.renameTarget = ""
			a.renameErr = ""
			a.status = ""
			return a, nil
		}
		if utf8.RuneCountInString(newName) > store.MaxGroupLen {
			a.renameErr = fmt.Sprintf("分组名不能超过 %d 个字符", store.MaxGroupLen)
			return a, nil
		}
		// 记录重命名前目标分组是否存在及其实际名称（大小写不敏感合并）。
		targetName := newName
		targetExists := false
		for _, s := range a.servers {
			if s.GroupName == "" {
				continue
			}
			if strings.EqualFold(s.GroupName, newName) && !strings.EqualFold(s.GroupName, oldName) {
				targetName = s.GroupName
				targetExists = true
				break
			}
		}
		if _, err := a.db.RenameGroup(oldName, newName); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				a.renameErr = "分组已不存在"
			} else {
				a.renameErr = err.Error()
			}
			return a, nil
		}
		// 迁移折叠状态：改名到新分组时随旧组状态走；合并到已有分组时沿用目标组状态。
		if !targetExists {
			if v, ok := a.collapsed[oldName]; ok {
				a.collapsed[targetName] = v
			}
		}
		delete(a.collapsed, oldName)
		a.mode = modeList
		a.renameTarget = ""
		a.renameErr = ""
		if err := a.reload(); err != nil {
			a.status = "刷新列表失败: " + err.Error()
			return a, nil
		}
		a.focusGroupRow(targetName)
		a.status = fmt.Sprintf("已重命名分组: %s -> %s", oldName, targetName)
		return a, nil
	}
	a.renameErr = ""
	var cmd tea.Cmd
	a.renameInput, cmd = a.renameInput.Update(msg)
	return a, cmd
}

func (a *App) updateSearch(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return a, tea.Quit
	case "enter":
		a.mode = modeList
		a.status = ""
	case "esc":
		a.filter = ""
		a.mode = modeList
		a.status = ""
		a.rebuild()
	case "backspace":
		if a.filter != "" {
			runes := []rune(a.filter)
			a.filter = string(runes[:len(runes)-1])
			a.rebuild()
		}
	default:
		if msg.Mod != 0 {
			return a, nil
		}
		switch {
		case msg.Code == tea.KeySpace:
			a.filter += " "
			a.rebuild()
		case msg.Text != "":
			a.filter += msg.Text
			a.rebuild()
		}
	}
	return a, nil
}

func (a *App) groupNames() []string {
	seen := make(map[string]bool)
	var names []string
	for _, s := range a.servers {
		if s.GroupName != "" && !seen[s.GroupName] {
			seen[s.GroupName] = true
			names = append(names, s.GroupName)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		li, lj := strings.ToLower(names[i]), strings.ToLower(names[j])
		if li != lj {
			return li < lj
		}
		return names[i] < names[j]
	})
	return names
}

func (a *App) openForm(existing *store.Server) {
	a.form = newForm(existing, a.groupNames(), a.width)
	a.mode = modeForm
	a.status = ""
}

func (a *App) updateForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return a, tea.Quit
	}
	submitted, cancelled, cmd := a.form.Update(msg)
	if cancelled {
		a.form = nil
		a.mode = modeList
		a.status = "已取消"
		return a, nil
	}
	if submitted {
		if err := a.saveForm(); err != nil {
			a.form.errMsg = err.Error()
			return a, nil
		}
		return a, cmd
	}
	return a, cmd
}

func (a *App) saveForm() error {
	f := a.form
	vals, err := f.Values()
	if err != nil {
		return err
	}

	var passwordBlob []byte
	if vals.Password != "" {
		key, err := crypto.LoadOrCreateMasterKey()
		if err != nil {
			return err
		}
		cipher, err := crypto.New(key)
		if err != nil {
			return err
		}
		passwordBlob, err = cipher.Encrypt(vals.Password)
		if err != nil {
			return fmt.Errorf("加密密码失败: %w", err)
		}
	} else if f.editing != nil {
		passwordBlob = f.editing.Password
	}

	srv := &store.Server{
		Name:      vals.Name,
		GroupName: vals.Group,
		Host:      vals.Host,
		Port:      vals.Port,
		Username:  vals.Username,
		Password:  passwordBlob,
		Identity:  vals.Identity,
		Note:      vals.Note,
	}
	if f.editing != nil {
		srv.ID = f.editing.ID
		err = a.db.UpdateServer(srv)
	} else {
		err = a.db.CreateServer(srv)
	}
	if err != nil {
		switch {
		case errors.Is(err, store.ErrDuplicateName):
			return fmt.Errorf("服务器名称 %q 已存在", vals.Name)
		case errors.Is(err, store.ErrNotFound):
			return errors.New("服务器记录已不存在，请返回列表后重试")
		default:
			return err
		}
	}
	if err := a.reload(); err != nil {
		return fmt.Errorf("刷新列表失败: %w", err)
	}
	action := "已添加"
	if f.editing != nil {
		action = "已保存"
	}
	a.form = nil
	a.mode = modeList
	a.status = fmt.Sprintf("%s服务器: %s", action, vals.Name)
	return nil
}

func (a *App) updateDeleteConfirm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return a, tea.Quit
	case "y", "Y", "enter":
		if target := a.deleteTarget; target != nil {
			if err := a.db.DeleteServerByName(target.Name); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					a.status = fmt.Sprintf("服务器 %q 已不存在", target.Name)
				} else {
					a.status = "删除失败: " + err.Error()
				}
			} else {
				a.status = "已删除服务器: " + target.Name
			}
			_ = a.reload()
		}
		a.deleteTarget = nil
		a.mode = modeList
	case "n", "N", "esc":
		a.deleteTarget = nil
		a.mode = modeList
		a.status = "已取消删除"
	}
	return a, nil
}

// Result 是列表页退出时的动作：登录会话或打开文件管理器。
type Result struct {
	Login *store.Server
	Files *store.Server
}

// Run 启动 TUI 列表；用户选择服务器回车登录或按 f 打开文件管理器时返回动作，正常退出返回零值。
func Run(db *store.DB) (Result, error) {
	app, err := New(db)
	if err != nil {
		return Result{}, err
	}
	program := tea.NewProgram(app)
	final, err := program.Run()
	if err != nil {
		return Result{}, fmt.Errorf("TUI 运行失败: %w", err)
	}
	if m, ok := final.(*App); ok {
		return Result{Login: m.selected, Files: m.filesReq}, nil
	}
	return Result{}, nil
}
