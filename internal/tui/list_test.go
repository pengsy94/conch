package tui

import (
	"testing"

	"conch/internal/store"
)

func srv(id int64, name, group string) *store.Server {
	return &store.Server{ID: id, Name: name, GroupName: group, Host: name + ".example.com", Port: 22, Username: "root"}
}

func rowSummary(rows []Row) []string {
	var out []string
	for _, r := range rows {
		if r.Kind == RowKindGroup {
			mark := "v"
			if r.Group.Collapsed {
				mark = ">"
			}
			name := r.Group.Name
			if name == "" {
				name = "(未分组)"
			}
			out = append(out, mark+" "+name+" ("+itoa(r.Group.Count)+")")
		} else {
			out = append(out, "  "+r.Server.Name)
		}
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func equalStrings(a, b []string) bool {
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

func TestBuildRowsGroupingAndOrdering(t *testing.T) {
	servers := []*store.Server{
		srv(1, "zeta", ""),
		srv(2, "Beta", "Prod"),
		srv(3, "alpha", "prod"),
		srv(4, "b", "alpha"),
		srv(5, "A", "alpha"),
		srv(6, "a", ""),
		srv(7, "another", "Prod"),
		srv(8, "c", "Alpha"),
	}
	rows := BuildRows(servers, nil, "")
	got := rowSummary(rows)
	// 组按 lower 排序：alpha / Alpha tie 后按原名；Prod / prod tie 后按原名；
	// 未分组置底，组内按 lower(name), id。
	want := []string{
		"v Alpha (1)", "  c",
		"v alpha (2)", "  A", "  b",
		"v Prod (2)", "  another", "  Beta",
		"v prod (1)", "  alpha",
		"v (未分组) (2)", "  a", "  zeta",
	}
	if !equalStrings(got, want) {
		t.Fatalf("BuildRows =\n%v\nwant\n%v", got, want)
	}
}

func TestBuildRowsCollapsedHidesServers(t *testing.T) {
	servers := []*store.Server{
		srv(1, "a", "g1"),
		srv(2, "b", "g1"),
		srv(3, "c", "g2"),
	}
	rows := BuildRows(servers, map[string]bool{"g1": true}, "")
	got := rowSummary(rows)
	want := []string{"> g1 (2)", "v g2 (1)", "  c"}
	if !equalStrings(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if !rows[0].Group.Collapsed || rows[0].Group.Count != 2 {
		t.Fatalf("组行折叠状态/数量不符: %+v", rows[0].Group)
	}
}

func TestBuildRowsFilter(t *testing.T) {
	a := &store.Server{ID: 1, Name: "Web01", GroupName: "生产", Host: "10.0.0.1", Username: "root", Note: "主站"}
	b := &store.Server{ID: 2, Name: "db", GroupName: "生产", Host: "db.internal", Username: "postgres", Note: ""}
	c := &store.Server{ID: 3, Name: "lab", GroupName: "测试", Host: "192.168.1.5", Username: "ubuntu", Note: "WEB proxy"}
	d := &store.Server{ID: 4, Name: "other", GroupName: "", Host: "other.local", Username: "admin", Note: "nothing"}
	servers := []*store.Server{a, b, c, d}
	collapsed := map[string]bool{"生产": true, "测试": true}

	cases := []struct {
		filter string
		want   []string
	}{
		{"web", []string{"v 测试 (1)", "  lab", "v 生产 (1)", "  Web01"}}, // name 与 note 命中，过滤强制展开
		{"10.0.0", []string{"v 生产 (1)", "  Web01"}},                   // host
		{"生产", []string{"v 生产 (2)", "  db", "  Web01"}},               // group
		{"POSTGRES", []string{"v 生产 (1)", "  db"}},                    // username 大小写不敏感
		{"nothing", []string{"v (未分组) (1)", "  other"}},               // note + 未分组
		{"no-such-thing", nil},
	}
	for _, c := range cases {
		rows := BuildRows(servers, collapsed, c.filter)
		got := rowSummary(rows)
		if !equalStrings(got, c.want) {
			t.Fatalf("filter %q: got %v, want %v", c.filter, got, c.want)
		}
		for _, r := range rows {
			if r.Kind == RowKindGroup && r.Group.Collapsed {
				t.Fatalf("filter %q 命中组应强制展开: %+v", c.filter, r.Group)
			}
		}
	}

	// 过滤不修改 collapsed map，清空后恢复原折叠状态
	if !collapsed["生产"] || !collapsed["测试"] {
		t.Fatal("BuildRows 不应修改 collapsed")
	}
	rows := BuildRows(servers, collapsed, "")
	got := rowSummary(rows)
	want := []string{"> 测试 (1)", "> 生产 (2)", "v (未分组) (1)", "  other"}
	if !equalStrings(got, want) {
		t.Fatalf("清空过滤后应恢复折叠: got %v, want %v", got, want)
	}
}

func TestBuildRowsManualOrder(t *testing.T) {
	servers := []*store.Server{
		{ID: 1, Name: "z", GroupName: "B", GroupOrder: 0, SortOrder: 0},
		{ID: 2, Name: "a", GroupName: "A", GroupOrder: 1, SortOrder: 0},
		{ID: 3, Name: "u", GroupName: "", GroupOrder: -5, SortOrder: 0},
		{ID: 4, Name: "b2", GroupName: "B", GroupOrder: 0, SortOrder: 1},
		{ID: 5, Name: "b1", GroupName: "B", GroupOrder: 0, SortOrder: 2},
	}
	got := rowSummary(BuildRows(servers, nil, ""))
	want := []string{
		"v B (3)", "  z", "  b2", "  b1",
		"v A (1)", "  a",
		"v (未分组) (1)", "  u", // 未分组即使 group_order 更小也固定最后
	}
	if !equalStrings(got, want) {
		t.Fatalf("手动顺序未生效: got %v, want %v", got, want)
	}
}

func TestBuildRowsEmpty(t *testing.T) {
	if got := BuildRows(nil, nil, ""); len(got) != 0 {
		t.Fatalf("空列表应返回空，实际 %v", got)
	}
	if got := BuildRows([]*store.Server{srv(1, "a", "")}, nil, "missing"); len(got) != 0 {
		t.Fatalf("无命中应返回空，实际 %v", got)
	}
}

func TestClampCursor(t *testing.T) {
	cases := []struct{ cursor, n, want int }{
		{0, 0, 0}, {5, 0, 0}, {-3, 0, 0},
		{-1, 5, 0}, {0, 5, 0}, {3, 5, 3}, {4, 5, 4}, {5, 5, 4}, {100, 5, 4}, {1, 1, 0},
	}
	for _, c := range cases {
		if got := ClampCursor(c.cursor, c.n); got != c.want {
			t.Fatalf("ClampCursor(%d,%d) = %d, want %d", c.cursor, c.n, got, c.want)
		}
	}
}

func TestEnsureVisible(t *testing.T) {
	cases := []struct{ cursor, offset, height, want int }{
		{0, 0, 10, 0},    // 已在窗口内
		{3, 0, 10, 0},    // 已在窗口内
		{10, 0, 10, 1},   // 向下越界，窗口下移一行
		{15, 10, 10, 10}, // 仍在 [10,20) 窗口内
		{25, 10, 10, 16}, // 向下越界
		{2, 10, 10, 2},   // 向上越界
		{0, -5, 10, 0},   // 负 offset 收敛
		{10, 0, 0, 0},    // height<=0 不移动
		{10, 0, 1, 10},   // 单行视口
	}
	for _, c := range cases {
		if got := EnsureVisible(c.cursor, c.offset, c.height); got != c.want {
			t.Fatalf("EnsureVisible(%d,%d,%d) = %d, want %d", c.cursor, c.offset, c.height, got, c.want)
		}
	}
	// 窗口 resize 后重新收敛
	if got := EnsureVisible(20, 20, 5); got != 20 {
		t.Fatalf("resize 后 cursor=20 应在窗口内保持 offset=20，实际 %d", got)
	}
	if got := EnsureVisible(20, 20, 25); got != 20 {
		t.Fatalf("窗口变高后 offset 保持 20，实际 %d", got)
	}
}

func TestClampOffset(t *testing.T) {
	cases := []struct{ offset, rows, height, want int }{
		{-1, 100, 10, 0},
		{0, 100, 10, 0},
		{90, 100, 10, 90},
		{95, 100, 10, 90},
		{20, 5, 10, 0},
		{20, 5, 0, 0},
	}
	for _, c := range cases {
		if got := ClampOffset(c.offset, c.rows, c.height); got != c.want {
			t.Fatalf("ClampOffset(%d,%d,%d) = %d, want %d", c.offset, c.rows, c.height, got, c.want)
		}
	}
}
