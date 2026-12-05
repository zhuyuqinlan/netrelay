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
	if len(cfg.Devices) != 0 {
		t.Fatalf("devices should be optional, got %d", len(cfg.Devices))
	}
}
