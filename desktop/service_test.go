package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestGenerateDevice(t *testing.T) {
	svc := NewService()
	got, err := svc.Request("device.generate", nil)
	if err != nil {
		t.Fatalf("device.generate: %v", err)
	}
	m := got.(map[string]any)
	id, _ := m["device_id"].(string)
	if !strings.HasPrefix(id, "dev_") {
		t.Fatalf("invalid device id: %+v", m)
	}
	// 连接凭证来自服务端启动密码，客户端不生成。
	if token, _ := m["token"].(string); token != "" {
		t.Fatalf("client should not generate a credential, got %q", token)
	}
}
