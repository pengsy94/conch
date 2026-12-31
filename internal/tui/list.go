// Package tui 实现 conch 的终端用户界面（列表、表单与登录衔接）。
package tui

import (
	"sort"
	"strings"

	"conch/internal/store"
)

// RowKind 表示扁平化列表行的类型。
type RowKind int

const (
	RowKindGroup RowKind = iota
	RowKindServer
)

// RowGroup 是组标题行。
type RowGroup struct {
	Name      string // 空字符串表示未分组
	Count     int
	Collapsed bool
}

// Row 是扁平化视图模型中的一行，要么是组行，要么是服务器行。
type Row struct {
	Kind   RowKind
	Group  RowGroup
	Server *store.Server
}

// BuildRows 将服务器列表扁平化为可见行。纯函数，无副作用。
//
// 规则：
//   - 空 group_name 为"未分组"，永远排最后；其余组按 strings.ToLower 升序。
//   - 组内按 name（strings.ToLower）升序，id 兜底。
//   - 折叠组只产出组行；过滤模式下所有命中组强制展开，不受 collapsed 影响。
//   - 过滤大小写不敏感，匹配 name、host、group_name、username、note；
//     无命中的组隐藏，全部无命中时返回空切片。
func BuildRows(servers []*store.Server, collapsed map[string]bool, filter string) []Row {
	if len(servers) == 0 {
		return nil
	}
	query := strings.ToLower(filter)
	filtering := filter != ""

	grouped := make(map[string][]*store.Server)
	for _, s := range servers {
		if s == nil {
			continue
		}
		if filtering && !matchesFilter(s, query) {
			continue
		}
		grouped[s.GroupName] = append(grouped[s.GroupName], s)
	}
	if len(grouped) == 0 {
		return nil
	}

	groups := make([]string, 0, len(grouped))
	for name := range grouped {
		groups = append(groups, name)
	}
	sort.Slice(groups, func(i, j int) bool {
		gi, gj := groups[i], groups[j]
		if (gi == "") != (gj == "") {
			return gj == "" // 未分组（空串）永远靠后
		}
		li, lj := strings.ToLower(gi), strings.ToLower(gj)
		if li != lj {
			return li < lj
		}
		return gi < gj
	})

	var rows []Row
	for _, name := range groups {
		list := grouped[name]
		sort.SliceStable(list, func(i, j int) bool {
			ni, nj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
			if ni != nj {
				return ni < nj
			}
			return list[i].ID < list[j].ID
		})

		isCollapsed := !filtering && collapsed[name]
		rows = append(rows, Row{
			Kind: RowKindGroup,
			Group: RowGroup{
				Name:      name,
				Count:     len(list),
				Collapsed: isCollapsed,
			},
		})
		if isCollapsed {
			continue
		}
		for _, s := range list {
			rows = append(rows, Row{Kind: RowKindServer, Server: s})
		}
	}
	return rows
}

func matchesFilter(s *store.Server, lowerQuery string) bool {
	for _, field := range []string{s.Name, s.Host, s.GroupName, s.Username, s.Note} {
		if strings.Contains(strings.ToLower(field), lowerQuery) {
			return true
		}
	}
	return false
}

// ClampCursor 将光标收敛到 [0, n-1]；n <= 0 时返回 0。
func ClampCursor(cursor, n int) int {
	if n <= 0 {
		return 0
	}
	if cursor < 0 {
		return 0
	}
	if cursor >= n {
		return n - 1
	}
	return cursor
}

// EnsureVisible 返回保证 cursor 落在 [offset, offset+height) 内的新 offset。
func EnsureVisible(cursor, offset, height int) int {
	if height <= 0 {
		if offset < 0 {
			return 0
		}
		return offset
	}
	if cursor < 0 {
		cursor = 0
	}
	if offset < 0 {
		offset = 0
	}
	if cursor < offset {
		return cursor
	}
	if cursor >= offset+height {
		return cursor - height + 1
	}
	return offset
}

// ClampOffset 将视口偏移限制在有效范围内（内容不足一屏时归零）。
func ClampOffset(offset, rowCount, height int) int {
	if offset < 0 {
		offset = 0
	}
	if height <= 0 || rowCount <= height {
		return 0
	}
	maxOffset := rowCount - height
	if offset > maxOffset {
		return maxOffset
	}
	return offset
}
