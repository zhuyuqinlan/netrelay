package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/auth"
	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/wsserver"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newDevice(t *testing.T) (config.ServerDevice, config.ClientDevice) {
	t.Helper()
	id, err := auth.GenerateDeviceID()
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	server := config.ServerDevice{
		ID: id, Name: id, Token: token,
		Permissions: config.Permissions{AllowedOwners: []string{"*"}},
	}
	client := config.ClientDevice{
		ID: id, Name: id, Token: token,
	}
	return server, client
}

func serverConfig(devices ...config.ServerDevice) *config.Server {
	cfg := config.DefaultServer()
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Server.Heartbeat.Interval = config.Duration(200 * time.Millisecond)
	cfg.Server.Heartbeat.Timeout = config.Duration(2 * time.Second)
	cfg.Server.Limits.StreamWindowBytes = 256 * 1024
	cfg.Server.Limits.WindowUpdateThreshold = 64 * 1024
	cfg.Devices = devices
	return cfg
}

func clientConfig(dev config.ClientDevice, url string) *config.Client {
	cfg := config.DefaultClient()
	cfg.Device = dev
	cfg.Server.URL = url
	cfg.Server.ConnectTimeout = config.Duration(3 * time.Second)
	cfg.Server.HeartbeatInterval = config.Duration(200 * time.Millisecond)
	cfg.Server.Reconnect.MinDelay = config.Duration(50 * time.Millisecond)
	cfg.Server.Reconnect.MaxDelay = config.Duration(500 * time.Millisecond)
	return cfg
}

type fixture struct {
	srv   *wsserver.Server
	url   string
	ctx   context.Context
	stop  context.CancelFunc
	cores []*clientcore.Core
}

func startServer(t *testing.T, devices ...config.ServerDevice) *fixture {
	t.Helper()
	return startServerWith(t, nil, devices...)
}

func startServerWith(t *testing.T, tweak func(*config.Server), devices ...config.ServerDevice) *fixture {
	t.Helper()
	cfg := serverConfig(devices...)
	if tweak != nil {
		tweak(cfg)
	}
	srv, err := wsserver.New(cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &fixture{
		srv:  srv,
		url:  "ws://" + srv.Addr().String() + "/znet",
		ctx:  ctx,
		stop: cancel,
	}
}

func (f *fixture) addClient(t *testing.T, cfg *config.Client) *clientcore.Core {
	t.Helper()
	core := clientcore.New(cfg, quiet())
	if err := core.Start(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.cores = append(f.cores, core)
	return core
}

func (f *fixture) close(t *testing.T) {
	t.Helper()
	for _, c := range f.cores {
		_ = c.Close()
	}
	waitDone := make(chan struct{})
	go func() {
		for _, c := range f.cores {
			c.Wait()
		}
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(10 * time.Second):
		t.Error("client core goroutines did not exit within 10s")
	}
	f.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.srv.Close(ctx); err != nil {
		t.Logf("server close: %v", err)
	}
}

func waitReady(t *testing.T, core *clientcore.Core) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := core.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, addr, path string) (string, error) {
	t.Helper()
	// 禁用 keep-alive：映射是 TCP 隧道，复用连接会绕过“服务已撤销/离线”的检查。
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	resp, err := client.Get("http://" + addr + path)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestRelayEndToEnd(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	devC, cliC := newDevice(t)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		fmt.Fprintf(w, "A:%s", q)
	}))
	defer target.Close()
	targetAddr := strings.TrimPrefix(target.URL, "http://")

	f := startServer(t, devA, devB, devC)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{
		{Name: "web", Target: targetAddr, Access: "public"},
		{Name: "secret", Target: targetAddr, Access: "private"},
	}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{
		{ID: "map-web", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"},
		{ID: "map-secret", Listen: "127.0.0.1:0", Device: devA.ID, Service: "secret"},
	}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	webB := b.MappingAddr("map-web")
	secretB := b.MappingAddr("map-secret")
	if webB == "" || secretB == "" {
		t.Fatalf("mapping addresses missing: %q %q", webB, secretB)
	}

	cfgC := clientConfig(cliC, f.url)
	cfgC.Mappings = []config.Mapping{
		{ID: "map-web", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"},
	}
	c := f.addClient(t, cfgC)
	waitReady(t, c)
	webC := c.MappingAddr("map-web")

	if got, err := get(t, webB, "/?q=b"); err != nil || got != "A:b" {
		t.Fatalf("B request: %q %v", got, err)
	}
	if got, err := get(t, webC, "/?q=c"); err != nil || got != "A:c" {
		t.Fatalf("C request: %q %v", got, err)
	}

	if body, err := get(t, secretB, "/"); err == nil && body != "" {
		t.Fatalf("private service should be inaccessible, got %q", body)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		addr := webB
		if i%2 == 0 {
			addr = webC
		}
		go func(i int, addr string) {
			defer wg.Done()
			got, err := get(t, addr, fmt.Sprintf("/?q=%d", i))
			if err != nil {
				errs <- err
				return
			}
			if got != fmt.Sprintf("A:%d", i) {
				errs <- fmt.Errorf("request %d got %q", i, got)
			}
		}(i, addr)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestWrongPasswordCannotConnect(t *testing.T) {
	devA, cliA := newDevice(t)
	f := startServerWith(t, func(cfg *config.Server) { cfg.Server.Password = "correct-password" }, devA)
	defer f.close(t)

	// 客户端使用错误的凭证（cliA.Token 不是服务端密码）。
	cfg := clientConfig(cliA, f.url)
	core := f.addClient(t, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	if err := core.WaitReady(ctx); err == nil {
		t.Fatal("wrong password unexpectedly became ready")
	}
}

func TestSharedPasswordAuth(t *testing.T) {
	devA, cliA := newDevice(t)
	f := startServerWith(t, func(cfg *config.Server) { cfg.Server.Password = "s3cret-pass" }, devA)
	defer f.close(t)

	cliA.Token = "s3cret-pass"
	core := f.addClient(t, clientConfig(cliA, f.url))
	waitReady(t, core)
}

func TestOpenModeWithoutCredential(t *testing.T) {
	devA, cliA := newDevice(t)
	// 服务端未设置密码且设备未配置 token：无需凭证即可连接。
	devA.Token = ""
	cliA.Token = ""
	f := startServer(t, devA)
	defer f.close(t)

	core := f.addClient(t, clientConfig(cliA, f.url))
	waitReady(t, core)
}

func TestServiceNotVisibleToUnauthorizedDevice(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	// B 的设备级权限只允许访问 C；A 的设备不在允许列表内。
	devB.Permissions.AllowedOwners = []string{"dev_other_owner"}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("A"))
	}))
	defer target.Close()

	f := startServer(t, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{{Name: "web", Target: strings.TrimPrefix(target.URL, "http://"), Access: "public"}}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{{ID: "m", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"}}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	if body, err := get(t, b.MappingAddr("m"), "/"); err == nil && body != "" {
		t.Fatalf("unexpected access: %q", body)
	}
}

func TestServerAddrIsSingleTCP(t *testing.T) {
	devA, _ := newDevice(t)
	f := startServer(t, devA)
	defer f.close(t)
	addr, ok := f.srv.Addr().(*net.TCPAddr)
	if !ok || addr.Port == 0 {
		t.Fatalf("unexpected addr %v", f.srv.Addr())
	}
	if protocol.SubProtocol == "" {
		t.Fatal("missing subprotocol")
	}
}

func echoServer(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return ln
}

func TestConcurrentRawTCPIntegrity(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)

	ln := echoServer(t)
	defer ln.Close()

	f := startServer(t, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{{Name: "raw", Target: ln.Addr().String(), Access: "public"}}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{{ID: "raw", Listen: "127.0.0.1:0", Device: devA.ID, Service: "raw"}}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	addr := b.MappingAddr("raw")
	if addr == "" {
		t.Fatal("missing mapping address")
	}

	const streams = 10
	const size = 256 * 1024
	payload := make([]byte, size)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, streams)
	for i := 0; i < streams; i++ {
		go func() {
			conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
			if err != nil {
				errc <- err
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
			if _, err := conn.Write(payload); err != nil {
				errc <- err
				return
			}
			got := make([]byte, size)
			if _, err := io.ReadFull(conn, got); err != nil {
				errc <- err
				return
			}
			if !bytes.Equal(got, payload) {
				errc <- fmt.Errorf("payload mismatch")
				return
			}
			errc <- nil
		}()
	}
	for i := 0; i < streams; i++ {
		if err := <-errc; err != nil {
			t.Fatal(err)
		}
	}
}

func TestServiceIDStableAcrossReconnect(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("stable"))
	}))
	defer target.Close()
	targetAddr := strings.TrimPrefix(target.URL, "http://")

	f := startServer(t, devA, devB)
	defer f.close(t)

	pub := []config.Publish{{Name: "web", Target: targetAddr, Access: "public"}}
	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = pub
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{{ID: "web", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"}}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	addr := b.MappingAddr("web")

	if body, err := get(t, addr, "/"); err != nil || body != "stable" {
		t.Fatalf("first request: %q %v", body, err)
	}

	// 模拟 A 断线重连：同一设备 ID/Token 重新发布同名服务。
	_ = a.Close()
	a.Wait()
	cfgA2 := clientConfig(cliA, f.url)
	cfgA2.Publish = pub
	a2 := f.addClient(t, cfgA2)
	waitReady(t, a2)

	deadline := time.Now().Add(5 * time.Second)
	for {
		body, err := get(t, addr, "/")
		if err == nil && body == "stable" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mapping did not recover after reconnect: %q %v", body, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
