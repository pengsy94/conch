package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	if runtime.GOOS == "windows" {
		return // Windows 不使用 POSIX 权限位语义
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
	// 新分组按创建顺序追加（Beta 先于 alpha），新服务器追加到组内末尾，
	// 未分组固定在最后，组内按 sort_order 排序。
	want := []string{"Beta/b", "Beta/c", "alpha/B", "alpha/a", "/z", "/d"}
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

func listOrder(t *testing.T, db *DB) []string {
	t.Helper()
	list, err := db.ListServers()
	if err != nil {
		t.Fatalf("ListServers: %v", err)
	}
	var got []string
	for _, s := range list {
		got = append(got, s.GroupName+"/"+s.Name)
	}
	return got
}

func TestReorderGroupsAndServers(t *testing.T) {
	db := openTestDB(t)
	a1 := &Server{Name: "a1", GroupName: "A", Host: "h", Port: 22, Username: "u"}
	a2 := &Server{Name: "a2", GroupName: "A", Host: "h", Port: 22, Username: "u"}
	b1 := &Server{Name: "b1", GroupName: "B", Host: "h", Port: 22, Username: "u"}
	u1 := &Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"}
	for _, s := range []*Server{a1, a2, b1, u1} {
		if err := db.CreateServer(s); err != nil {
			t.Fatalf("CreateServer(%s): %v", s.Name, err)
		}
	}
	if got := listOrder(t, db); !equal(got, []string{"A/a1", "A/a2", "B/b1", "/u1"}) {
		t.Fatalf("初始顺序不符: %v", got)
	}

	// 分组顺序调整并持久化；未分组始终最后
	if err := db.SetGroupOrder([]string{"B", "A"}); err != nil {
		t.Fatalf("SetGroupOrder: %v", err)
	}
	if got := listOrder(t, db); !equal(got, []string{"B/b1", "A/a1", "A/a2", "/u1"}) {
		t.Fatalf("分组调整后顺序不符: %v", got)
	}
	if err := db.SetGroupOrder([]string{"", "A", "B"}); err != nil {
		t.Fatalf("SetGroupOrder with ungrouped: %v", err)
	}
	if got := listOrder(t, db); !equal(got, []string{"A/a1", "A/a2", "B/b1", "/u1"}) {
		t.Fatalf("未分组应保持最后: %v", got)
	}

	// 组内服务器顺序调整并持久化
	if err := db.SetServerOrder([]int64{a2.ID, a1.ID}); err != nil {
		t.Fatalf("SetServerOrder: %v", err)
	}
	if got := listOrder(t, db); !equal(got, []string{"A/a2", "A/a1", "B/b1", "/u1"}) {
		t.Fatalf("服务器调整后顺序不符: %v", got)
	}
	got, err := db.GetServerByName("a1")
	if err != nil {
		t.Fatal(err)
	}
	if got.SortOrder != 1 {
		t.Fatalf("a1 SortOrder = %d, want 1", got.SortOrder)
	}

	// 新服务器追加到组内末尾，新分组追加到命名分组末尾
	a3 := &Server{Name: "a3", GroupName: "A", Host: "h", Port: 22, Username: "u"}
	if err := db.CreateServer(a3); err != nil {
		t.Fatal(err)
	}
	c1 := &Server{Name: "c1", GroupName: "C", Host: "h", Port: 22, Username: "u"}
	if err := db.CreateServer(c1); err != nil {
		t.Fatal(err)
	}
	if got := listOrder(t, db); !equal(got, []string{"A/a2", "A/a1", "A/a3", "B/b1", "C/c1", "/u1"}) {
		t.Fatalf("新增追加顺序不符: %v", got)
	}

	if err := db.SetServerOrder([]int64{a1.ID, 99999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的 ID 应返回 ErrNotFound: %v", err)
	}
}

func TestUpdateServerGroupChangeAppends(t *testing.T) {
	db := openTestDB(t)
	a1 := &Server{Name: "a1", GroupName: "A", Host: "h", Port: 22, Username: "u"}
	a2 := &Server{Name: "a2", GroupName: "A", Host: "h", Port: 22, Username: "u"}
	b1 := &Server{Name: "b1", GroupName: "B", Host: "h", Port: 22, Username: "u"}
	for _, s := range []*Server{a1, a2, b1} {
		if err := db.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}
	// 同组内更新保留原顺序
	a2.Note = "changed"
	if err := db.UpdateServer(a2); err != nil {
		t.Fatal(err)
	}
	if got := listOrder(t, db); !equal(got, []string{"A/a1", "A/a2", "B/b1"}) {
		t.Fatalf("同组更新顺序应保留: %v", got)
	}
	// 更换分组追加到新组末尾
	a1.Host = "h2"
	a1.GroupName = "B"
	if err := db.UpdateServer(a1); err != nil {
		t.Fatal(err)
	}
	if got := listOrder(t, db); !equal(got, []string{"A/a2", "B/b1", "B/a1"}) {
		t.Fatalf("换组应追加到新组末尾: %v", got)
	}
	got, err := db.GetServerByName("a1")
	if err != nil {
		t.Fatal(err)
	}
	if got.GroupName != "B" || got.SortOrder != 1 {
		t.Fatalf("换组后顺序字段不符: %+v", got)
	}
}

func TestMigrateV1ToV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conch.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO servers (name, group_name, host, port, username) VALUES ('old', 'g', 'h', 22, 'u')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open v1 db: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != schemaVersion {
		t.Fatalf("迁移后 user_version = %d, want %d", version, schemaVersion)
	}
	old, err := db.GetServerByName("old")
	if err != nil {
		t.Fatalf("旧记录应保留: %v", err)
	}
	if old.GroupOrder != 0 || old.SortOrder != 0 {
		t.Fatalf("迁移后排序字段应为 0: %+v", old)
	}
	if err := db.CreateServer(&Server{Name: "new", GroupName: "g", Host: "h", Port: 22, Username: "u"}); err != nil {
		t.Fatalf("迁移后应可新增: %v", err)
	}
	if got := listOrder(t, db); !equal(got, []string{"g/old", "g/new"}) {
		t.Fatalf("迁移后顺序不符: %v", got)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRenameGroup(t *testing.T) {
	db := openTestDB(t)
	a1 := &Server{Name: "a1", GroupName: "old", Host: "h", Port: 22, Username: "u"}
	a2 := &Server{Name: "a2", GroupName: "old", Host: "h", Port: 22, Username: "u"}
	b1 := &Server{Name: "b1", GroupName: "target", Host: "h", Port: 22, Username: "u"}
	u1 := &Server{Name: "u1", GroupName: "", Host: "h", Port: 22, Username: "u"}
	for _, s := range []*Server{a1, a2, b1, u1} {
		if err := db.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}

	// 改名到不存在的新组
	n, err := db.RenameGroup("old", "renamed")
	if err != nil || n != 2 {
		t.Fatalf("RenameGroup: n=%d err=%v", n, err)
	}
	if got := listOrder(t, db); !equal(got, []string{"renamed/a1", "renamed/a2", "target/b1", "/u1"}) {
		t.Fatalf("改名后顺序不符: %v", got)
	}

	// 合并到已有分组：原组服务器追加到目标组末尾
	n, err = db.RenameGroup("renamed", "target")
	if err != nil || n != 2 {
		t.Fatalf("合并 RenameGroup: n=%d err=%v", n, err)
	}
	if got := listOrder(t, db); !equal(got, []string{"target/b1", "target/a1", "target/a2", "/u1"}) {
		t.Fatalf("合并后顺序不符: %v", got)
	}
	// 同组排序值应连续，且组顺序统一为目标组的 group_order
	for i, name := range []string{"b1", "a1", "a2"} {
		s, err := db.GetServerByName(name)
		if err != nil {
			t.Fatal(err)
		}
		if s.SortOrder != i || s.GroupOrder != 1 {
			t.Fatalf("%s 顺序字段不符: %+v", name, s)
		}
	}

	if _, err := db.RenameGroup("", "x"); err == nil {
		t.Fatal("未分组应不允许重命名")
	}
	if _, err := db.RenameGroup("target", "  "); err == nil {
		t.Fatal("新分组名为空应报错")
	}
	if n, err := db.RenameGroup("target", "target"); err != nil || n != 0 {
		t.Fatalf("同名重命名应无操作: n=%d err=%v", n, err)
	}
	if _, err := db.RenameGroup("missing", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组应返回 ErrNotFound: %v", err)
	}
}

func TestRenameGroupCaseInsensitive(t *testing.T) {
	db := openTestDB(t)
	a := &Server{Name: "a", GroupName: "Prod", Host: "h", Port: 22, Username: "u"}
	d := &Server{Name: "d", GroupName: "dev", Host: "h", Port: 22, Username: "u"}
	for _, s := range []*Server{a, d} {
		if err := db.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}
	// 大小写不同也合并到已有分组，并保留目标分组原名称
	n, err := db.RenameGroup("dev", "prod")
	if err != nil || n != 1 {
		t.Fatalf("大小写不敏感合并: n=%d err=%v", n, err)
	}
	if got := listOrder(t, db); !equal(got, []string{"Prod/a", "Prod/d"}) {
		t.Fatalf("合并后顺序不符: %v", got)
	}
	// 仅大小写改名：原地改名，保留组顺序与组内顺序
	n, err = db.RenameGroup("Prod", "PROD")
	if err != nil || n != 2 {
		t.Fatalf("仅大小写改名: n=%d err=%v", n, err)
	}
	if got := listOrder(t, db); !equal(got, []string{"PROD/a", "PROD/d"}) {
		t.Fatalf("仅大小写改名后顺序不符: %v", got)
	}
}

func TestServerValidationLengths(t *testing.T) {
	db := openTestDB(t)
	base := func() *Server {
		return &Server{Name: "n", GroupName: "g", Host: "h", Port: 22, Username: "u"}
	}
	cases := []struct {
		name string
		mut  func(*Server)
	}{
		{"name", func(s *Server) { s.Name = strings.Repeat("a", MaxNameLen+1) }},
		{"group", func(s *Server) { s.GroupName = strings.Repeat("g", MaxGroupLen+1) }},
		{"host", func(s *Server) { s.Host = strings.Repeat("h", MaxHostLen+1) }},
		{"user", func(s *Server) { s.Username = strings.Repeat("u", MaxUsernameLen+1) }},
		{"identity", func(s *Server) { s.Identity = strings.Repeat("i", MaxIdentityLen+1) }},
		{"note", func(s *Server) { s.Note = strings.Repeat("x", MaxNoteLen+1) }},
	}
	for _, c := range cases {
		s := base()
		c.mut(s)
		if err := db.CreateServer(s); err == nil {
			t.Fatalf("%s 超长应校验失败", c.name)
		}
	}
	// 边界长度允许
	ok := base()
	ok.Name = strings.Repeat("a", MaxNameLen)
	ok.GroupName = strings.Repeat("g", MaxGroupLen)
	ok.Host = strings.Repeat("h", MaxHostLen)
	ok.Username = strings.Repeat("u", MaxUsernameLen)
	ok.Identity = strings.Repeat("i", MaxIdentityLen)
	ok.Note = strings.Repeat("x", MaxNoteLen)
	if err := db.CreateServer(ok); err != nil {
		t.Fatalf("边界长度应允许: %v", err)
	}
}

func TestGroupCaseNormalization(t *testing.T) {
	db := openTestDB(t)
	a := &Server{Name: "a", GroupName: "Prod", Host: "h", Port: 22, Username: "u"}
	if err := db.CreateServer(a); err != nil {
		t.Fatal(err)
	}
	b := &Server{Name: "b", GroupName: "prod", Host: "h", Port: 22, Username: "u"}
	if err := db.CreateServer(b); err != nil {
		t.Fatal(err)
	}
	if b.GroupName != "Prod" {
		t.Fatalf("新服务器组名应归并到已有分组 Prod，实际 %q", b.GroupName)
	}
	c := &Server{Name: "c", GroupName: "dev", Host: "h", Port: 22, Username: "u"}
	if err := db.CreateServer(c); err != nil {
		t.Fatal(err)
	}
	// 编辑换组到大小写不同已有分组名，同样归并
	c.GroupName = "PROD"
	if err := db.UpdateServer(c); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetServerByName("c")
	if err != nil {
		t.Fatal(err)
	}
	if got.GroupName != "Prod" {
		t.Fatalf("更新组名应归并到 Prod，实际 %q", got.GroupName)
	}
	if order := listOrder(t, db); !equal(order, []string{"Prod/a", "Prod/b", "Prod/c"}) {
		t.Fatalf("归并后顺序不符: %v", order)
	}
}

func TestSettings(t *testing.T) {
	db := openTestDB(t)
	if _, ok, err := db.GetSetting("k"); err != nil || ok {
		t.Fatalf("初始应不存在: ok=%v err=%v", ok, err)
	}
	if err := db.SetSetting("k", "v1"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := db.GetSetting("k"); err != nil || !ok || v != "v1" {
		t.Fatalf("读取设置不符: v=%q ok=%v err=%v", v, ok, err)
	}
	if err := db.SetSetting("k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := db.GetSetting("k"); v != "v2" {
		t.Fatalf("更新设置不符: %q", v)
	}
}

func TestMigrateV2ToV3(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conch.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(migrationV2); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO servers (name, group_name, host, port, username) VALUES ('old', 'g', 'h', 22, 'u')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 2`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open v2 db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.GetServerByName("old"); err != nil {
		t.Fatalf("旧记录应保留: %v", err)
	}
	if err := db.SetSetting("collapsed", "{}"); err != nil {
		t.Fatalf("迁移后 settings 表应可用: %v", err)
	}
}

func TestMigrateV3ToV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conch.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(migrationV2); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(migrationV3); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO known_hosts (addr, key_type, public_key) VALUES ('1.2.3.4:22', 'ssh-ed25519', 'pub-old')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open v3 db: %v", err)
	}
	defer func() { _ = db.Close() }()
	got, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-ed25519")
	if err != nil || !ok || string(got.PublicKey) != "pub-old" {
		t.Fatalf("旧 known_hosts 记录应保留: ok=%v err=%v got=%+v", ok, err, got)
	}
	// 新主键按 addr + key_type：同地址可存多种密钥类型
	if err := db.SaveKnownHost(KnownHost{Addr: "1.2.3.4:22", KeyType: "ssh-rsa", PublicKey: []byte("pub-rsa")}); err != nil {
		t.Fatalf("保存新密钥类型: %v", err)
	}
	if _, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-rsa"); err != nil || !ok {
		t.Fatalf("新密钥类型应可读取: ok=%v err=%v", ok, err)
	}
	if got, _, _ := db.GetKnownHost("1.2.3.4:22", "ssh-ed25519"); string(got.PublicKey) != "pub-old" {
		t.Fatalf("原有密钥类型不应被覆盖: %+v", got)
	}
}

func TestKnownHosts(t *testing.T) {
	db := openTestDB(t)
	if _, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-ed25519"); err != nil || ok {
		t.Fatalf("初始应不存在: ok=%v err=%v", ok, err)
	}
	kh := KnownHost{Addr: "1.2.3.4:22", KeyType: "ssh-ed25519", PublicKey: []byte("pub")}
	if err := db.SaveKnownHost(kh); err != nil {
		t.Fatalf("SaveKnownHost: %v", err)
	}
	got, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-ed25519")
	if err != nil || !ok {
		t.Fatalf("GetKnownHost: ok=%v err=%v", ok, err)
	}
	if got.KeyType != kh.KeyType || !bytes.Equal(got.PublicKey, kh.PublicKey) || got.AddedAt == "" {
		t.Fatalf("读取结果不符: %+v", got)
	}
	// 同地址不同密钥类型互不影响
	rsa := KnownHost{Addr: "1.2.3.4:22", KeyType: "ssh-rsa", PublicKey: []byte("pub-rsa")}
	if err := db.SaveKnownHost(rsa); err != nil {
		t.Fatalf("SaveKnownHost rsa: %v", err)
	}
	if got, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-rsa"); err != nil || !ok || !bytes.Equal(got.PublicKey, rsa.PublicKey) {
		t.Fatalf("应按密钥类型读取: ok=%v err=%v got=%+v", ok, err, got)
	}
	if got, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-ed25519"); err != nil || !ok || !bytes.Equal(got.PublicKey, kh.PublicKey) {
		t.Fatalf("不同密钥类型不应互相覆盖: ok=%v err=%v got=%+v", ok, err, got)
	}
	// 同 addr + key_type 应更新公钥
	updated := KnownHost{Addr: "1.2.3.4:22", KeyType: "ssh-ed25519", PublicKey: []byte("pub-new")}
	if err := db.SaveKnownHost(updated); err != nil {
		t.Fatalf("SaveKnownHost updated: %v", err)
	}
	if got, ok, err := db.GetKnownHost("1.2.3.4:22", "ssh-ed25519"); err != nil || !ok || !bytes.Equal(got.PublicKey, updated.PublicKey) {
		t.Fatalf("同类型应覆盖更新: ok=%v err=%v got=%+v", ok, err, got)
	}
}
