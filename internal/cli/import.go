package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"conch/internal/sshconfig"
	"conch/internal/store"
)

const defaultSSHConfigPath = "~/.ssh/config"

func runImportSSHConfig(args []string) error {
	if len(args) > 1 {
		return errors.New("用法: conch import-ssh-config [path]")
	}
	path := defaultSSHConfigPath
	if len(args) == 1 {
		path = args[0]
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("获取用户主目录失败: %w", err)
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}

	entries, err := sshconfig.ParseFile(path)
	if err != nil {
		return fmt.Errorf("解析 ssh config 失败 %s: %w", path, err)
	}
	if len(entries) == 0 {
		fmt.Println("未找到可导入的 Host 配置。")
		return nil
	}

	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	imported, skipped, failed := 0, 0, 0
	for _, e := range entries {
		if _, err := db.GetServerByName(e.Alias); err == nil {
			skipped++
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			failed++
			fmt.Fprintf(os.Stderr, "导入 %s 失败: %v\n", e.Alias, err)
			continue
		}
		srv := &store.Server{
			Name:      e.Alias,
			GroupName: e.Group,
			Host:      e.HostName,
			Port:      e.Port,
			Username:  e.User,
			Identity:  e.IdentityFile,
		}
		if err := db.CreateServer(srv); err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "导入 %s 失败: %v\n", e.Alias, err)
			continue
		}
		imported++
	}
	fmt.Printf("导入完成: 新增 %d 台，跳过已存在 %d 台，失败 %d 台\n", imported, skipped, failed)
	if failed > 0 {
		return fmt.Errorf("有 %d 台服务器导入失败", failed)
	}
	return nil
}
