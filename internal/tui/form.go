package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"conch/internal/store"
)

type formField int

const (
	fieldName formField = iota
	fieldGroup
	fieldHost
	fieldPort
	fieldUsername
	fieldPassword
	fieldIdentity
	fieldNote
	fieldCount
)

var formLabels = [...]string{"名称", "分组", "主机", "端口", "用户名", "密码", "私钥路径", "备注"}

// Form 是新增/编辑服务器表单。
type Form struct {
	inputs  [fieldCount]textinput.Model
	focus   formField
	editing *store.Server // nil 表示新增
	groups  []string      // 已有分组，用于界面提示
	errMsg  string
	width   int
}

// FormValues 是校验并 trim 后的表单值。
type FormValues struct {
	Name     string
	Group    string
	Host     string
	Port     int
	Username string
	Password string
	Identity string
	Note     string
}

func newForm(existing *store.Server, groups []string, width int) *Form {
	f := &Form{editing: existing, groups: groups, width: width}

	limits := [fieldCount]int{
		store.MaxNameLen, store.MaxGroupLen, store.MaxHostLen, 5,
		store.MaxUsernameLen, 256, store.MaxIdentityLen, store.MaxNoteLen,
	}
	for i := range f.inputs {
		f.inputs[i] = textinput.New()
		f.inputs[i].Prompt = ""
	}

	f.inputs[fieldName].Placeholder = "必填"
	f.inputs[fieldGroup].Placeholder = "留空为未分组"
	f.inputs[fieldHost].Placeholder = "必填，如 1.2.3.4"
	f.inputs[fieldPort].Placeholder = "22"
	f.inputs[fieldUsername].Placeholder = "必填"
	f.inputs[fieldPassword].EchoMode = textinput.EchoPassword
	f.inputs[fieldPassword].EchoCharacter = '•'
	f.inputs[fieldIdentity].Placeholder = "可选，如 ~/.ssh/id_ed25519"
	f.inputs[fieldNote].Placeholder = "可选"

	if existing != nil {
		// 先在无 CharLimit 限制时填充，避免已有超长记录被输入框静默截断。
		f.inputs[fieldName].SetValue(existing.Name)
		f.inputs[fieldGroup].SetValue(existing.GroupName)
		f.inputs[fieldHost].SetValue(existing.Host)
		f.inputs[fieldPort].SetValue(strconv.Itoa(existing.Port))
		f.inputs[fieldUsername].SetValue(existing.Username)
		f.inputs[fieldPassword].Placeholder = "留空表示不修改"
		f.inputs[fieldIdentity].SetValue(existing.Identity)
		f.inputs[fieldNote].SetValue(existing.Note)
	} else {
		f.inputs[fieldPort].SetValue("22")
		f.inputs[fieldPassword].Placeholder = "输入密码（不回显，可留空）"
	}
	for i := range f.inputs {
		f.inputs[i].CharLimit = limits[i]
	}

	f.setWidth(width)
	f.inputs[f.focus].Focus()
	return f
}

func (f *Form) setWidth(width int) {
	f.width = width
	w := width - 16
	if w < 10 {
		w = 10
	}
	if w > 80 {
		w = 80
	}
	for i := range f.inputs {
		f.inputs[i].Width = w
	}
}

func (f *Form) moveFocus(delta int) tea.Cmd {
	f.inputs[f.focus].Blur()
	n := int(fieldCount)
	f.focus = formField((int(f.focus) + delta + n) % n)
	return f.inputs[f.focus].Focus()
}

// Update 处理按键；返回是否提交、是否取消以及 textinput 产生的命令。
func (f *Form) Update(msg tea.KeyMsg) (submitted, cancelled bool, cmd tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		return false, true, nil
	case tea.KeyTab, tea.KeyDown:
		return false, false, f.moveFocus(1)
	case tea.KeyShiftTab, tea.KeyUp:
		return false, false, f.moveFocus(-1)
	case tea.KeyEnter:
		return true, false, nil
	}
	f.errMsg = ""
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	return false, false, cmd
}

// Forward 把非按键消息（如光标闪烁）转发给当前字段。
func (f *Form) Forward(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	return cmd
}

// Values 返回 trim 并校验后的表单值。
func (f *Form) Values() (FormValues, error) {
	v := FormValues{
		Name:     strings.TrimSpace(f.inputs[fieldName].Value()),
		Group:    strings.TrimSpace(f.inputs[fieldGroup].Value()),
		Host:     strings.TrimSpace(f.inputs[fieldHost].Value()),
		Username: strings.TrimSpace(f.inputs[fieldUsername].Value()),
		Password: f.inputs[fieldPassword].Value(),
		Identity: strings.TrimSpace(f.inputs[fieldIdentity].Value()),
		Note:     strings.TrimSpace(f.inputs[fieldNote].Value()),
	}
	if v.Name == "" {
		return v, errors.New("名称不能为空")
	}
	if v.Host == "" {
		return v, errors.New("主机地址不能为空")
	}
	if v.Username == "" {
		return v, errors.New("用户名不能为空")
	}
	portStr := strings.TrimSpace(f.inputs[fieldPort].Value())
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return v, fmt.Errorf("端口必须是 1–65535 之间的整数")
	}
	v.Port = port
	if utf8.RuneCountInString(v.Group) > store.MaxGroupLen {
		return v, fmt.Errorf("分组名不能超过 %d 个字符", store.MaxGroupLen)
	}
	return v, nil
}
