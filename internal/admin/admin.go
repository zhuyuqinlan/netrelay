// Package admin 提供只读的 Unix Socket 管理接口，不新增 TCP 端口。
package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// Snapshot 是管理接口返回的运行状态。
type Snapshot struct {
	Status        string `json:"status"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	Sessions      int    `json:"sessions"`
	Devices       int    `json:"devices"`
	OnlineDevices int    `json:"online_devices"`
	Services      int    `json:"services"`
}

// Server 在 Unix Socket 上暴露 /healthz 与 /stats。
type Server struct {
	path     string
	provider func() Snapshot
	log      *slog.Logger

	mu      sync.Mutex
	ln      net.Listener
	httpSrv *http.Server
}

// New 创建管理接口；path 为空表示不启用。
func New(path string, provider func() Snapshot, log *slog.Logger) (*Server, error) {
	if path == "" {
		return nil, fmt.Errorf("admin: unix_socket is required")
	}
	if provider == nil {
		return nil, fmt.Errorf("admin: snapshot provider is required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Server{path: path, provider: provider, log: log}, nil
}

// Start 创建并监听 Unix Socket。
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("admin: remove stale socket: %w", err)
	}
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		return fmt.Errorf("admin: listen: %w", err)
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		ln.Close()
		return fmt.Errorf("admin: chmod socket: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/stats", s.handleStats)
	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.ln = ln
	go func() {
		if err := s.httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.log.Warn("admin: serve stopped", "err", err)
		}
	}()
	s.log.Info("admin: listening", "socket", s.path)
	return nil
}

// Close 停止管理接口并删除 Socket 文件。
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	srv := s.httpSrv
	ln := s.ln
	s.httpSrv = nil
	s.ln = nil
	s.mu.Unlock()

	var err error
	if srv != nil {
		err = srv.Shutdown(ctx)
	} else if ln != nil {
		err = ln.Close()
	}
	_ = os.Remove(s.path)
	return err
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.provider()
	snap.Status = "ok"
	writeJSON(w, snap)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, s.provider())
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	_ = enc.Encode(v)
}
