// Package term 抽象本地终端操作（raw 模式、尺寸、密码读取、窗口尺寸变化监听）。
package term

import "golang.org/x/term"

// State 是 MakeRaw 返回的终端原始状态。
type State = term.State

func IsTerminal(fd int) bool { return term.IsTerminal(fd) }

func MakeRaw(fd int) (*State, error) { return term.MakeRaw(fd) }

func Restore(fd int, state *State) error { return term.Restore(fd, state) }

func GetSize(fd int) (width, height int, err error) { return term.GetSize(fd) }

func ReadPassword(fd int) ([]byte, error) { return term.ReadPassword(fd) }
