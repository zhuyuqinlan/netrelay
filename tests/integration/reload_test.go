package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/wsserver"
)

func TestConfigReloadUpdatesPassword(t *testing.T) {
	devA, cliA := newDevice(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	writeConfig := func(password string) {
		yaml := fmt.Sprintf(`
server:
  listen: "127.0.0.1:0"
  path: "/znet"
  password: "%s"
`, password)
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("one")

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
	cfgA.Server.Password = "one"
	a := clientcore.New(cfgA, quiet())
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(); a.Wait() })
	waitReady(t, a)

	writeConfig("two")
	if err := srv.ReloadConfig(path); err != nil {
		t.Fatal(err)
	}

	// 旧密码的新连接应被拒绝。
	_, cliOld := newDevice(t)
	cfgOld := clientConfig(cliOld, url)
	cfgOld.Server.Password = "one"
	// 只探测一次：默认 50ms 重连会在 800ms 内累计 5 次认证失败，
	// 触发服务端"同 IP 封禁 60s"，把后面使用新密码的连接一起挡掉。
	cfgOld.Server.Reconnect.MinDelay = config.Duration(5 * time.Second)
	oldCore := clientcore.New(cfgOld, quiet())
	if err := oldCore.Start(ctx); err != nil {
		t.Fatal(err)
	}
	oldCtx, oldCancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer oldCancel()
	if err := oldCore.WaitReady(oldCtx); err == nil {
		t.Fatal("old password unexpectedly accepted after reload")
	}
	_ = oldCore.Close()
	oldCore.Wait()

	// 新密码可以连接。
	_, cliNew := newDevice(t)
	cfgNew := clientConfig(cliNew, url)
	cfgNew.Server.Password = "two"
	newCore := clientcore.New(cfgNew, quiet())
	if err := newCore.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = newCore.Close(); newCore.Wait() })
	waitReady(t, newCore)

	_ = devA
}
