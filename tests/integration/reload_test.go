package integration

import (
	"context"
	"fmt"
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

func TestConfigReloadUpdatesDeviceACL(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("reloaded"))
	}))
	defer target.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	writeConfig := func(owners string) {
		yaml := fmt.Sprintf(`
server:
  listen: "127.0.0.1:0"
  path: "/znet"
devices:
  - id: "%s"
    token: "%s"
    permissions:
      allowed_owners: ["*"]
  - id: "%s"
    token: "%s"
    permissions:
      allowed_owners: [%s]
`, devA.ID, devA.Token, devB.ID, devB.Token, owners)
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(`"dev_other"`)

	cfg, err := config.LoadServer(path)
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
	url := "ws://" + srv.Addr().String() + "/znet"

	cfgA := clientConfig(cliA, url)
	cfgA.Publish = []config.Publish{{Name: "web", Target: strings.TrimPrefix(target.URL, "http://"), Access: "public"}}
	a := clientcore.New(cfgA, quiet())
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(); a.Wait() })
	waitReady(t, a)

	cfgB := clientConfig(cliB, url)
	cfgB.Mappings = []config.Mapping{{ID: "web", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"}}
	b := clientcore.New(cfgB, quiet())
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(); b.Wait() })
	waitReady(t, b)
	addr := b.MappingAddr("web")

	if body, err := get(t, addr, "/"); err == nil && body != "" {
		t.Fatalf("B should be denied before reload, got %q", body)
	}

	writeConfig(`"*"`)
	if err := srv.ReloadConfig(path); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		body, err := get(t, addr, "/")
		if err == nil && body == "reloaded" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("B still denied after reload: %q %v", body, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
