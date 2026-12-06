package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	t.Setenv("TEST_PASSWORD", "s3cret")
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  listen: "127.0.0.1:32920"
  path: "/znet"
  password: "${TEST_PASSWORD}"
  tls:
    cert_file: "cert.pem"
    key_file: "key.pem"
  heartbeat:
    interval: 20s
    timeout: 90s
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
	if cfg.Server.Password != "s3cret" {
		t.Fatalf("password = %q", cfg.Server.Password)
	}
	if !cfg.Server.AllowTakeover {
		t.Fatal("allow_takeover default should be true")
	}
}

func TestServerNoTLS(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  listen: "127.0.0.1:0"
`)
	if _, err := LoadServer(cfgPath); err != nil {
		t.Fatal(err)
	}
}

func TestServerRejectsUnknownField(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  listen: "127.0.0.1:0"
  unknown: 1
`)
	if _, err := LoadServer(cfgPath); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
}

func TestServerRequiresBothCertAndKey(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "server.yaml")
	writeFile(t, cfgPath, `
server:
  tls:
    cert_file: "cert.pem"
`)
	if _, err := LoadServer(cfgPath); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadClient(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TEST_PASSWORD", "s3cret")
	cfgPath := filepath.Join(dir, "client.yaml")
	writeFile(t, cfgPath, `
device:
  name: "B"
server:
  url: "wss://example.com:32920/znet"
  password: "${TEST_PASSWORD}"
  tls:
    ca_file: "ca.pem"
publish:
  - name: "web"
    target: "127.0.0.1:8080"
mappings:
  - id: "map1"
    listen: "127.0.0.1:0"
    device: "A"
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

func TestNormalizeServerURL(t *testing.T) {
	cases := map[string]string{
		"":                                 "",
		"example.com":                      "wss://example.com:32920/znet",
		"example.com:443":                  "wss://example.com:443/znet",
		"example.com/znet":                 "wss://example.com:32920/znet",
		"https://example.com":              "wss://example.com/znet",
		"wss://example.com":                "wss://example.com/znet",
		"wss://example.com:32920/znet":     "wss://example.com:32920/znet",
		"wss://example.com:32920":          "wss://example.com:32920/znet",
		"ws://127.0.0.1:32920/custom-path": "ws://127.0.0.1:32920/custom-path",
	}
	for in, want := range cases {
		if got := NormalizeServerURL(in); got != want {
			t.Errorf("NormalizeServerURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPublishJSONMatchesFrontend 锁定暴露给前端的字段名，避免 yaml 标签导致 JSON 变成大写。
func TestPublishJSONMatchesFrontend(t *testing.T) {
	b, err := json.Marshal(Publish{Name: "web", Target: "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"name":"web"`) || !strings.Contains(string(b), `"target":"127.0.0.1:8080"`) {
		t.Fatalf("Publish JSON 字段名不符合前端约定: %s", b)
	}
}
