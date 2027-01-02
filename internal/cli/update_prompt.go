package cli

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var (
	promptActive  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("24"))
	promptPassive = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
)

type upgradePrompt struct {
	yes      bool
	canceled bool
}

func newUpgradePrompt() *upgradePrompt {
	return &upgradePrompt{yes: true}
}

func (m *upgradePrompt) Init() tea.Cmd { return nil }

func (m *upgradePrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "left", "right", "up", "down", "h", "l", "k", "j", "tab", "shift+tab":
		m.yes = !m.yes
	case "enter":
		return m, tea.Quit
	case "esc", "ctrl+c":
		m.canceled = true
		return m, tea.Quit
	}
	return m, nil
}

func (m *upgradePrompt) View() tea.View {
	yes, no := promptPassive.Render(" y "), promptPassive.Render(" n ")
	if m.yes {
		yes = promptActive.Render(" y ")
	} else {
		no = promptActive.Render(" n ")
	}
	return tea.NewView(fmt.Sprintf("是否现在升级？  %s  %s   （←/→ 或 ↑/↓ 选择，Enter 确认）", yes, no))
}

// runUpgradePrompt 交互式选择是否升级：方向键在 y/n 间切换，Enter 确认，Esc 取消。
func runUpgradePrompt() (bool, error) {
	p := newUpgradePrompt()
	if _, err := tea.NewProgram(p).Run(); err != nil {
		return false, err
	}
	return p.yes && !p.canceled, nil
}
