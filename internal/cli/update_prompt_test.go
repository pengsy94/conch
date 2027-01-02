package cli

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestUpgradePromptToggleAndEnter(t *testing.T) {
	p := newUpgradePrompt()
	if !p.yes {
		t.Fatal("默认应选中 y")
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if p.yes {
		t.Fatal("按右应切到 n")
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if !p.yes {
		t.Fatal("按下应切回 y")
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if p.yes {
		t.Fatal("按左应切到 n")
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if !p.yes {
		t.Fatal("按上应切回 y")
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter 应退出程序")
	}
	if p.canceled || p.yes {
		t.Fatalf("Enter 应确认当前选择 n: yes=%v canceled=%v", p.yes, p.canceled)
	}
	view := ansi.Strip(p.View().Content)
	if !strings.Contains(view, "y") || !strings.Contains(view, "n") {
		t.Fatalf("视图应展示 y / n 选项: %q", view)
	}
}

func TestUpgradePromptEscCancels(t *testing.T) {
	p := newUpgradePrompt()
	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("Esc 应退出程序")
	}
	if !p.canceled {
		t.Fatal("Esc 应标记取消")
	}
}
