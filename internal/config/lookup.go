package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FindServerConfig 解析服务端配置文件路径。
//
// 查找顺序：
//  1. 命令行显式指定的路径（-config / --config）
//  2. 环境变量 NETRELAY_CONFIG
//  3. 当前目录 server.yaml
//  4. 当前目录 server.local.yaml
//  5. 当前目录 configs/server.yaml
//  6. 当前目录 configs/server.local.yaml
//  7. 可执行文件同目录 server.yaml
//  8. 用户配置目录 ~/.config/netrelay/server.yaml
//
// 显式路径与环境变量指向的文件不存在时直接报错，不会静默回退；
// 其余候选都不存在时返回包含已搜索路径的错误。
func FindServerConfig(explicit string) (string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("config: %s: %w", p, err)
		}
		return p, nil
	}
	if p := strings.TrimSpace(os.Getenv("NETRELAY_CONFIG")); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("config: NETRELAY_CONFIG=%s: %w", p, err)
		}
		return p, nil
	}

	var candidates []string
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(cwd, "server.yaml"),
			filepath.Join(cwd, "server.local.yaml"),
			filepath.Join(cwd, "configs", "server.yaml"),
			filepath.Join(cwd, "configs", "server.local.yaml"),
		)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "server.yaml"))
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		candidates = append(candidates, filepath.Join(dir, "netrelay", "server.yaml"))
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("config: server config not found; searched %s (use -config or NETRELAY_CONFIG)", strings.Join(candidates, ", "))
}
