package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/schollz/progressbar/v3"

	sftpx "conch/internal/sftp"
	"conch/internal/store"
	"conch/internal/term"
)

type uploadSource struct {
	local string
	info  os.FileInfo
	isDir bool
}

type downloadSource struct {
	remote string
	info   os.FileInfo
	isDir  bool
}

func runPut(args []string) error {
	name, sources, target, recursive, resume, yes, err := parseTransferArgs("put", args)
	if err != nil {
		return err
	}
	if resume && yes {
		return errors.New("-c/--continue 与 -y/--yes 不能同时使用")
	}

	prepared := make([]uploadSource, 0, len(sources))
	for _, src := range sources {
		info, err := os.Stat(src)
		if err != nil {
			return fmt.Errorf("读取本地路径 %s 失败: %w", src, err)
		}
		if info.IsDir() {
			if !recursive {
				return fmt.Errorf("本地路径 %s 是目录，请使用 -r 递归上传", src)
			}
		} else if !info.Mode().IsRegular() {
			return fmt.Errorf("本地路径 %s 不是普通文件，无法上传", src)
		}
		prepared = append(prepared, uploadSource{local: src, info: info, isDir: info.IsDir()})
	}

	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	srv, err := lookupServer(db, name)
	if err != nil {
		return err
	}
	client, err := connectServer(db, srv)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	sc, err := sftpx.New(client.Client)
	if err != nil {
		return err
	}
	defer func() { _ = sc.Close() }()

	dests := make([]string, len(prepared))
	if len(prepared) > 1 {
		absTarget, err := sc.ResolveRemotePath(target)
		if err != nil {
			return err
		}
		if err := sc.EnsureRemoteDir(absTarget); err != nil {
			return fmt.Errorf("多文件上传目标无效: %w", err)
		}
		seen := make(map[string]bool)
		for i, src := range prepared {
			base, err := localBase(src.local)
			if err != nil {
				return err
			}
			dest := path.Join(absTarget, base)
			if seen[dest] {
				return fmt.Errorf("多个来源映射到同一远程目标 %s", dest)
			}
			seen[dest] = true
			dests[i] = dest
		}
	} else {
		dests[0] = target
	}

	if !resume {
		var conflicts []string
		for i, src := range prepared {
			if src.isDir {
				items, err := sc.UploadConflicts(src.local, dests[i])
				if err != nil {
					return err
				}
				conflicts = append(conflicts, items...)
				continue
			}
			info, exists, err := sc.StatRemote(dests[i])
			if err != nil {
				return err
			}
			if exists {
				if info.IsDir() {
					return fmt.Errorf("远程目标 %s 是目录，请指定完整文件名", dests[i])
				}
				conflicts = append(conflicts, dests[i])
			}
		}
		if err := confirmIfConflicts(conflicts, yes, "远程", "上传"); err != nil {
			return err
		}
	}

	totalFiles := 0
	var totalBytes int64
	for i, src := range prepared {
		if src.isDir {
			progress := newLazyProgressUpdater(os.Stderr, "上传")
			var files int
			var bytes int64
			var err error
			if resume {
				files, bytes, err = sc.UploadRecursiveResume(src.local, dests[i], progress.update)
			} else {
				files, bytes, err = sc.UploadRecursive(src.local, dests[i], progress.update)
			}
			progress.finish(err == nil)
			if err != nil {
				return err
			}
			totalFiles += files
			totalBytes += bytes
			continue
		}
		progress := newProgressUpdater(os.Stderr, "上传", src.info.Size())
		var n int64
		var err error
		if resume {
			n, err = sc.UploadResume(src.local, dests[i], progress.update)
		} else {
			n, err = sc.Upload(src.local, dests[i], progress.update)
		}
		progress.finish(err == nil)
		if err != nil {
			return err
		}
		totalFiles++
		totalBytes += n
	}

	if len(prepared) == 1 && !prepared[0].isDir {
		fmt.Printf("已上传 %s -> %s:%s（%d 字节）\n", prepared[0].local, srv.Name, dests[0], totalBytes)
	} else {
		fmt.Printf("已上传 %d 个文件（%d 字节）到 %s:%s\n", totalFiles, totalBytes, srv.Name, target)
	}
	return nil
}

func runGet(args []string) error {
	name, sources, target, recursive, resume, yes, err := parseTransferArgs("get", args)
	if err != nil {
		return err
	}
	if resume && yes {
		return errors.New("-c/--continue 与 -y/--yes 不能同时使用")
	}

	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	srv, err := lookupServer(db, name)
	if err != nil {
		return err
	}
	client, err := connectServer(db, srv)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	sc, err := sftpx.New(client.Client)
	if err != nil {
		return err
	}
	defer func() { _ = sc.Close() }()

	prepared := make([]downloadSource, 0, len(sources))
	for _, remote := range sources {
		info, exists, err := sc.StatRemote(remote)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("远程路径 %s 不存在", remote)
		}
		if info.IsDir() && !recursive {
			return fmt.Errorf("远程路径 %s 是目录，请使用 -r 递归下载", remote)
		}
		prepared = append(prepared, downloadSource{remote: remote, info: info, isDir: info.IsDir()})
	}

	dests := make([]string, len(prepared))
	if len(prepared) > 1 {
		absLocal, err := filepath.Abs(target)
		if err != nil {
			return fmt.Errorf("解析本地目标 %s 失败: %w", target, err)
		}
		if info, err := os.Stat(absLocal); err == nil {
			if !info.IsDir() {
				return fmt.Errorf("多文件下载时本地目标 %s 不是目录", absLocal)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("检查本地目标 %s 失败: %w", absLocal, err)
		}
		if err := os.MkdirAll(absLocal, 0o755); err != nil {
			return fmt.Errorf("创建本地目录 %s 失败: %w", absLocal, err)
		}
		seen := make(map[string]bool)
		for i, src := range prepared {
			base, err := remoteBase(src.remote)
			if err != nil {
				return err
			}
			dest := filepath.Join(absLocal, base)
			if seen[dest] {
				return fmt.Errorf("多个来源映射到同一本地目标 %s", dest)
			}
			seen[dest] = true
			dests[i] = dest
		}
	} else {
		dests[0] = target
	}

	if !resume {
		var conflicts []string
		for i, src := range prepared {
			if src.isDir {
				items, err := sc.DownloadConflicts(src.remote, dests[i])
				if err != nil {
					return err
				}
				conflicts = append(conflicts, items...)
				continue
			}
			info, err := os.Stat(dests[i])
			if err == nil {
				if info.IsDir() {
					return fmt.Errorf("本地目标 %s 是目录，请指定完整文件名", dests[i])
				}
				conflicts = append(conflicts, dests[i])
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("检查本地路径 %s 失败: %w", dests[i], err)
			}
		}
		if err := confirmIfConflicts(conflicts, yes, "本地", "下载"); err != nil {
			return err
		}
	}

	totalFiles := 0
	var totalBytes int64
	for i, src := range prepared {
		if src.isDir {
			progress := newLazyProgressUpdater(os.Stderr, "下载")
			var files int
			var bytes int64
			var err error
			if resume {
				files, bytes, err = sc.DownloadRecursiveResume(src.remote, dests[i], progress.update)
			} else {
				files, bytes, err = sc.DownloadRecursive(src.remote, dests[i], progress.update)
			}
			progress.finish(err == nil)
			if err != nil {
				return err
			}
			totalFiles += files
			totalBytes += bytes
			continue
		}
		progress := newProgressUpdater(os.Stderr, "下载", src.info.Size())
		var n int64
		var err error
		if resume {
			n, err = sc.DownloadResume(src.remote, dests[i], progress.update)
		} else {
			n, err = sc.Download(src.remote, dests[i], progress.update)
		}
		progress.finish(err == nil)
		if err != nil {
			return err
		}
		totalFiles++
		totalBytes += n
	}

	if len(prepared) == 1 && !prepared[0].isDir {
		fmt.Printf("已下载 %s:%s -> %s（%d 字节）\n", srv.Name, prepared[0].remote, dests[0], totalBytes)
	} else {
		fmt.Printf("已下载 %d 个文件（%d 字节）到 %s\n", totalFiles, totalBytes, target)
	}
	return nil
}

func lookupServer(db *store.DB, name string) (*store.Server, error) {
	srv, err := db.GetServerByName(name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("服务器 %q 不存在", name)
		}
		return nil, err
	}
	return srv, nil
}

func parseTransferArgs(cmd string, args []string) (name string, sources []string, target string, recursive, resume, yes bool, err error) {
	var pos []string
	for _, a := range args {
		switch a {
		case "-r", "--recursive":
			recursive = true
		case "-c", "--continue":
			resume = true
		case "-y", "--yes":
			yes = true
		default:
			if strings.HasPrefix(a, "-") {
				err = fmt.Errorf("未知选项 %q", a)
				return
			}
			pos = append(pos, a)
		}
	}
	if len(pos) < 3 {
		if cmd == "get" {
			err = errors.New("用法: conch get <name> <remote> [<remote>...] <local> [-r] [-c] [-y]")
		} else {
			err = errors.New("用法: conch put <name> <local> [<local>...] <remote> [-r] [-c] [-y]")
		}
		return
	}
	return pos[0], pos[1 : len(pos)-1], pos[len(pos)-1], recursive, resume, yes, nil
}

func localBase(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("解析本地路径 %s 失败: %w", p, err)
	}
	base := filepath.Base(abs)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "", fmt.Errorf("无法从本地路径 %q 推导文件名", p)
	}
	return base, nil
}

func remoteBase(p string) (string, error) {
	clean := path.Clean(p)
	base := path.Base(clean)
	if clean == "" || base == "" || base == "." || base == ".." || base == "/" {
		return "", fmt.Errorf("无法从远程路径 %q 推导文件名", p)
	}
	return base, nil
}

// confirmOverwrite 在目标已存在时询问是否覆盖；yes 为 true 直接放行；
// 非交互且未指定 -y 返回错误。
func confirmOverwrite(r io.Reader, w io.Writer, desc string, yes bool, interactive bool) (bool, error) {
	if yes {
		return true, nil
	}
	if !interactive {
		return false, errors.New("目标已存在，且当前为非交互环境，请使用 -y 确认覆盖")
	}
	fmt.Fprintf(w, "%s 已存在，是否覆盖？[y/N]: ", desc)
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, fmt.Errorf("读取确认输入失败: %w", err)
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}

func confirmIfConflicts(conflicts []string, yes bool, kind, action string) error {
	if len(conflicts) == 0 {
		return nil
	}
	desc := fmt.Sprintf("%s目标 %s", kind, conflicts[0])
	if len(conflicts) > 1 {
		desc = fmt.Sprintf("共 %d 个%s目标（如 %s）", len(conflicts), kind, conflicts[0])
	}
	ok, err := confirmOverwrite(os.Stdin, os.Stderr, desc, yes, term.IsTerminal(int(os.Stdin.Fd())))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("已取消%s", action)
	}
	return nil
}

type progressUpdater struct {
	bar  *progressbar.ProgressBar
	out  *os.File
	desc string
}

func newProgressUpdater(out *os.File, desc string, total int64) *progressUpdater {
	if total <= 0 || !term.IsTerminal(int(out.Fd())) {
		return nil
	}
	return &progressUpdater{out: out, desc: desc}
}

func newLazyProgressUpdater(out *os.File, desc string) *progressUpdater {
	if !term.IsTerminal(int(out.Fd())) {
		return nil
	}
	return &progressUpdater{out: out, desc: desc}
}

func (u *progressUpdater) update(done, total int64) {
	if u == nil || total <= 0 {
		return
	}
	if u.bar == nil {
		u.bar = progressbar.NewOptions64(total,
			progressbar.OptionSetWriter(u.out),
			progressbar.OptionEnableColorCodes(false),
			progressbar.OptionShowBytes(true),
			progressbar.OptionShowTotalBytes(true),
			progressbar.OptionSetWidth(30),
			progressbar.OptionThrottle(100*time.Millisecond),
			progressbar.OptionSetDescription(u.desc),
			progressbar.OptionSetRenderBlankState(true),
		)
	}
	_ = u.bar.Set64(done)
}

func (u *progressUpdater) finish(ok bool) {
	if u == nil || u.bar == nil {
		return
	}
	if ok {
		_ = u.bar.Finish()
		return
	}
	_ = u.bar.Exit()
	fmt.Fprintln(u.out)
}
