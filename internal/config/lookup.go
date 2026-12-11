package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// systemConfigDir 是系统级默认配置目录，由 deb/rpm 包安装默认配置。
// 定义为变量以便测试覆盖；用户配置（~/.config/netrelay）优先于它。
var systemConfigDir = "/etc/netrelay"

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
//  9. 系统配置 /etc/netrelay/server.yaml
//
// 显式路径与环境变量指向的文件不存在时直接报错，不会静默回退；
// 其余候选都不存在时返回包含已搜索路径的错误。
func FindServerConfig(explicit string) (string, error) {
	return findConfig("server", explicit)
}

// FindClientConfig 解析命令行客户端配置文件路径，查找规则与 FindServerConfig 一致，
// 文件名换成 client.yaml，系统默认配置为 /etc/netrelay/client.yaml。
func FindClientConfig(explicit string) (string, error) {
	return findConfig("client", explicit)
}

// findConfig 按约定顺序查找 <name>.yaml。
func findConfig(name, explicit string) (string, error) {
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
			filepath.Join(cwd, name+".yaml"),
			filepath.Join(cwd, name+".local.yaml"),
			filepath.Join(cwd, "configs", name+".yaml"),
			filepath.Join(cwd, "configs", name+".local.yaml"),
		)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), name+".yaml"))
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		candidates = append(candidates, filepath.Join(dir, "netrelay", name+".yaml"))
	}
	if systemConfigDir != "" {
		candidates = append(candidates, filepath.Join(systemConfigDir, name+".yaml"))
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("config: %s config not found; searched %s (use -config or NETRELAY_CONFIG)", name, strings.Join(candidates, ", "))
}
