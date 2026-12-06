package main

import (
	"os"
	"path/filepath"
	"strings"
)

// resolveConfigPath 解析客户端配置路径：
// NETRELAY_CONFIG > --config > 可执行文件/当前目录 > 用户配置目录。
// 返回的第二个值表示文件是否已存在；不存在时返回建议的写入路径。
func resolveConfigPath() (string, bool) {
	if p := strings.TrimSpace(os.Getenv("NETRELAY_CONFIG")); p != "" {
		_, err := os.Stat(p)
		return p, err == nil
	}
	args := os.Args
	for i := 1; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			p := args[i+1]
			_, err := os.Stat(p)
			return p, err == nil
		}
		if rest, ok := strings.CutPrefix(args[i], "--config="); ok {
			_, err := os.Stat(rest)
			return rest, err == nil
		}
	}

	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "client.yaml"))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(cwd, "client.yaml"),
			filepath.Join(cwd, "configs", "client.yaml"),
		)
	}
	// 首次保存会写入用户配置目录；启动时必须同样查找，否则无法自动重连。
	userPath := ""
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		userPath = filepath.Join(dir, "netrelay", "client.yaml")
		candidates = append(candidates, userPath)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}

	// 没有现成配置时，优先写到用户配置目录，避免安装目录不可写。
	if userPath != "" {
		return userPath, false
	}
	if len(candidates) > 0 {
		return candidates[0], false
	}
	return "client.yaml", false
}
