package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func touch(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("server:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindServerConfigExplicit(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "custom.yaml")
	got, err := FindServerConfig(want)
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindServerConfigEnv(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "env.yaml")
	t.Setenv("NETRELAY_CONFIG", want)
	got, err := FindServerConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindServerConfigCurrentDir(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "server.yaml")
	t.Chdir(dir)
	got, err := FindServerConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindServerConfigLocalYAML(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "server.local.yaml")
	t.Chdir(dir)
	got, err := FindServerConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindServerConfigConfigsDir(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "configs/server.yaml")
	t.Chdir(dir)
	got, err := FindServerConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindServerConfigMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateSystemConfig(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := FindServerConfig("")
	if err == nil || !strings.Contains(err.Error(), "server config not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFindServerConfigExplicitMissing(t *testing.T) {
	_, err := FindServerConfig(filepath.Join(t.TempDir(), "nope.yaml"))
	if err == nil {
		t.Fatal("expected error")
	}
}

// isolateSystemConfig 把系统配置目录指向空目录，避免宿主机上真实安装的
// /etc/netrelay/*.yaml 影响查找结果。
func isolateSystemConfig(t *testing.T) {
	t.Helper()
	old := systemConfigDir
	systemConfigDir = filepath.Join(t.TempDir(), "etc")
	t.Cleanup(func() { systemConfigDir = old })
}

func TestFindServerConfigUserOverridesSystem(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateSystemConfig(t)
	touch(t, systemConfigDir, "server.yaml")

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	want := touch(t, home, filepath.Join("netrelay", "server.yaml"))

	got, err := FindServerConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestFindServerConfigSystemFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateSystemConfig(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	want := touch(t, systemConfigDir, "server.yaml")

	got, err := FindServerConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestFindClientConfigExplicit(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "custom.yaml")
	got, err := FindClientConfig(want)
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindClientConfigCurrentDir(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "client.yaml")
	t.Chdir(dir)
	got, err := FindClientConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindClientConfigEnv(t *testing.T) {
	dir := t.TempDir()
	want := touch(t, dir, "env-client.yaml")
	t.Setenv("NETRELAY_CONFIG", want)
	got, err := FindClientConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindClientConfigUserOverridesSystem(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateSystemConfig(t)
	touch(t, systemConfigDir, "client.yaml")

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	want := touch(t, home, filepath.Join("netrelay", "client.yaml"))

	got, err := FindClientConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestFindClientConfigSystemFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateSystemConfig(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	want := touch(t, systemConfigDir, "client.yaml")

	got, err := FindClientConfig("")
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestFindClientConfigMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateSystemConfig(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := FindClientConfig("")
	if err == nil || !strings.Contains(err.Error(), "client config not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadServerPasswordFromYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "server.yaml")
	content := `server:
  listen: "127.0.0.1:0"
  path: "/znet"
  password: "cfg-pass"
`
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadServer(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Password != "cfg-pass" {
		t.Fatalf("password = %q", cfg.Server.Password)
	}
}
