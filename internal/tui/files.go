package tui

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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
	done       int64
	total      int64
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

	status  string
	confirm *confirmState
	queue   []*queuedJob
	running []*queuedJob
	waiting bool
	events  chan transferEvent
	done    int
	failed  int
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
	program := tea.NewProgram(fm, tea.WithAltScreen(), tea.WithMouseCellMotion())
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
	h -= 5 // 标题 + 双栏表头 + 队列两行 + 底部状态栏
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
		for idx := 0; idx < 2; idx++ {
			fm.ensurePaneVisible(idx, fm.pane(idx))
		}
		return fm, nil
	case transferEventMsg:
		fm.waiting = false
		return fm.handleTransferEvent(msg.event)
	case tea.MouseMsg:
		if fm.confirm == nil {
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				fm.movePaneCursor(-3)
			case tea.MouseButtonWheelDown:
				fm.movePaneCursor(3)
			}
		}
		return fm, nil
	case tea.KeyMsg:
		if fm.confirm != nil {
			return fm.updateConfirm(msg)
		}
		return fm.updateKey(msg)
	}
	return fm, nil
}

func (fm *FileModel) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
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

func (fm *FileModel) updateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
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
	case " ":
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
	}
	return fm, nil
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
	var err error
	var done int64
	switch job.kind {
	case kindUpload:
		switch {
		case job.recursive && job.resume:
			_, done, err = sc.UploadRecursiveResume(job.localPath, job.remotePath, progress)
		case job.recursive:
			_, done, err = sc.UploadRecursive(job.localPath, job.remotePath, progress)
		case job.resume:
			done, err = sc.UploadResume(job.localPath, job.remotePath, progress)
		default:
			done, err = sc.Upload(job.localPath, job.remotePath, progress)
		}
	case kindDownload:
		switch {
		case job.recursive && job.resume:
			_, done, err = sc.DownloadRecursiveResume(job.remotePath, job.localPath, progress)
		case job.recursive:
			_, done, err = sc.DownloadRecursive(job.remotePath, job.localPath, progress)
		case job.resume:
			done, err = sc.DownloadResume(job.remotePath, job.localPath, progress)
		default:
			done, err = sc.Download(job.remotePath, job.localPath, progress)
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
		fm.done++
		fm.status = "已完成: " + ev.job.display
		fm.removeRunning(ev.job)
		fm.refreshAfterTransfer()
		return fm, fm.startJobs()
	case eventFailed:
		fm.failed++
		fm.status = fmt.Sprintf("传输失败 %s: %v", ev.job.display, ev.err)
		fm.removeRunning(ev.job)
		fm.refreshAfterTransfer()
		return fm, fm.startJobs()
	}
	return fm, nil
}

// View 渲染双栏文件管理器或覆盖确认对话框。
func (fm *FileModel) View() string {
	if fm.confirm != nil {
		return fm.viewConfirm()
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

	queueLine1, queueLine2 := fm.renderQueueLines(width)
	lines = append(lines, queueLine1, queueLine2)
	footer := fm.status
	if footer == "" {
		footer = " Tab 切栏 · ↑↓/jk 移动 · Enter 进入 · Backspace 上级 · Space 标记 · u 上传 · d 下载 · r 刷新 · q 返回"
	}
	lines = append(lines, styleStatus.Render(padDisplay(footer, width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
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

func (fm *FileModel) renderQueueLines(width int) (string, string) {
	var line1, line2 string
	if len(fm.running) > 0 {
		job := fm.running[0]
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
		line1 = fmt.Sprintf("队列: %s %s [%s] %d%% %s / %s",
			job.kind.String(), job.display, bar, pct, formatSize(job.done), formatSize(job.total))
		if len(fm.running) > 1 {
			line1 += fmt.Sprintf("  +%d 运行中", len(fm.running)-1)
		}
	} else if len(fm.queue) > 0 {
		line1 = fmt.Sprintf("队列: 待开始 %d 项", len(fm.queue))
	} else {
		line1 = "队列: 空闲"
	}
	line2 = fmt.Sprintf("运行 %d/%d · 排队 %d · 完成 %d · 失败 %d",
		len(fm.running), maxConcurrentTransfers, len(fm.queue), fm.done, fm.failed)
	return styleQueue.Render(padDisplay(" "+line1, width)), styleMuted.Render(padDisplay(" "+line2, width))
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
