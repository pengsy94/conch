package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportSSHConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)

	cfgPath := filepath.Join(dir, "config")
	content := "Host prod-web\n    HostName 10.0.0.1\n    User root\n\nHost " +
		strings.Repeat("x", 70) + "\n    HostName 10.0.0.2\n    User root\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// 超长别名导入失败应返回错误
	if err := runImportSSHConfig([]string{cfgPath}); err == nil {
		t.Fatal("存在失败项时应返回错误")
	}

	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.GetServerByName("prod-web")
	if err != nil {
		t.Fatalf("合法条目应导入成功: %v", err)
	}
	if srv.GroupName != "prod" || srv.Host != "10.0.0.1" || srv.Username != "root" {
		t.Fatalf("导入字段不符: %+v", srv)
	}
	list, err := db.ListServers()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("超长条目不应入库，当前记录数: %d", len(list))
	}
	_ = db.Close()

	// 再次导入应跳过已存在且全部成功
	if err := os.WriteFile(cfgPath, []byte("Host prod-web\n    HostName 10.0.0.1\n    User root\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runImportSSHConfig([]string{cfgPath}); err != nil {
		t.Fatalf("重复导入应成功跳过: %v", err)
	}
}
