package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/auth"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/logging"
	"github.com/zhuyuqinlan/netrelay/internal/version"
	"github.com/zhuyuqinlan/netrelay/internal/wsserver"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "gen-token":
			token, err := auth.GenerateToken()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(token)
			return
		case "gen-device":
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
	}

	var configPath string
	var showVersion bool
	flag.StringVar(&configPath, "config", "", "path to server config (default: discover server.yaml)")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()
	if showVersion {
		b, _ := json.Marshal(version.Get("netrelay-server"))
		fmt.Println(string(b))
		return
	}
	configPath, err := config.FindServerConfig(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cfg, err := config.LoadServer(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	log := logging.New(cfg.Server.Log, "server")
	srv, err := wsserver.New(cfg, log)
	if err != nil {
		log.Error("init failed", "err", err)
		os.Exit(1)
	}
	if err := srv.Start(); err != nil {
		log.Error("start failed", "err", err)
		os.Exit(1)
	}
	authMode := "password"
	if cfg.Server.Password == "" {
		authMode = "open"
	}
	log.Info("netrelay-server started", "version", version.String("netrelay-server"), "config", configPath, "auth", authMode)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-hup:
				if err := srv.ReloadConfig(configPath); err != nil {
					log.Error("configuration reload failed", "err", err)
				}
			}
		}
	}()

	select {
	case <-ctx.Done():
		log.Info("shutdown requested")
	case err := <-srv.Errors():
		log.Error("server error", "err", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Close(shutdownCtx); err != nil {
		log.Error("shutdown", "err", err)
	}
}
