package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestResolveConfigPathFindsUserConfig 确保首次保存到用户配置目录后，
// 下次启动能在同一位置发现配置并自动连接（回归：曾经只在候选写路径里使用该目录）。
func TestResolveConfigPathFindsUserConfig(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME 仅用于 Linux 测试")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("NETRELAY_CONFIG", "")
	want := filepath.Join(dir, "netrelay", "client.yaml")
	if err := os.MkdirAll(filepath.Dir(want), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(want, []byte("device:\n  name: test\nserver:\n  url: wss://example.com/znet\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, exists := resolveConfigPath()
	if !exists {
		t.Fatalf("应发现用户配置目录中的 client.yaml，返回 %q", got)
	}
	if got != want {
		t.Fatalf("配置路径 = %q, want %q", got, want)
	}
}

// TestFrontendServiceFQN 校验前端调用名与 Wails 实际注册的绑定名一致。
//
// 可执行文件中的 main 包 PkgPath 是 "main"（不是模块路径），因此 Wails 注册的
// 完全限定名是 main.Service.*。不要用 reflect.Type.PkgPath() 断言：go test 会以
// 模块路径编译该包，结果与真实二进制不同。
func TestFrontendServiceFQN(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("frontend", "src", "api.ts"))
	if err != nil {
		t.Fatalf("读取前端 api.ts 失败: %v", err)
	}
	if !strings.Contains(string(data), `const SERVICE = 'main.Service'`) {
		t.Fatal("frontend/src/api.ts 的 SERVICE 必须为 'main.Service'")
	}
}

func TestRequestBeforeConfig(t *testing.T) {
	svc := NewService()

	got, err := svc.Request("config.state", nil)
	if err != nil {
		t.Fatalf("config.state: %v", err)
	}
	state := got.(ConfigState)
	if state.Configured {
		t.Fatalf("expected unconfigured state, got %+v", state)
	}

	if _, err := svc.Request("status", nil); err != nil {
		t.Fatalf("status: %v", err)
	}
	if _, err := svc.Request("mappings.list", nil); err != nil {
		t.Fatalf("mappings.list: %v", err)
	}
	if _, err := svc.Request("nope", nil); err == nil {
		t.Fatal("expected error for unknown method")
	}
}
