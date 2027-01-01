package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	sftpx "conch/internal/sftp"
	"conch/internal/store"
)

var (
	stylePaneActive         = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("24"))
	stylePaneInactive       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	stylePaneCursorInactive = lipgloss.NewStyle().Bold(true).Underline(true)
	styleQueue              = lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Background(lipgloss.Color("236"))
)

type fileEntry struct {
	name      string
	size      int64
	isDir     bool
	isSymlink bool
}

type pane struct {
	path    string
	entries []fileEntry
	cursor  int
	offset  int
	marks   map[string]bool
}

type transferKind int

const (
	kindUpload transferKind = iota
	kindDownload
)

func (k transferKind) String() string {
	if k == kindDownload {
		return "下载"
	}
	return "上传"
}

const maxConcurrentTransfers = 3

type queuedJob struct {
	kind       transferKind
	display    string
	localPath  string
	remotePath string
	recursive  bool
	resume     bool
	ctx        context.Context
	cancel     context.CancelFunc
	done       int64
	total      int64
}

type filePromptKind int

const (
	promptNone filePromptKind = iota
	promptNewDir
	promptRename
)

type filePrompt struct {
	kind       filePromptKind
	paneIdx    int
	targetName string
	input      textinput.Model
	errMsg     string
}

type deleteConfirm struct {
	paneIdx int
	names   []string
}

type transferEventKind int

const (
	eventProgress transferEventKind = iota
	eventDone
	eventFailed
)

type transferEvent struct {
	job   *queuedJob
	kind  transferEventKind
	done  int64
	total int64
	err   error
}

type transferEventMsg struct {
	event transferEvent
}

type confirmState struct {
	jobs      []*queuedJob
	conflicts []string
}

// FileModel 是 TUI 双栏文件管理器（左本地 / 右远程）与传输队列模型。
type FileModel struct {
	srv *store.Server
	sc  *sftpx.Client

	width  int
	height int

	left   *pane
	right  *pane
	active int

	status        string
	confirm       *confirmState
	prompt        *filePrompt
	deleteConfirm *deleteConfirm
	queue         []*queuedJob
	running       []*queuedJob
	waiting       bool
	events        chan transferEvent
	done          int
	failed        int
	canceled      int
}

// NewFileModel 创建文件管理器模型，加载初始本地/远程目录。
func NewFileModel(srv *store.Server, sc *sftpx.Client) (*FileModel, error) {
	localDir, err := os.Getwd()
	if err != nil {
		localDir = "."
	}
	remoteDir, err := sc.Getwd()
	if err != nil {
		return nil, fmt.Errorf("获取远程工作目录失败: %w", err)
	}
	fm := &FileModel{
		srv:    srv,
		sc:     sc,
		width:  80,
		height: 24,
		left:   &pane{path: localDir, marks: make(map[string]bool)},
		right:  &pane{path: path.Clean(remoteDir), marks: make(map[string]bool)},
		events: make(chan transferEvent, 64),
	}
	if err := fm.loadPane(0, false); err != nil {
		return nil, err
	}
	if err := fm.loadPane(1, false); err != nil {
		return nil, err
	}
	return fm, nil
}

// RunFiles 启动文件管理器 TUI，返回时关闭 alt screen。
func RunFiles(srv *store.Server, sc *sftpx.Client) error {
	fm, err := NewFileModel(srv, sc)
	if err != nil {
		return err
	}
	program := tea.NewProgram(fm)
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("文件管理器运行失败: %w", err)
	}
	return nil
}

func sortFileEntries(entries []fileEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		ei, ej := entries[i], entries[j]
		if ei.isDir != ej.isDir {
			return ei.isDir
		}
		ni, nj := strings.ToLower(ei.name), strings.ToLower(ej.name)
		if ni != nj {
			return ni < nj
		}
		return ei.name < ej.name
	})
}

func formatSize(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(n)
	idx := -1
	for value >= 1024 && idx < len(units)-1 {
		value /= 1024
		idx++
	}
	return fmt.Sprintf("%.1f %s", value, units[idx])
}

func listLocal(dir string) ([]fileEntry, error) {
	descs, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取本地目录 %s 失败: %w", dir, err)
	}
	entries := make([]fileEntry, 0, len(descs))
	for _, d := range descs {
		info, err := d.Info()
		if err != nil {
			continue
		}
		isSymlink := d.Type()&os.ModeSymlink != 0
		entries = append(entries, fileEntry{
			name:      d.Name(),
			size:      info.Size(),
			isDir:     d.IsDir() && !isSymlink,
			isSymlink: isSymlink,
		})
	}
	sortFileEntries(entries)
	return entries, nil
}

func listRemote(sc *sftpx.Client, dir string) ([]fileEntry, error) {
	infos, err := sc.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取远程目录 %s 失败: %w", dir, err)
	}
	entries := make([]fileEntry, 0, len(infos))
	for _, info := range infos {
		if info == nil {
			continue
		}
		isSymlink := info.Mode()&os.ModeSymlink != 0
		entries = append(entries, fileEntry{
			name:      info.Name(),
			size:      info.Size(),
			isDir:     info.IsDir() && !isSymlink,
			isSymlink: isSymlink,
		})
	}
	sortFileEntries(entries)
	return entries, nil
}

func (fm *FileModel) listHeight() int {
	h := fm.height
	if h <= 0 {
		h = 24
	}
	h -= 7 // 标题 + 双栏表头 + 3 行运行进度 + 汇总行 + 底部状态栏
	if h < 1 {
		return 1
	}
	return h
}

func (fm *FileModel) pane(idx int) *pane {
	if idx == 0 {
		return fm.left
	}
	return fm.right
}

func (fm *FileModel) loadPane(idx int, keepMarks bool) error {
	p := fm.pane(idx)
	var entries []fileEntry
	var err error
	if idx == 0 {
		entries, err = listLocal(p.path)
	} else {
		entries, err = listRemote(fm.sc, p.path)
	}
	if err != nil {
		return err
	}
	p.entries = entries
	p.cursor = ClampCursor(p.cursor, len(p.entries))
	fm.ensurePaneVisible(idx, p)
	if !keepMarks {
		p.marks = make(map[string]bool)
		return nil
	}
	newMarks := make(map[string]bool)
	for _, e := range p.entries {
		if p.marks[e.name] {
			newMarks[e.name] = true
		}
	}
	p.marks = newMarks
	return nil
}

func (fm *FileModel) ensurePaneVisible(idx int, p *pane) {
	h := fm.listHeight()
	p.cursor = ClampCursor(p.cursor, len(p.entries))
	p.offset = EnsureVisible(p.cursor, p.offset, h)
	p.offset = ClampOffset(p.offset, len(p.entries), h)
}

func (fm *FileModel) changeDir(idx int, newPath string) {
	p := fm.pane(idx)
	oldPath, oldCursor, oldOffset, oldMarks := p.path, p.cursor, p.offset, p.marks
	p.path = newPath
	p.cursor = 0
	p.offset = 0
	p.marks = make(map[string]bool)
	if err := fm.loadPane(idx, false); err != nil {
		p.path, p.cursor, p.offset, p.marks = oldPath, oldCursor, oldOffset, oldMarks
		fm.status = err.Error()
		return
	}
	fm.status = ""
}

func (fm *FileModel) refreshPane(idx int) error {
	p := fm.pane(idx)
	prevMarks := p.marks
	if err := fm.loadPane(idx, true); err != nil {
		p.marks = prevMarks
		return err
	}
	return nil
}

func (fm *FileModel) refreshAfterTransfer() {
	if err := fm.refreshPane(0); err != nil {
		fm.status = err.Error()
		return
	}
	if err := fm.refreshPane(1); err != nil {
		fm.status = err.Error()
	}
}

func (fm *FileModel) hasActiveTransfers() bool {
	return len(fm.running) > 0 || len(fm.queue) > 0
}

func (fm *FileModel) Init() tea.Cmd { return nil }

func (fm *FileModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		fm.width = msg.Width
		fm.height = msg.Height
		if fm.prompt != nil {
			fm.prompt.input.SetWidth(promptInputWidth(msg.Width))
		}
		for idx := 0; idx < 2; idx++ {
			fm.ensurePaneVisible(idx, fm.pane(idx))
		}
		return fm, nil
	case transferEventMsg:
		fm.waiting = false
		return fm.handleTransferEvent(msg.event)
	case tea.MouseWheelMsg:
		if fm.confirm == nil && fm.prompt == nil && fm.deleteConfirm == nil {
			switch msg.Button {
			case tea.MouseWheelUp:
				fm.movePaneCursor(-3)
			case tea.MouseWheelDown:
				fm.movePaneCursor(3)
			}
		}
		return fm, nil
	case tea.KeyPressMsg:
		switch {
		case fm.prompt != nil:
			return fm.updatePrompt(msg)
		case fm.deleteConfirm != nil:
			return fm.updateDeleteConfirm(msg)
		case fm.confirm != nil:
			return fm.updateConfirm(msg)
		default:
			return fm.updateKey(msg)
		}
	}
	if fm.prompt != nil {
		var cmd tea.Cmd
		fm.prompt.input, cmd = fm.prompt.input.Update(msg)
		return fm, cmd
	}
	return fm, nil
}

func (fm *FileModel) updateConfirm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		jobs := fm.confirm.jobs
		fm.confirm = nil
		fm.status = fmt.Sprintf("已加入队列: %d 项", len(jobs))
		return fm, fm.enqueueJobs(jobs)
	case "c", "C":
		jobs := fm.confirm.jobs
		for _, j := range jobs {
			j.resume = true
		}
		fm.confirm = nil
		fm.status = fmt.Sprintf("已加入队列: %d 项（断点续传）", len(jobs))
		return fm, fm.enqueueJobs(jobs)
	case "n", "N", "esc", "ctrl+c":
		fm.confirm = nil
		fm.status = "已取消传输"
	}
	return fm, nil
}

func (fm *FileModel) updateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "q", "ctrl+c":
		if fm.hasActiveTransfers() {
			fm.status = "传输进行中，请等待队列完成"
			return fm, nil
		}
		return fm, tea.Quit
	case "tab", "shift+tab":
		if fm.active == 0 {
			fm.active = 1
		} else {
			fm.active = 0
		}
		fm.status = ""
	case "up", "k":
		fm.movePaneCursor(-1)
	case "down", "j":
		fm.movePaneCursor(1)
	case "pgup":
		fm.movePaneCursor(-fm.listHeight())
	case "pgdown":
		fm.movePaneCursor(fm.listHeight())
	case "home":
		fm.movePaneCursor(-1 << 30)
	case "end":
		fm.movePaneCursor(1 << 30)
	case "enter":
		fm.enterCurrent()
	case "backspace":
		fm.goParent()
	case "space":
		fm.toggleMark()
	case "u":
		return fm, fm.queueTransfer(kindUpload)
	case "d":
		return fm, fm.queueTransfer(kindDownload)
	case "r":
		if err := fm.refreshPane(0); err != nil {
			fm.status = err.Error()
			return fm, nil
		}
		if err := fm.refreshPane(1); err != nil {
			fm.status = err.Error()
			return fm, nil
		}
		fm.status = "已刷新"
	case "x":
		return fm, fm.cancelAllTransfers()
	case "n":
		fm.openPrompt(promptNewDir)
	case "m":
		fm.openRenamePrompt()
	case "D", "delete":
		fm.openDeleteConfirm()
	}
	return fm, nil
}

func promptInputWidth(width int) int {
	w := width - 24
	if w < 10 {
		w = 10
	}
	if w > 60 {
		w = 60
	}
	return w
}

func (fm *FileModel) openPrompt(kind filePromptKind) {
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetWidth(promptInputWidth(fm.width))
	ti.CharLimit = 255
	fm.prompt = &filePrompt{kind: kind, paneIdx: fm.active, input: ti}
	_ = fm.prompt.input.Focus()
	fm.status = ""
}

func (fm *FileModel) openRenamePrompt() {
	e, ok := fm.currentEntry()
	if !ok {
		fm.status = "没有可重命名的项"
		return
	}
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetWidth(promptInputWidth(fm.width))
	ti.SetValue(e.name)
	ti.CharLimit = 255
	fm.prompt = &filePrompt{
		kind:       promptRename,
		paneIdx:    fm.active,
		targetName: e.name,
		input:      ti,
	}
	_ = fm.prompt.input.Focus()
	fm.status = ""
}

func (fm *FileModel) updatePrompt(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := fm.prompt
	switch msg.String() {
	case "ctrl+c", "esc":
		fm.prompt = nil
		fm.status = "已取消"
		return fm, nil
	case "enter":
		name := strings.TrimSpace(p.input.Value())
		if name == "" {
			p.errMsg = "名称不能为空"
			return fm, nil
		}
		if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			p.errMsg = "名称不能包含路径分隔符"
			return fm, nil
		}
		if p.kind == promptRename && name == p.targetName {
			fm.prompt = nil
			fm.status = ""
			return fm, nil
		}
		if err := fm.applyPrompt(p, name); err != nil {
			p.errMsg = err.Error()
			return fm, nil
		}
		fm.prompt = nil
		return fm, nil
	}
	p.errMsg = ""
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return fm, cmd
}

func (fm *FileModel) applyPrompt(p *filePrompt, name string) error {
	pane := fm.pane(p.paneIdx)
	switch p.kind {
	case promptNewDir:
		if p.paneIdx == 0 {
			if err := os.Mkdir(filepath.Join(pane.path, name), 0o755); err != nil {
				return fmt.Errorf("创建本地目录失败: %w", err)
			}
			fm.status = "已创建目录: " + name
		} else {
			if err := fm.sc.Mkdir(path.Join(pane.path, name)); err != nil {
				return err
			}
			fm.status = "已创建远程目录: " + name
		}
	case promptRename:
		oldName := p.targetName
		if p.paneIdx == 0 {
			oldPath := filepath.Join(pane.path, oldName)
			newPath := filepath.Join(pane.path, name)
			if _, err := os.Lstat(newPath); err == nil {
				return fmt.Errorf("目标 %s 已存在", name)
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("检查目标失败: %w", err)
			}
			if err := os.Rename(oldPath, newPath); err != nil {
				return fmt.Errorf("重命名失败: %w", err)
			}
		} else {
			if err := fm.sc.Rename(path.Join(pane.path, oldName), path.Join(pane.path, name)); err != nil {
				return err
			}
		}
		fm.status = fmt.Sprintf("已重命名: %s -> %s", oldName, name)
	default:
		return nil
	}
	if err := fm.refreshPane(p.paneIdx); err != nil {
		return err
	}
	fm.focusPaneEntry(p.paneIdx, name)
	return nil
}

func (fm *FileModel) focusPaneEntry(paneIdx int, name string) {
	p := fm.pane(paneIdx)
	for i, e := range p.entries {
		if e.name == name {
			p.cursor = i
			fm.ensurePaneVisible(paneIdx, p)
			return
		}
	}
}

func (fm *FileModel) openDeleteConfirm() {
	p := fm.pane(fm.active)
	var names []string
	if len(p.marks) > 0 {
		for _, e := range p.entries {
			if p.marks[e.name] {
				names = append(names, e.name)
			}
		}
	} else if e, ok := fm.currentEntry(); ok {
		names = append(names, e.name)
	}
	if len(names) == 0 {
		fm.status = "没有可删除的项"
		return
	}
	fm.deleteConfirm = &deleteConfirm{paneIdx: fm.active, names: names}
	fm.status = ""
}

func (fm *FileModel) updateDeleteConfirm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		dc := fm.deleteConfirm
		fm.deleteConfirm = nil
		p := fm.pane(dc.paneIdx)
		deleted := 0
		var firstErr error
		for _, name := range dc.names {
			if dc.paneIdx == 0 {
				if err := os.RemoveAll(filepath.Join(p.path, name)); err != nil {
					firstErr = fmt.Errorf("删除本地 %s 失败: %w", name, err)
					break
				}
			} else {
				if err := fm.sc.RemoveAll(path.Join(p.path, name)); err != nil {
					firstErr = err
					break
				}
			}
			deleted++
		}
		p.marks = make(map[string]bool)
		if err := fm.refreshPane(dc.paneIdx); err != nil {
			fm.status = err.Error()
			return fm, nil
		}
		if firstErr != nil {
			fm.status = firstErr.Error()
		} else {
			fm.status = fmt.Sprintf("已删除 %d 项", deleted)
		}
	case "n", "N", "esc", "ctrl+c":
		fm.deleteConfirm = nil
		fm.status = "已取消删除"
	}
	return fm, nil
}

func (fm *FileModel) cancelAllTransfers() tea.Cmd {
	if !fm.hasActiveTransfers() {
		fm.status = "没有可取消的传输"
		return nil
	}
	pending := len(fm.queue)
	fm.queue = nil
	fm.canceled += pending
	for _, job := range fm.running {
		if job.cancel != nil {
			job.cancel()
		}
	}
	if len(fm.running) > 0 {
		fm.status = "正在取消传输（已写入的部分文件保留）"
	} else {
		fm.status = fmt.Sprintf("已取消 %d 个排队任务", pending)
	}
	return nil
}

func (fm *FileModel) movePaneCursor(delta int) {
	p := fm.pane(fm.active)
	if len(p.entries) == 0 {
		return
	}
	p.cursor = ClampCursor(p.cursor+delta, len(p.entries))
	fm.ensurePaneVisible(fm.active, p)
	fm.status = ""
}

func (fm *FileModel) currentEntry() (fileEntry, bool) {
	p := fm.pane(fm.active)
	if p.cursor < 0 || p.cursor >= len(p.entries) {
		return fileEntry{}, false
	}
	return p.entries[p.cursor], true
}

func (fm *FileModel) enterCurrent() {
	e, ok := fm.currentEntry()
	if !ok {
		return
	}
	if e.isSymlink {
		fm.status = "不支持进入符号链接: " + e.name
		return
	}
	if !e.isDir {
		fm.status = "按 Space 标记，再按 u 上传 / d 下载"
		return
	}
	p := fm.pane(fm.active)
	if fm.active == 0 {
		fm.changeDir(0, filepath.Join(p.path, e.name))
	} else {
		fm.changeDir(1, path.Join(p.path, e.name))
	}
}

func (fm *FileModel) goParent() {
	p := fm.pane(fm.active)
	var parent string
	if fm.active == 0 {
		parent = filepath.Dir(p.path)
	} else {
		parent = path.Dir(p.path)
	}
	if parent == p.path {
		return
	}
	fm.changeDir(fm.active, parent)
}

func (fm *FileModel) toggleMark() {
	p := fm.pane(fm.active)
	e, ok := fm.currentEntry()
	if !ok {
		return
	}
	if p.marks[e.name] {
		delete(p.marks, e.name)
	} else {
		p.marks[e.name] = true
	}
	if len(p.marks) > 0 {
		fm.status = fmt.Sprintf("已标记 %d 项", len(p.marks))
	} else {
		fm.status = ""
	}
}

func (fm *FileModel) selectedItems(idx int) []fileEntry {
	p := fm.pane(idx)
	var out []fileEntry
	if len(p.marks) > 0 {
		for _, e := range p.entries {
			if p.marks[e.name] {
				out = append(out, e)
			}
		}
		return out
	}
	if p.cursor >= 0 && p.cursor < len(p.entries) {
		out = append(out, p.entries[p.cursor])
	}
	return out
}

func (fm *FileModel) queueTransfer(kind transferKind) tea.Cmd {
	srcIdx, dstIdx := 0, 1
	if kind == kindDownload {
		srcIdx, dstIdx = 1, 0
	}
	items := fm.selectedItems(srcIdx)
	if len(items) == 0 {
		fm.status = "没有可传输的项"
		return nil
	}
	srcDir := fm.pane(srcIdx).path
	dstDir := fm.pane(dstIdx).path

	var jobs []*queuedJob
	for _, e := range items {
		if e.isSymlink {
			continue
		}
		job := &queuedJob{kind: kind, display: e.name, recursive: e.isDir}
		if kind == kindUpload {
			job.localPath = filepath.Join(srcDir, e.name)
			job.remotePath = path.Join(dstDir, e.name)
		} else {
			job.remotePath = path.Join(srcDir, e.name)
			job.localPath = filepath.Join(dstDir, e.name)
		}
		jobs = append(jobs, job)
	}
	if len(jobs) == 0 {
		fm.status = "符号链接不支持传输"
		return nil
	}

	conflicts, err := fm.scanConflicts(jobs)
	if err != nil {
		fm.status = "检查覆盖冲突失败: " + err.Error()
		return nil
	}
	if len(conflicts) > 0 {
		fm.confirm = &confirmState{jobs: jobs, conflicts: conflicts}
		fm.status = ""
		return nil
	}
	fm.status = fmt.Sprintf("已加入队列: %d 项", len(jobs))
	return fm.enqueueJobs(jobs)
}

func (fm *FileModel) scanConflicts(jobs []*queuedJob) ([]string, error) {
	var conflicts []string
	for _, j := range jobs {
		if j.kind == kindUpload {
			if j.recursive {
				items, err := fm.sc.UploadConflicts(j.localPath, j.remotePath)
				if err != nil {
					return nil, err
				}
				conflicts = append(conflicts, items...)
				continue
			}
			info, exists, err := fm.sc.StatRemote(j.remotePath)
			if err != nil {
				return nil, err
			}
			if exists {
				if info.IsDir() {
					return nil, fmt.Errorf("远程目标 %s 是目录，无法覆盖为文件", j.remotePath)
				}
				conflicts = append(conflicts, j.remotePath)
			}
			continue
		}
		if j.recursive {
			items, err := fm.sc.DownloadConflicts(j.remotePath, j.localPath)
			if err != nil {
				return nil, err
			}
			conflicts = append(conflicts, items...)
			continue
		}
		info, err := os.Stat(j.localPath)
		if err == nil {
			if info.IsDir() {
				return nil, fmt.Errorf("本地目标 %s 是目录，无法覆盖为文件", j.localPath)
			}
			conflicts = append(conflicts, j.localPath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return conflicts, nil
}

func jobTargetPath(j *queuedJob) string {
	if j.kind == kindUpload {
		return path.Clean(j.remotePath)
	}
	return filepath.Clean(j.localPath)
}

func jobTargetsConflict(a, b *queuedJob) bool {
	if a.kind != b.kind {
		return false
	}
	pa, pb := jobTargetPath(a), jobTargetPath(b)
	if pa == pb {
		return true
	}
	sep := "/"
	if a.kind == kindDownload {
		sep = string(filepath.Separator)
	}
	if a.recursive && strings.HasPrefix(pb, pa+sep) {
		return true
	}
	if b.recursive && strings.HasPrefix(pa, pb+sep) {
		return true
	}
	return false
}

func (fm *FileModel) enqueueJobs(jobs []*queuedJob) tea.Cmd {
	existing := make([]*queuedJob, 0, len(fm.running)+len(fm.queue)+len(jobs))
	existing = append(existing, fm.running...)
	existing = append(existing, fm.queue...)
	for _, job := range jobs {
		for _, other := range existing {
			if jobTargetsConflict(job, other) {
				fm.status = fmt.Sprintf("目标 %s 正在传输或排队中，请稍后再试", jobTargetPath(job))
				return nil
			}
		}
		existing = append(existing, job)
	}
	fm.queue = append(fm.queue, jobs...)
	return fm.startJobs()
}

func (fm *FileModel) startJobs() tea.Cmd {
	for len(fm.running) < maxConcurrentTransfers && len(fm.queue) > 0 {
		job := fm.queue[0]
		fm.queue = fm.queue[1:]
		job.ctx, job.cancel = context.WithCancel(context.Background())
		fm.running = append(fm.running, job)
		go runTransferJob(job, fm.sc, fm.events)
	}
	if len(fm.running) > 0 && !fm.waiting {
		fm.waiting = true
		return waitTransferEvent(fm.events)
	}
	return nil
}

func (fm *FileModel) removeRunning(job *queuedJob) {
	for i, r := range fm.running {
		if r == job {
			fm.running = append(fm.running[:i], fm.running[i+1:]...)
			return
		}
	}
}

func (fm *FileModel) isRunning(job *queuedJob) bool {
	for _, r := range fm.running {
		if r == job {
			return true
		}
	}
	return false
}

func waitTransferEvent(ch <-chan transferEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return transferEventMsg{event: ev}
	}
}

func runTransferJob(job *queuedJob, sc *sftpx.Client, events chan<- transferEvent) {
	progress := func(done, total int64) {
		select {
		case events <- transferEvent{job: job, kind: eventProgress, done: done, total: total}:
		default:
		}
	}
	ctx := job.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	var done int64
	switch job.kind {
	case kindUpload:
		switch {
		case job.recursive && job.resume:
			_, done, err = sc.UploadRecursiveResumeContext(ctx, job.localPath, job.remotePath, progress)
		case job.recursive:
			_, done, err = sc.UploadRecursiveContext(ctx, job.localPath, job.remotePath, progress)
		case job.resume:
			done, err = sc.UploadResumeContext(ctx, job.localPath, job.remotePath, progress)
		default:
			done, err = sc.UploadContext(ctx, job.localPath, job.remotePath, progress)
		}
	case kindDownload:
		switch {
		case job.recursive && job.resume:
			_, done, err = sc.DownloadRecursiveResumeContext(ctx, job.remotePath, job.localPath, progress)
		case job.recursive:
			_, done, err = sc.DownloadRecursiveContext(ctx, job.remotePath, job.localPath, progress)
		case job.resume:
			done, err = sc.DownloadResumeContext(ctx, job.remotePath, job.localPath, progress)
		default:
			done, err = sc.DownloadContext(ctx, job.remotePath, job.localPath, progress)
		}
	}
	if err != nil {
		events <- transferEvent{job: job, kind: eventFailed, err: err}
		return
	}
	events <- transferEvent{job: job, kind: eventDone, done: done, total: done}
}

func (fm *FileModel) handleTransferEvent(ev transferEvent) (tea.Model, tea.Cmd) {
	if !fm.isRunning(ev.job) {
		return fm, fm.startJobs()
	}
	switch ev.kind {
	case eventProgress:
		ev.job.done = ev.done
		ev.job.total = ev.total
		return fm, fm.startJobs()
	case eventDone:
		ev.job.done = ev.done
		ev.job.total = ev.done
		if ev.job.cancel != nil {
			ev.job.cancel()
		}
		fm.done++
		fm.status = "已完成: " + ev.job.display
		fm.removeRunning(ev.job)
		fm.refreshAfterTransfer()
		return fm, fm.startJobs()
	case eventFailed:
		if ev.job.cancel != nil {
			ev.job.cancel()
		}
		if errors.Is(ev.err, context.Canceled) {
			fm.canceled++
			fm.status = "已取消: " + ev.job.display
		} else {
			fm.failed++
			fm.status = fmt.Sprintf("传输失败 %s: %v", ev.job.display, ev.err)
		}
		fm.removeRunning(ev.job)
		fm.refreshAfterTransfer()
		return fm, fm.startJobs()
	}
	return fm, nil
}

// View 渲染双栏文件管理器或覆盖确认对话框。
func (fm *FileModel) View() tea.View {
	if fm.prompt != nil {
		return fullscreenView(fm.viewPrompt())
	}
	if fm.deleteConfirm != nil {
		return fullscreenView(fm.viewDeleteConfirm())
	}
	if fm.confirm != nil {
		return fullscreenView(fm.viewConfirm())
	}
	width := fm.width
	if width <= 0 {
		width = 80
	}
	height := fm.height
	if height <= 0 {
		height = 24
	}
	lw, rw := filePaneWidths(width)
	listH := fm.listHeight()

	lines := make([]string, 0, height)
	title := fmt.Sprintf("conch 文件管理 · %s（%s@%s:%d）", fm.srv.Name, fm.srv.Username, fm.srv.Host, fm.srv.Port)
	lines = append(lines, styleTitle.Render(fitDisplay(title, width)))
	lines = append(lines, fm.renderPaneHeader(0, lw)+styleMuted.Render(" │ ")+fm.renderPaneHeader(1, rw))

	for row := 0; row < listH; row++ {
		leftRow := fm.renderPaneRow(0, row, lw)
		rightRow := fm.renderPaneRow(1, row, rw)
		lines = append(lines, leftRow+styleMuted.Render(" │ ")+rightRow)
	}

	lines = append(lines, fm.renderQueueLines(width)...)
	footer := fm.status
	if footer == "" {
		footer = " Tab 切栏 · ↑↓/jk 移动 · Enter 进入 · Backspace 上级 · Space 标记 · u 上传 · d 下载 · n 新建 · m 重命名 · D 删除 · x 取消传输 · r 刷新 · q 返回"
	}
	lines = append(lines, styleStatus.Render(padDisplay(footer, width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return fullscreenView(strings.Join(lines, "\n"))
}

func filePaneWidths(width int) (int, int) {
	const sep = 3 // " │ "
	if width < sep+2 {
		return 1, 1
	}
	lw := (width - sep) / 2
	rw := width - sep - lw
	return lw, rw
}

func (fm *FileModel) renderPaneHeader(idx, width int) string {
	p := fm.pane(idx)
	label := "本地"
	if idx == 1 {
		label = "远程"
	}
	prefix := "  "
	if fm.active == idx {
		prefix = "▶ "
	}
	text := fmt.Sprintf("%s%s %s", prefix, label, p.path)
	styled := padDisplay(text, width)
	if fm.active == idx {
		return stylePaneActive.Render(styled)
	}
	return stylePaneInactive.Render(styled)
}

func (fm *FileModel) renderPaneRow(idx, row, width int) string {
	p := fm.pane(idx)
	if len(p.entries) == 0 {
		if row == 0 {
			return styleMuted.Render(padDisplay("  (空目录)", width))
		}
		return strings.Repeat(" ", width)
	}
	i := p.offset + row
	if i < 0 || i >= len(p.entries) || row >= fm.listHeight() {
		return strings.Repeat(" ", width)
	}
	e := p.entries[i]
	cursor := i == p.cursor
	curMark := " "
	if cursor {
		curMark = ">"
	}
	mark := " "
	if p.marks[e.name] {
		mark = "*"
	}
	name := e.name
	switch {
	case e.isSymlink:
		name += "@"
	case e.isDir:
		name += "/"
	}
	sizeStr := "<DIR>"
	if !e.isDir {
		if e.isSymlink {
			sizeStr = "-"
		} else {
			sizeStr = formatSize(e.size)
		}
	}
	const sizeW = 9
	fixed := 3 + 1 + sizeW
	nameW := width - fixed
	if nameW < 1 {
		nameW = 1
	}
	nameCell := padDisplay(name, nameW)
	sizeCell := leftPadDisplay(sizeStr, sizeW)
	plain := fitDisplay(curMark+mark+" "+nameCell+" "+sizeCell, width)
	padded := padDisplay(plain, width)

	if cursor {
		if fm.active == idx {
			return styleCursor.Render(padded)
		}
		return stylePaneCursorInactive.Render(padded)
	}
	return padded
}

func leftPadDisplay(s string, width int) string {
	t := truncateDisplay(s, width)
	if pad := width - runewidth.StringWidth(t); pad > 0 {
		return strings.Repeat(" ", pad) + t
	}
	return t
}

func (fm *FileModel) renderQueueLines(width int) []string {
	lines := make([]string, 0, maxConcurrentTransfers+1)
	for i := 0; i < maxConcurrentTransfers; i++ {
		if i >= len(fm.running) {
			if i == 0 && len(fm.running) == 0 {
				text := "队列: 空闲"
				if len(fm.queue) > 0 {
					text = fmt.Sprintf("队列: 待开始 %d 项", len(fm.queue))
				}
				lines = append(lines, styleQueue.Render(padDisplay(" "+text, width)))
			} else {
				lines = append(lines, "")
			}
			continue
		}
		job := fm.running[i]
		pct := 0
		if job.total > 0 {
			p := float64(job.done) / float64(job.total)
			if p > 1 {
				p = 1
			}
			pct = int(p * 100)
		}
		const barW = 20
		filled := pct * barW / 100
		bar := strings.Repeat("#", filled) + strings.Repeat("-", barW-filled)
		line := fmt.Sprintf("队列 %d: %s %s [%s] %d%% %s / %s",
			i+1, job.kind.String(), job.display, bar, pct, formatSize(job.done), formatSize(job.total))
		lines = append(lines, styleQueue.Render(padDisplay(" "+line, width)))
	}
	summary := fmt.Sprintf("运行 %d/%d · 排队 %d · 完成 %d · 失败 %d · 取消 %d",
		len(fm.running), maxConcurrentTransfers, len(fm.queue), fm.done, fm.failed, fm.canceled)
	lines = append(lines, styleMuted.Render(padDisplay(" "+summary, width)))
	return lines
}

func (fm *FileModel) viewPrompt() string {
	width := fm.width
	if width <= 0 {
		width = 80
	}
	height := fm.height
	if height <= 0 {
		height = 24
	}
	p := fm.prompt
	title := "新建目录"
	if p.kind == promptRename {
		title = "重命名: " + p.targetName
	}
	scope := "本地"
	if p.paneIdx == 1 {
		scope = "远程"
	}
	lines := []string{
		styleTitle.Render(fitDisplay(fmt.Sprintf("%s（%s）", title, scope), width)),
		"",
		styleFocus.Render("> ") + padDisplay("名称", 10) + " " + p.input.View(),
	}
	if p.errMsg != "" {
		lines = append(lines, styleError.Render(fitDisplay("错误: "+p.errMsg, width)))
	}
	lines = append(lines, styleMuted.Render(fitDisplay(" Enter 保存 · Esc 取消", width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (fm *FileModel) viewDeleteConfirm() string {
	var body strings.Builder
	fmt.Fprintf(&body, "确认删除以下 %d 项吗？\n\n", len(fm.deleteConfirm.names))
	for i, n := range fm.deleteConfirm.names {
		if i >= 5 {
			body.WriteString("...\n")
			break
		}
		fmt.Fprintf(&body, "- %s\n", n)
	}
	body.WriteString("\n该操作不可恢复。\n\n[y/Enter] 删除    [n/Esc] 取消")
	return styleDialog.Render(body.String())
}

func (fm *FileModel) viewConfirm() string {
	var body strings.Builder
	if len(fm.confirm.jobs) == 1 && len(fm.confirm.conflicts) == 1 {
		fmt.Fprintf(&body, "目标已存在，是否覆盖？\n\n%s\n", fm.confirm.conflicts[0])
	} else {
		fmt.Fprintf(&body, "有 %d 个目标文件已存在，是否全部覆盖？\n\n", len(fm.confirm.conflicts))
		for i, c := range fm.confirm.conflicts {
			if i >= 5 {
				body.WriteString("...\n")
				break
			}
			fmt.Fprintf(&body, "- %s\n", c)
		}
	}
	body.WriteString("\n[y/Enter] 覆盖    [c] 断点续传    [n/Esc] 取消")
	return styleDialog.Render(body.String())
}
