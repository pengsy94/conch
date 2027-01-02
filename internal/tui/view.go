package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"
)

var (
	styleTitle       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75"))
	styleMuted       = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleDim         = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	styleHeader      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245"))
	styleGroupIcon   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("114"))
	styleGroupName   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("114"))
	styleGroupCount  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleCursorBar   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75")).Background(lipgloss.Color("236"))
	styleRowCursor   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Background(lipgloss.Color("236"))
	styleCursor      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("24"))
	styleCursorGroup = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("114")).Background(lipgloss.Color("237"))
	styleFilter      = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	styleSearch      = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	styleStatus      = lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Background(lipgloss.Color("235"))
	styleError       = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	styleFocus       = lipgloss.NewStyle().Foreground(lipgloss.Color("75")).Bold(true)
	styleDialog      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)

	styleCellName = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("252"))
	styleCellHost = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	styleCellUser = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleCellNote = lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
)

// fullscreenView 构造全屏 + 鼠标滚轮模式的 tea.View。
func fullscreenView(content string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// View 渲染当前界面。
func (a *App) View() tea.View {
	switch a.mode {
	case modeForm:
		return fullscreenView(a.viewForm())
	case modeConfirmDelete:
		return fullscreenView(a.viewDeleteConfirm())
	case modeRenameGroup:
		return fullscreenView(a.viewRenameGroup())
	default:
		return fullscreenView(a.viewList())
	}
}

type colLayout struct {
	showNote bool
	nameW    int
	hostW    int
	userW    int
	noteW    int
}

const (
	portColWidth = 5
	pwdColWidth  = 6
	// listPrefixWidth = 光标标记(2) + 服务器行缩进(4)，表头与服务器列按此对齐。
	listPrefixWidth = 6
	serverIndent    = "    "
)

func newColLayout(width int) colLayout {
	var l colLayout
	const prefix = listPrefixWidth
	if width >= 72 {
		l.showNote = true
		// 6 列 → 5 个两空格分隔
		rem := width - prefix - 10 - portColWidth - pwdColWidth
		if rem < 15 {
			rem = 15
		}
		noteW := rem * 22 / 100
		if noteW < 6 {
			noteW = 6
		}
		if noteW > 20 {
			noteW = 20
		}
		rest := rem - noteW
		if rest < 9 {
			rest = 9
		}
		l.noteW = noteW
		l.nameW = rest * 38 / 100
		if l.nameW < 3 {
			l.nameW = 3
		}
		l.hostW = rest * 36 / 100
		if l.hostW < 3 {
			l.hostW = 3
		}
		l.userW = rest - l.nameW - l.hostW
		if l.userW < 3 {
			l.userW = 3
			l.nameW = rest - l.hostW - l.userW
			if l.nameW < 3 {
				l.nameW = 3
			}
		}
		return l
	}
	// 窄屏：隐藏备注列，5 列 → 4 个两空格分隔
	rem := width - prefix - 8 - portColWidth - pwdColWidth
	if rem < 9 {
		rem = 9
	}
	l.nameW = rem * 42 / 100
	if l.nameW < 3 {
		l.nameW = 3
	}
	l.hostW = rem * 34 / 100
	if l.hostW < 3 {
		l.hostW = 3
	}
	l.userW = rem - l.nameW - l.hostW
	if l.userW < 3 {
		l.userW = 3
	}
	return l
}

func (a *App) viewList() string {
	width := a.width
	if width <= 0 {
		width = 80
	}
	height := a.height
	if height <= 0 {
		height = 24
	}
	layout := newColLayout(width)

	lines := make([]string, 0, height)
	serverCount := len(a.servers)
	if a.filter != "" {
		serverCount = 0
		for _, r := range a.rows {
			if r.Kind == RowKindServer {
				serverCount++
			}
		}
	}
	left := " conch · 海螺"
	right := fmt.Sprintf("%d 台服务器 · %d 个分组 ", serverCount, countGroups(a.rows))
	gap := width - runewidth.StringWidth(left) - runewidth.StringWidth(right)
	if gap >= 1 {
		lines = append(lines, styleTitle.Render(left)+strings.Repeat(" ", gap)+styleMuted.Render(right))
	} else {
		lines = append(lines, styleTitle.Render(fitDisplay(left+" "+right, width)))
	}
	lines = append(lines, styleHeader.Render(fitDisplay(a.columnHeader(layout), width)))

	switch {
	case a.mode == modeSearch:
		lines = append(lines, styleSearch.Render(fitDisplay("/ "+a.filter+"█", width)))
	case a.filter != "":
		lines = append(lines, styleFilter.Render(fitDisplay(fmt.Sprintf("过滤: %s（Esc 清空）", a.filter), width)))
	default:
		lines = append(lines, styleDim.Render(strings.Repeat("─", width)))
	}

	listHeight := a.visibleHeight()
	rendered := 0
	if len(a.rows) == 0 {
		placeholder := "  暂无服务器，按 a 新增"
		if a.filter != "" || a.mode == modeSearch {
			placeholder = "  无匹配"
		}
		lines = append(lines, styleMuted.Render(fitDisplay(placeholder, width)))
		rendered = 1
	} else {
		end := a.offset + listHeight
		if end > len(a.rows) {
			end = len(a.rows)
		}
		for i := a.offset; i < end; i++ {
			lines = append(lines, a.renderRow(i, layout, width))
			rendered++
		}
	}
	for rendered < listHeight {
		lines = append(lines, "")
		rendered++
	}

	footer := a.footerText()
	lines = append(lines, styleStatus.Render(padDisplay(footer, width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func countGroups(rows []Row) int {
	n := 0
	for _, r := range rows {
		if r.Kind == RowKindGroup {
			n++
		}
	}
	return n
}

func (a *App) columnHeader(layout colLayout) string {
	cols := []string{
		padDisplay("名称", layout.nameW),
		padDisplay("主机", layout.hostW),
		padDisplay("端口", portColWidth),
		padDisplay("用户名", layout.userW),
		padDisplay("密码", pwdColWidth),
	}
	line := strings.Repeat(" ", listPrefixWidth) + strings.Join(cols, "  ")
	if layout.showNote {
		line += "  " + padDisplay("备注", layout.noteW)
	}
	return line
}

func (a *App) renderRow(index int, layout colLayout, width int) string {
	row := a.rows[index]
	selected := index == a.cursor
	if row.Kind == RowKindGroup {
		return renderGroupRow(row, selected, width)
	}
	return renderServerRow(row, layout, selected, width)
}

func renderGroupRow(row Row, selected bool, width int) string {
	icon := "▾"
	if row.Group.Collapsed {
		icon = "▸"
	}
	name := displayGroup(row.Group.Name)
	name = sanitizeCell(name)
	count := fmt.Sprintf("  %d", row.Group.Count)
	if selected {
		plain := fitDisplay("▍ "+icon+" "+name+count, width)
		return styleCursorGroup.Render(padDisplay(plain, width))
	}
	avail := width - 4
	if avail < 0 {
		avail = 0
	}
	count = truncateDisplay(count, avail)
	nameMax := avail - runewidth.StringWidth(count)
	name = truncateDisplay(name, nameMax)
	if width < 4 {
		return fitDisplay("  "+icon+" "+name+count, width)
	}
	return "  " + styleGroupIcon.Render(icon) + " " +
		styleGroupName.Render(name) + styleGroupCount.Render(count)
}

func renderServerRow(row Row, layout colLayout, selected bool, width int) string {
	s := row.Server
	password := "******"
	name := sanitizeCell(s.Name)
	host := sanitizeCell(s.Host)
	user := sanitizeCell(s.Username)
	note := sanitizeCell(s.Note)

	nameCell := padDisplay(name, layout.nameW)
	hostCell := padDisplay(host, layout.hostW)
	portCell := padDisplay(strconv.Itoa(s.Port), portColWidth)
	userCell := padDisplay(user, layout.userW)
	pwdCell := padDisplay(password, pwdColWidth)

	if selected {
		body := serverIndent + strings.Join([]string{nameCell, hostCell, portCell, userCell, pwdCell}, "  ")
		if layout.showNote {
			body += "  " + padDisplay(note, layout.noteW)
		}
		bodyW := width - 2
		if bodyW < 0 {
			bodyW = 0
		}
		body = padDisplay(fitDisplay(body, bodyW), bodyW)
		return styleCursorBar.Render("▍ ") + styleRowCursor.Render(body)
	}

	styled := []string{
		styleCellName.Render(nameCell),
		styleCellHost.Render(hostCell),
		styleMuted.Render(portCell),
		styleCellUser.Render(userCell),
		styleMuted.Render(pwdCell),
	}
	unstyled := "  " + serverIndent + strings.Join([]string{nameCell, hostCell, portCell, userCell, pwdCell}, "  ")
	if layout.showNote {
		styled = append(styled, styleCellNote.Render(padDisplay(note, layout.noteW)))
		unstyled += "  " + padDisplay(note, layout.noteW)
	}
	if runewidth.StringWidth(unstyled) > width {
		return fitDisplay(unstyled, width)
	}
	return "  " + serverIndent + strings.Join(styled, "  ")
}

func (a *App) footerText() string {
	if a.status != "" {
		return " " + a.status
	}
	if a.mode == modeSearch {
		return " 输入关键字实时过滤 · Enter 确认 · Esc 清空并退出"
	}
	if row, ok := a.currentRow(); ok {
		if row.Kind == RowKindGroup {
			return " Space/Enter 折叠 · ←→ 折叠/展开 · J/K 调序 · e 重命名 · a 新增 · / 搜索 · q 退出"
		}
		return " Enter 登录 · e 编辑 · d 删除 · Space 折叠组 · J/K 调整顺序 · a 新增 · / 搜索 · q 退出"
	}
	return " a 新增 · / 搜索 · q 退出"
}

func (a *App) viewForm() string {
	width := a.width
	if width <= 0 {
		width = 80
	}
	height := a.height
	if height <= 0 {
		height = 24
	}
	f := a.form

	title := "新增服务器"
	if f.editing != nil {
		title = "编辑服务器: " + f.editing.Name
	}
	lines := []string{styleTitle.Render(fitDisplay(title, width)), ""}

	for i := range f.inputs {
		label := padDisplay(formLabels[i], 10)
		mark := "  "
		if formField(i) == f.focus {
			mark = "> "
			lines = append(lines, styleFocus.Render(mark)+label+" "+f.inputs[i].View())
		} else {
			lines = append(lines, mark+label+" "+f.inputs[i].View())
		}
	}

	hint := "尚无已有分组；可直接输入新分组名"
	if len(f.groups) > 0 {
		hint = "已有分组: " + strings.Join(f.groups, " / ")
	}
	lines = append(lines, "", styleMuted.Render(fitDisplay(hint, width)))
	if f.errMsg != "" {
		lines = append(lines, styleError.Render(fitDisplay("错误: "+f.errMsg, width)))
	}
	lines = append(lines, styleMuted.Render(fitDisplay(" Tab/↑↓ 切换字段 · Enter 保存 · Esc 取消", width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (a *App) viewRenameGroup() string {
	width := a.width
	if width <= 0 {
		width = 80
	}
	height := a.height
	if height <= 0 {
		height = 24
	}
	lines := []string{
		styleTitle.Render(fitDisplay("重命名分组: "+a.renameTarget, width)),
		"",
	}
	label := padDisplay("新分组名", 10)
	lines = append(lines, styleFocus.Render("> ")+label+" "+a.renameInput.View())

	hint := "尚无已有分组"
	if names := a.groupNames(); len(names) > 0 {
		hint = "已有分组: " + strings.Join(names, " / ") + "（改名到已有分组将合并）"
	}
	lines = append(lines, "", styleMuted.Render(fitDisplay(hint, width)))
	if a.renameErr != "" {
		lines = append(lines, styleError.Render(fitDisplay("错误: "+a.renameErr, width)))
	}
	lines = append(lines, styleMuted.Render(fitDisplay(" Enter 保存 · Esc 取消", width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (a *App) viewDeleteConfirm() string {
	target := a.deleteTarget
	if target == nil {
		return ""
	}
	var body strings.Builder
	fmt.Fprintf(&body, "确认删除服务器 %q 吗？\n\n", target.Name)
	fmt.Fprintf(&body, "分组: %s\n主机: %s:%d\n用户名: %s\n\n",
		displayGroup(target.GroupName), target.Host, target.Port, target.Username)
	body.WriteString("该操作不可恢复。\n\n[y/Enter] 确认删除    [n/Esc] 取消")
	return styleDialog.Render(body.String())
}

func displayGroup(name string) string {
	if name == "" {
		return "未分组"
	}
	return name
}

func sanitizeCell(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case r < 0x20:
			return -1
		default:
			return r
		}
	}, s)
}

// truncateDisplay 按显示宽度截断，保证不劈坏 UTF-8 多字节字符。
func truncateDisplay(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxWidth {
		return s
	}
	ellipsis := "…"
	ellWidth := runewidth.StringWidth(ellipsis)
	if ellWidth > maxWidth || ellWidth <= 0 {
		ellipsis = "."
		ellWidth = 1
	}
	if maxWidth <= ellWidth {
		return ellipsis
	}
	var b strings.Builder
	used := 0
	limit := maxWidth - ellWidth
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if rw < 0 {
			rw = 0
		}
		if used+rw > limit {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	b.WriteString(ellipsis)
	return b.String()
}

func fitDisplay(s string, width int) string {
	return truncateDisplay(s, width)
}

func padDisplay(s string, width int) string {
	t := truncateDisplay(s, width)
	pad := width - runewidth.StringWidth(t)
	if pad > 0 {
		t += strings.Repeat(" ", pad)
	}
	return t
}
