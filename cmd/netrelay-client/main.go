// netrelay-client 是 NetRelay 的命令行客户端。
//
// 用法：
//
//	netrelay-client -config <path>
//
// 未指定 -config 时按统一规则查找 client.yaml：
// 当前目录 -> 可执行文件目录 -> ~/.config/netrelay -> /etc/netrelay。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/logging"
	"github.com/zhuyuqinlan/netrelay/internal/version"
)

func main() {
	var configPath string
	var showVersion bool
	flag.StringVar(&configPath, "config", "", "path to client config (default: discover client.yaml)")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()

	if showVersion {
		b, _ := json.Marshal(version.Get("netrelay-client"))
		fmt.Println(string(b))
		return
	}

	configPath, err := config.FindClientConfig(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cfg, err := config.LoadClient(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	log := logging.New(cfg.Log, "client")
	core := clientcore.New(cfg, log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := core.Start(ctx); err != nil {
		log.Error("start failed", "err", err)
		os.Exit(1)
	}
	log.Info("netrelay-client started",
		"version", version.String("netrelay-client"),
		"config", configPath,
		"device", cfg.Device.Name,
		"server", cfg.Server.URL,
	)
	for _, m := range core.Mappings() {
		if !m.Enabled {
			log.Info("mapping disabled", "mapping", m.ID, "listen", m.Listen)
			continue
		}
		log.Info("mapping listening",
			"mapping", m.ID,
			"listen", m.Addr,
			"device", m.Device,
			"service", m.Service,
		)
	}

	<-ctx.Done()
	log.Info("shutdown requested")
	if err := core.Close(); err != nil {
		log.Error("shutdown", "err", err)
	}
	core.Wait()
}
