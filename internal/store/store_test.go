package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "conch.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestOpenCreatesFileWith0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "conch.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("数据库权限 = %o, want 600", got)
	}
}

func TestReopenIsIdempotentAndKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conch.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s := &Server{Name: "web", Host: "1.2.3.4", Port: 22, Username: "root"}
	if err := db.CreateServer(s); err != nil {
		t.Fatalf("CreateServer: %v", err)
	}
	_ = db.Close()

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = db2.Close() }()
	got, err := db2.GetServerByName("web")
	if err != nil {
		t.Fatalf("GetServerByName: %v", err)
	}
	if got.Host != "1.2.3.4" {
		t.Fatalf("host = %q", got.Host)
	}
}

func TestServerCRUD(t *testing.T) {
	db := openTestDB(t)

	s := &Server{
		Name:      "  prod  ",
		GroupName: " 生产 ",
		Host:      " 10.0.0.1 ",
		Port:      2222,
		Username:  " root ",
		Password:  []byte{1, 2, 3, 4},
		Identity:  "/home/u/.ssh/id_ed25519",
		Note:      "主库",
	}
	if err := db.CreateServer(s); err != nil {
		t.Fatalf("CreateServer: %v", err)
	}
	if s.ID == 0 {
		t.Fatal("CreateServer 应回填 ID")
	}
	if s.Name != "prod" || s.GroupName != "生产" || s.Host != "10.0.0.1" || s.Username != "root" {
		t.Fatalf("保存前应 trim 字段: %+v", s)
	}

	got, err := db.GetServerByName("prod")
	if err != nil {
		t.Fatalf("GetServerByName: %v", err)
	}
	if got.Port != 2222 || !bytes.Equal(got.Password, []byte{1, 2, 3, 4}) || got.Note != "主库" || got.Identity != "/home/u/.ssh/id_ed25519" {
		t.Fatalf("读取结果不符: %+v", got)
	}
	if got.CreatedAt == "" || got.UpdatedAt == "" {
		t.Fatalf("时间戳应自动填充: %+v", got)
	}

	if err := db.CreateServer(&Server{Name: "prod", Host: "x", Port: 22, Username: "u"}); !errors.Is(err, ErrDuplicateName) {
		t.Fatalf("重复名称应返回 ErrDuplicateName，实际: %v", err)
	}

	if err := db.DeleteServerByName("prod"); err != nil {
		t.Fatalf("DeleteServerByName: %v", err)
	}
	if _, err := db.GetServerByName("prod"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound，实际: %v", err)
	}
	if err := db.DeleteServerByName("prod"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("再次删除应返回 ErrNotFound，实际: %v", err)
	}
}

func TestListServersOrdering(t *testing.T) {
	db := openTestDB(t)
	servers := []*Server{
		{Name: "b", GroupName: "Beta", Host: "h", Port: 22, Username: "u"},
		{Name: "z", GroupName: "", Host: "h", Port: 22, Username: "u"},
		{Name: "B", GroupName: "alpha", Host: "h", Port: 22, Username: "u"},
		{Name: "a", GroupName: "alpha", Host: "h", Port: 22, Username: "u"},
		{Name: "c", GroupName: "Beta", Host: "h", Port: 22, Username: "u"},
		{Name: "d", GroupName: "", Host: "h", Port: 22, Username: "u"},
	}
	for _, s := range servers {
		if err := db.CreateServer(s); err != nil {
			t.Fatalf("CreateServer(%s/%s): %v", s.GroupName, s.Name, err)
		}
	}
	list, err := db.ListServers()
	if err != nil {
		t.Fatalf("ListServers: %v", err)
	}
	var got []string
	for _, s := range list {
		got = append(got, s.GroupName+"/"+s.Name)
	}
	want := []string{"alpha/a", "alpha/B", "Beta/b", "Beta/c", "/d", "/z"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 项 = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
}

func TestUpdateServer(t *testing.T) {
	db := openTestDB(t)
	s := &Server{Name: "old", GroupName: "g1", Host: "h1", Port: 22, Username: "u1", Password: []byte("enc1"), Note: "n1"}
	if err := db.CreateServer(s); err != nil {
		t.Fatalf("CreateServer: %v", err)
	}
	other := &Server{Name: "taken", Host: "h", Port: 22, Username: "u"}
	if err := db.CreateServer(other); err != nil {
		t.Fatalf("CreateServer other: %v", err)
	}

	upd := &Server{ID: s.ID, Name: "new", GroupName: " g2 ", Host: " h2 ", Port: 2200, Username: "u2", Password: []byte("enc2"), Identity: "id", Note: "n2"}
	if err := db.UpdateServer(upd); err != nil {
		t.Fatalf("UpdateServer: %v", err)
	}
	got, err := db.GetServerByName("new")
	if err != nil {
		t.Fatalf("GetServerByName: %v", err)
	}
	if got.GroupName != "g2" || got.Host != "h2" || got.Port != 2200 || got.Username != "u2" ||
		!bytes.Equal(got.Password, []byte("enc2")) || got.Identity != "id" || got.Note != "n2" {
		t.Fatalf("更新结果不符: %+v", got)
	}
	if _, err := db.GetServerByName("old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("旧名称应查不到: %v", err)
	}

	dup := &Server{ID: s.ID, Name: "taken", Host: "h", Port: 22, Username: "u"}
	if err := db.UpdateServer(dup); !errors.Is(err, ErrDuplicateName) {
		t.Fatalf("改名撞车应返回 ErrDuplicateName: %v", err)
	}
	missing := &Server{ID: 99999, Name: "x", Host: "h", Port: 22, Username: "u"}
	if err := db.UpdateServer(missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("更新不存在记录应返回 ErrNotFound: %v", err)
	}
	if err := db.UpdateServer(&Server{Name: "x", Host: "h", Port: 22, Username: "u"}); err == nil {
		t.Fatal("缺少 ID 应报错")
	}
}

func TestServerValidation(t *testing.T) {
	db := openTestDB(t)
	cases := []*Server{
		{Name: "", Host: "h", Port: 22, Username: "u"},
		{Name: "n", Host: "", Port: 22, Username: "u"},
		{Name: "n", Host: "h", Port: 22, Username: ""},
		{Name: "n", Host: "h", Port: 0, Username: "u"},
		{Name: "n", Host: "h", Port: 70000, Username: "u"},
	}
	for i, c := range cases {
		if err := db.CreateServer(c); err == nil {
			t.Fatalf("case %d 应校验失败", i)
		}
	}
}

func TestKnownHosts(t *testing.T) {
	db := openTestDB(t)
	if _, ok, err := db.GetKnownHost("1.2.3.4:22"); err != nil || ok {
		t.Fatalf("初始应不存在: ok=%v err=%v", ok, err)
	}
	kh := KnownHost{Addr: "1.2.3.4:22", KeyType: "ssh-ed25519", PublicKey: []byte("pub")}
	if err := db.SaveKnownHost(kh); err != nil {
		t.Fatalf("SaveKnownHost: %v", err)
	}
	got, ok, err := db.GetKnownHost("1.2.3.4:22")
	if err != nil || !ok {
		t.Fatalf("GetKnownHost: ok=%v err=%v", ok, err)
	}
	if got.KeyType != kh.KeyType || !bytes.Equal(got.PublicKey, kh.PublicKey) || got.AddedAt == "" {
		t.Fatalf("读取结果不符: %+v", got)
	}
}
