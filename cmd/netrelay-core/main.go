package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/auth"
	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/ipcservice"
	"github.com/zhuyuqinlan/netrelay/internal/logging"
	"github.com/zhuyuqinlan/netrelay/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "gen-device" {
		id, err := auth.GenerateDeviceID()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		token, err := auth.GenerateToken()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("device_id: %s\ntoken: %s\n", id, token)
		return
	}

	var configPath string
	var ipcMode string
	var showVersion bool
	flag.StringVar(&configPath, "config", "", "path to client config")
	flag.StringVar(&ipcMode, "ipc", "", "IPC mode: stdio (empty disables IPC)")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()
	if showVersion {
		b, _ := json.Marshal(version.Get("netrelay-core"))
		fmt.Println(string(b))
		return
	}
	if configPath == "" {
		fmt.Fprintln(os.Stderr, "usage: netrelay-core -config <client.yaml>")
		os.Exit(2)
	}
	cfg, err := config.LoadClient(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	mode := strings.ToLower(strings.TrimSpace(ipcMode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(cfg.IPC.Mode))
	}
	if mode != "" && mode != "stdio" {
		fmt.Fprintf(os.Stderr, "unsupported ipc mode %q (only stdio)\n", mode)
		os.Exit(2)
	}

	// 日志环形缓冲供 IPC 查询；stdout 在 stdio 模式只允许协议消息。
	ring := logging.NewRing(2000)
	log := logging.NewWithRing(cfg.Log, "client", ring)
	core := clientcore.New(cfg, log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := core.Start(ctx); err != nil {
		log.Error("start failed", "err", err)
		os.Exit(1)
	}
	log.Info("netrelay-core started", "version", version.String("netrelay-core"), "ipc", mode)

	if mode == "stdio" {
		svc := ipcservice.New(core, cfg, configPath, os.Stdin, os.Stdout, log, ring)
		if err := svc.Serve(ctx); err != nil {
			log.Error("ipc serve failed", "err", err)
		}
	} else {
		<-ctx.Done()
	}
	log.Info("shutdown requested")
	_ = core.Close()

	done := make(chan struct{})
	go func() {
		core.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		log.Warn("shutdown timed out")
	}
}
