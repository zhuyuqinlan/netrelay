package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/wsserver"
)

func makeCerts(t *testing.T, dir string) (certFile, keyFile, caFile string) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "NetRelay Test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	srvKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srvTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caCert, &srvKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(srvKey)
	if err != nil {
		t.Fatal(err)
	}

	caFile = filepath.Join(dir, "ca.pem")
	certFile = filepath.Join(dir, "server.pem")
	keyFile = filepath.Join(dir, "server-key.pem")
	writePEM(t, caFile, "CERTIFICATE", caDER)
	writePEM(t, certFile, "CERTIFICATE", srvDER)
	writePEM(t, keyFile, "EC PRIVATE KEY", keyDER)
	return certFile, keyFile, caFile
}

func writePEM(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTLSServerWithRelativePaths(t *testing.T) {
	dir := t.TempDir()
	_, _, caFile := makeCerts(t, dir)
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("tls-A"))
	}))
	defer target.Close()

	serverYAML := fmt.Sprintf(`
server:
  listen: "127.0.0.1:0"
  path: "/znet"
  tls:
    cert_file: "%s"
    key_file: "%s"
devices:
  - id: "%s"
    token: "%s"
    permissions:
      allowed_owners: ["*"]
  - id: "%s"
    token: "%s"
    permissions:
      allowed_owners: ["*"]
`, filepath.Base(dir+"/server.pem"), filepath.Base(dir+"/server-key.pem"), devA.ID, devA.Token, devB.ID, devB.Token)
	serverPath := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(serverPath, []byte(serverYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadServer(serverPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.TLS.CertFile != filepath.Join(dir, "server.pem") {
		t.Fatalf("relative cert not resolved: %q", cfg.Server.TLS.CertFile)
	}
	srv, err := wsserver.New(cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_ = srv.Close(cctx)
	}()

	url := "wss://" + srv.Addr().String() + "/znet"
	clientYAML := fmt.Sprintf(`
device:
  id: "%s"
  name: "A"
  token: "%s"
server:
  url: "%s"
  tls:
    ca_file: "%s"
publish:
  - name: "web"
    target: "%s"
    access: "public"
`, cliA.ID, cliA.Token, url, filepath.Base(caFile), strings.TrimPrefix(target.URL, "http://"))
	clientPath := filepath.Join(dir, "client-a.yaml")
	if err := os.WriteFile(clientPath, []byte(clientYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgA, err := config.LoadClient(clientPath)
	if err != nil {
		t.Fatal(err)
	}
	a := clientcore.New(cfgA, quiet())
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close(); a.Wait() }()
	waitReady(t, a)

	cfgB := clientConfig(cliB, url)
	cfgB.Server.TLS.CAFile = caFile
	cfgB.Mappings = []config.Mapping{{ID: "m", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"}}
	b := clientcore.New(cfgB, quiet())
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close(); b.Wait() }()
	waitReady(t, b)

	body, err := get(t, b.MappingAddr("m"), "/")
	if err != nil {
		t.Fatal(err)
	}
	if body != "tls-A" {
		t.Fatalf("got %q", body)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTLSCertificateReload(t *testing.T) {
	dir := t.TempDir()
	cert1, key1, ca1 := makeCerts(t, dir)
	dir2 := t.TempDir()
	cert2, key2, ca2 := makeCerts(t, dir2)

	dev1, cli1 := newDevice(t)
	dev2, cli2 := newDevice(t)
	dev3, cli3 := newDevice(t)

	serverYAML := fmt.Sprintf(`
server:
  listen: "127.0.0.1:0"
  path: "/znet"
  tls:
    cert_file: "%s"
    key_file: "%s"
devices:
  - id: "%s"
    token: "%s"
  - id: "%s"
    token: "%s"
  - id: "%s"
    token: "%s"
`, cert1, key1, dev1.ID, dev1.Token, dev2.ID, dev2.Token, dev3.ID, dev3.Token)
	serverPath := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(serverPath, []byte(serverYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadServer(serverPath)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := wsserver.New(cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_ = srv.Close(cctx)
	}()
	url := "wss://" + srv.Addr().String() + "/znet"

	start := func(cli config.ClientDevice, ca string) *clientcore.Core {
		cfg := clientConfig(cli, url)
		cfg.Server.TLS.CAFile = ca
		core := clientcore.New(cfg, quiet())
		if err := core.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = core.Close(); core.Wait() })
		return core
	}

	first := start(cli1, ca1)
	waitReady(t, first)

	// 替换证书并热加载。
	copyFile(t, cert2, cert1)
	copyFile(t, key2, key1)
	if err := srv.Reload(); err != nil {
		t.Fatal(err)
	}

	// 只信任新 CA 的客户端应能完成新握手。
	second := start(cli2, ca2)
	waitReady(t, second)

	// 只信任旧 CA 的新连接应被拒绝。
	third := start(cli3, ca1)
	wctx, wcancel := context.WithTimeout(context.Background(), time.Second)
	defer wcancel()
	if err := third.WaitReady(wctx); err == nil {
		t.Fatal("old CA client unexpectedly connected after reload")
	}
}
