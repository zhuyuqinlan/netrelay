package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhuyuqinlan/netrelay/internal/auth"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadServerRelativeTLSAndEnv(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "cert.pem"), "cert")
	writeFile(t, filepath.Join(dir, "key.pem"), "key")
	token, _ := auth.GenerateToken()
	t.Setenv("TEST_TOKEN_A", token)
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  listen: "127.0.0.1:32920"
  path: "/znet"
  tls:
    cert_file: "cert.pem"
    key_file: "key.pem"
  heartbeat:
    interval: 20s
    timeout: 90s
devices:
  - id: "dev_aaaaaaaaaaaaaaaaaaaaaaaaaa"
    name: "A"
    token: "${TEST_TOKEN_A}"
    permissions:
      publish: true
      allowed_owners: ["*"]
`)
	cfg, err := LoadServer(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigDir != dir {
		t.Fatalf("config dir %q", cfg.ConfigDir)
	}
	if cfg.Server.TLS.CertFile != filepath.Join(dir, "cert.pem") {
		t.Fatalf("cert path %q", cfg.Server.TLS.CertFile)
	}
	if cfg.Devices[0].Permissions.MaxServices != cfg.Server.Limits.MaxServicesPerDevice {
		t.Fatal("max services default not applied")
	}
	if !cfg.Server.AllowTakeover {
		t.Fatal("allow_takeover default should be true")
	}
}

func TestServerNoTLS(t *testing.T) {
	dir := t.TempDir()
	token, _ := auth.GenerateToken()
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  listen: "127.0.0.1:0"
devices:
  - id: "dev_aaaaaaaaaaaaaaaaaaaaaaaaaa"
    token: "`+token+`"
`)
	if _, err := LoadServer(cfgPath); err != nil {
		t.Fatal(err)
	}
}

func TestServerRejectsUnknownField(t *testing.T) {
	dir := t.TempDir()
	token, _ := auth.GenerateToken()
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  listen: "127.0.0.1:0"
  unknown: 1
devices:
  - id: "dev_aaaaaaaaaaaaaaaaaaaaaaaaaa"
    token: "`+token+`"
`)
	if _, err := LoadServer(cfgPath); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
}

func TestServerRequiresBothCertAndKey(t *testing.T) {
	dir := t.TempDir()
	token, _ := auth.GenerateToken()
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  tls:
    cert_file: "cert.pem"
devices:
  - id: "dev_aaaaaaaaaaaaaaaaaaaaaaaaaa"
    token: "`+token+`"
`)
	if _, err := LoadServer(cfgPath); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadClient(t *testing.T) {
	dir := t.TempDir()
	token, _ := auth.GenerateToken()
	t.Setenv("TEST_TOKEN_B", token)
	cfgPath := filepath.Join(dir, "client.yaml")
	writeFile(t, cfgPath, `
device:
  id: "dev_bbbbbbbbbbbbbbbbbbbbbbbbbb"
  name: "B"
  token: "${TEST_TOKEN_B}"
server:
  url: "wss://example.com:32920/znet"
  tls:
    ca_file: "ca.pem"
publish:
  - name: "web"
    target: "127.0.0.1:8080"
    access: "allowlist"
    allowed_devices: ["dev_aaaaaaaaaaaaaaaaaaaaaaaaaa"]
mappings:
  - id: "map1"
    listen: "127.0.0.1:0"
    device: "dev_aaaaaaaaaaaaaaaaaaaaaaaaaa"
    service: "web"
`)
	cfg, err := LoadClient(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.TLS.CAFile != filepath.Join(dir, "ca.pem") {
		t.Fatalf("ca path %q", cfg.Server.TLS.CAFile)
	}
	if !cfg.Mappings[0].IsEnabled() {
		t.Fatal("mapping should default enabled")
	}
	if cfg.Server.HeartbeatInterval.D().String() != "20s" {
		t.Fatalf("heartbeat %v", cfg.Server.HeartbeatInterval.D())
	}
}
