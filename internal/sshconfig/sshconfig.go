// Package sshconfig 解析 OpenSSH 客户端配置文件（~/.ssh/config）。
package sshconfig

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// Entry 是从 ssh config 中解析出的一个 Host 条目。
type Entry struct {
	Alias        string
	HostName     string
	Port         int
	User         string
	IdentityFile string
	Group        string
}

// GroupFromAlias 按 Host 别名前缀推导分组：取首个 `.`、`-`、`_` 之前的部分；无分隔符返回空（未分组）。
func GroupFromAlias(alias string) string {
	idx := strings.IndexAny(alias, ".-_")
	if idx <= 0 {
		return ""
	}
	return alias[:idx]
}

type blockOptions struct {
	hostName string
	user     string
	identity string
	port     int
	portSet  bool
}

func mergeOptions(defaults, current blockOptions) blockOptions {
	out := defaults
	if out.port <= 0 {
		out.port = 22
	}
	if current.hostName != "" {
		out.hostName = current.hostName
	}
	if current.user != "" {
		out.user = current.user
	}
	if current.identity != "" {
		out.identity = current.identity
	}
	if current.portSet {
		out.port = current.port
	}
	return out
}

// Parse 从 r 解析 ssh config；支持 Host、HostName、User、Port、IdentityFile，
// 忽略通配符 Host（含 * ? !）与 Match 块。
func Parse(r io.Reader) ([]Entry, error) {
	defaults := blockOptions{port: 22}
	current := blockOptions{port: 22}
	var patterns []string
	inBlock := false
	skipBlock := false
	seen := make(map[string]bool)
	home := homeDir()
	defaultUser := currentUsername()
	var entries []Entry

	finalize := func() {
		if len(patterns) == 0 || skipBlock {
			patterns = nil
			return
		}
		merged := mergeOptions(defaults, current)
		for _, alias := range patterns {
			if alias == "" || seen[alias] || strings.ContainsAny(alias, "*?!") {
				continue
			}
			host := merged.hostName
			if host == "" {
				host = alias
			}
			userName := merged.user
			if userName == "" {
				userName = defaultUser
			}
			port := merged.port
			if port <= 0 || port > 65535 {
				port = 22
			}
			entries = append(entries, Entry{
				Alias:        alias,
				HostName:     host,
				Port:         port,
				User:         userName,
				IdentityFile: expandHome(merged.identity, home),
				Group:        GroupFromAlias(alias),
			})
			seen[alias] = true
		}
		patterns = nil
	}

	scanner := bufio.NewScanner(r)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = stripInlineComment(line)
		if line == "" {
			continue
		}
		key, value, err := splitDirective(line)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行解析失败: %w", lineNo, err)
		}
		lowerKey := strings.ToLower(key)
		switch lowerKey {
		case "host":
			finalize()
			inBlock = true
			skipBlock = false
			current = blockOptions{port: 22}
			patterns = strings.Fields(value)
			continue
		case "match":
			finalize()
			inBlock = true
			skipBlock = true
			current = blockOptions{port: 22}
			patterns = nil
			continue
		}

		var target *blockOptions
		if !inBlock {
			target = &defaults
		} else {
			if skipBlock {
				continue
			}
			target = &current
		}
		switch lowerKey {
		case "hostname":
			target.hostName = value
		case "user":
			target.user = value
		case "port":
			port, err := strconv.Atoi(value)
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("第 %d 行端口无效: %q", lineNo, value)
			}
			target.port = port
			target.portSet = true
		case "identityfile":
			target.identity = value
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取 ssh config 失败: %w", err)
	}
	finalize()
	return entries, nil
}

// ParseFile 解析指定路径的 ssh config 文件。
func ParseFile(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Parse(f)
}

// stripInlineComment 去除引号外的行内注释（空白后跟 # 开始），保留引号内的 #。
func stripInlineComment(line string) string {
	runes := []rune(line)
	var quote rune
	escaped := false
	prevSpace := true
	for i, r := range runes {
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if r == quote {
				quote = 0
			}
			prevSpace = false
			continue
		}
		switch r {
		case '"', '\'':
			quote = r
			prevSpace = false
		case '#':
			if prevSpace {
				return strings.TrimSpace(string(runes[:i]))
			}
			prevSpace = false
		default:
			prevSpace = r == ' ' || r == '\t'
		}
	}
	return strings.TrimSpace(line)
}

func splitDirective(line string) (key, value string, err error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", "", fmt.Errorf("空行")
	}
	idx := strings.IndexAny(line, " \t=")
	if idx < 0 {
		return line, "", nil
	}
	key = line[:idx]
	value = strings.TrimSpace(line[idx:])
	value = strings.TrimLeft(value, "= \t")
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		}
	}
	return key, value, nil
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") && home != "" {
		return filepath.Join(home, strings.TrimPrefix(p, "~/"))
	}
	return p
}

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func currentUsername() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return "root"
}
