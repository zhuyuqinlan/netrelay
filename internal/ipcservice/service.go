// Package ipcservice 把客户端核心适配为 stdio JSON-RPC 服务。
package ipcservice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/ipc"
	"github.com/zhuyuqinlan/netrelay/internal/logging"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

// Service 负责命令注册、事件推送与关闭协调。
type Service struct {
	core    *clientcore.Core
	cfg     *config.Client
	cfgPath string
	log     *slog.Logger
	ring    *logging.Ring
	srv     *ipc.Server

	mu     sync.Mutex
	cancel context.CancelFunc
	closed bool
}

// New 创建 IPC 适配层；ring 可为 nil。
func New(core *clientcore.Core, cfg *config.Client, cfgPath string, r io.Reader, w io.Writer, log *slog.Logger, ring *logging.Ring) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		core:    core,
		cfg:     cfg,
		cfgPath: cfgPath,
		log:     log,
		ring:    ring,
		srv:     ipc.NewServer(r, w, log),
	}
}

// Server 返回底层 IPC 服务端，便于调用方注册额外方法。
func (s *Service) Server() *ipc.Server { return s.srv }

// Serve 注册命令、启动事件循环并处理请求，直到 ctx 取消或输入结束。
func (s *Service) Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	defer cancel()
	defer s.srv.Close()

	s.register()
	go s.eventLoop(ctx)
	return s.srv.Serve(ctx)
}

// Shutdown 主动触发退出。
func (s *Service) Shutdown() {
	s.mu.Lock()
	cancel := s.cancel
	s.closed = true
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) register() {
	s.srv.Handle("status", s.handleStatus)
	s.srv.Handle("devices.list", s.handleDevices)
	s.srv.Handle("services.list", s.handleServices)
	s.srv.Handle("services.publish", s.handlePublish)
	s.srv.Handle("services.unpublish", s.handleUnpublish)
	s.srv.Handle("mappings.list", s.handleMappings)
	s.srv.Handle("mappings.add", s.handleMappingAdd)
	s.srv.Handle("mappings.update", s.handleMappingUpdate)
	s.srv.Handle("mappings.remove", s.handleMappingRemove)
	s.srv.Handle("logs.query", s.handleLogs)
	s.srv.Handle("config.get", s.handleConfig)
	s.srv.Handle("core.shutdown", s.handleShutdown)
}

func (s *Service) handleStatus(context.Context, json.RawMessage) (any, error) {
	return s.core.Status(), nil
}

func (s *Service) handleDevices(ctx context.Context, _ json.RawMessage) (any, error) {
	if err := s.refresh(ctx); err != nil && err != clientcore.ErrOffline {
		s.log.Debug("ipc: refresh devices failed", "err", err)
	}
	return map[string]any{"devices": s.core.Devices()}, nil
}

func (s *Service) handleServices(ctx context.Context, _ json.RawMessage) (any, error) {
	if err := s.refresh(ctx); err != nil && err != clientcore.ErrOffline {
		s.log.Debug("ipc: refresh services failed", "err", err)
	}
	return map[string]any{"services": s.core.Services()}, nil
}

type publishParams struct {
	Name           string   `json:"name"`
	Target         string   `json:"target"`
	Access         string   `json:"access"`
	AllowedDevices []string `json:"allowed_devices"`
	Description    string   `json:"description"`
}

func (s *Service) handlePublish(ctx context.Context, raw json.RawMessage) (any, error) {
	var p publishParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	pub := config.Publish{
		Name:           p.Name,
		Target:         p.Target,
		Access:         p.Access,
		AllowedDevices: p.AllowedDevices,
		Description:    p.Description,
	}
	if err := s.core.Publish(ctx, pub); err != nil {
		return nil, ipc.Errorf(ipc.CodeFailed, "publish failed: %v", err)
	}
	return map[string]any{"ok": true, "published": s.core.Published()}, nil
}

func (s *Service) handleUnpublish(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Name      string `json:"name"`
		ServiceID string `json:"service_id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	name := p.Name
	if name == "" && p.ServiceID != "" {
		for _, pub := range s.core.Published() {
			if p.ServiceID == serviceIDFor(s.cfg.Device.ID, pub.Name) {
				name = pub.Name
				break
			}
		}
	}
	if name == "" {
		return nil, ipc.Errorf(ipc.CodeInvalidParams, "name or service_id is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.core.Unpublish(ctx, name); err != nil {
		return nil, ipc.Errorf(ipc.CodeFailed, "unpublish failed: %v", err)
	}
	return map[string]any{"ok": true, "published": s.core.Published()}, nil
}

func (s *Service) handleMappings(context.Context, json.RawMessage) (any, error) {
	return map[string]any{"mappings": s.core.Mappings()}, nil
}

type mappingParams struct {
	ID      string `json:"id"`
	Listen  string `json:"listen"`
	Device  string `json:"device"`
	Service string `json:"service"`
	Enabled *bool  `json:"enabled"`
}

func (s *Service) handleMappingAdd(_ context.Context, raw json.RawMessage) (any, error) {
	var p mappingParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	m := config.Mapping{
		ID:      p.ID,
		Listen:  p.Listen,
		Device:  p.Device,
		Service: p.Service,
		Enabled: p.Enabled,
	}
	info, err := s.core.AddMapping(m)
	if err != nil {
		return nil, ipc.Errorf(ipc.CodeFailed, "add mapping failed: %v", err)
	}
	s.emit("event.mappings", map[string]any{"mappings": s.core.Mappings()})
	return map[string]any{"ok": true, "mapping": info}, nil
}

func (s *Service) handleMappingUpdate(_ context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ID == "" || p.Enabled == nil {
		return nil, ipc.Errorf(ipc.CodeInvalidParams, "id and enabled are required")
	}
	info, err := s.core.SetMappingEnabled(p.ID, *p.Enabled)
	if err != nil {
		return nil, ipc.Errorf(ipc.CodeFailed, "update mapping failed: %v", err)
	}
	s.emit("event.mappings", map[string]any{"mappings": s.core.Mappings()})
	return map[string]any{"ok": true, "mapping": info}, nil
}

func (s *Service) handleMappingRemove(_ context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ID == "" {
		return nil, ipc.Errorf(ipc.CodeInvalidParams, "id is required")
	}
	if err := s.core.RemoveMapping(p.ID); err != nil {
		return nil, ipc.Errorf(ipc.CodeFailed, "remove mapping failed: %v", err)
	}
	s.emit("event.mappings", map[string]any{"mappings": s.core.Mappings()})
	return map[string]any{"ok": true, "mappings": s.core.Mappings()}, nil
}

func (s *Service) handleLogs(_ context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Level string `json:"level"`
		Limit int    `json:"limit"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, ipc.Errorf(ipc.CodeInvalidParams, "invalid params: %v", err)
		}
	}
	if s.ring == nil {
		return map[string]any{"logs": []logging.Entry{}}, nil
	}
	return map[string]any{"logs": s.ring.Query(p.Level, p.Limit)}, nil
}

func (s *Service) handleConfig(context.Context, json.RawMessage) (any, error) {
	token := ""
	if s.cfg.Device.Token != "" {
		token = "***"
	}
	return map[string]any{
		"config_path": s.cfgPath,
		"device": map[string]any{
			"id":    s.cfg.Device.ID,
			"name":  s.cfg.Device.Name,
			"token": token,
		},
		"server": map[string]any{
			"url": s.cfg.Server.URL,
			"tls": s.cfg.Server.TLS,
		},
		"publish":  s.core.Published(),
		"mappings": s.core.Mappings(),
		"ipc":      s.cfg.IPC,
		"log":      s.cfg.Log,
	}, nil
}

func (s *Service) handleShutdown(context.Context, json.RawMessage) (any, error) {
	go s.Shutdown()
	return map[string]any{"ok": true}, nil
}

func (s *Service) refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.core.RefreshServices(ctx); err != nil {
		return err
	}
	return s.core.RefreshDevices(ctx)
}

// eventLoop 周期刷新并推送状态、服务、设备、映射与统计事件。
func (s *Service) eventLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	tick := 0

	lastState := ""
	lastServices := ""
	lastDevices := ""
	lastMappings := ""

	emitState := func() {
		st := s.core.Status()
		key := fmt.Sprintf("%t|%s", st.Online, st.SessionID)
		if key == lastState {
			return
		}
		lastState = key
		s.emit("event.state", st)
	}
	emitLists := func() {
		if s.core.Online() {
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := s.core.RefreshServices(rctx); err == nil {
				_ = s.core.RefreshDevices(rctx)
			}
			cancel()
		}
		if svc := fingerprint(s.core.Services()); svc != lastServices {
			lastServices = svc
			s.emit("event.services", map[string]any{"services": s.core.Services()})
		}
		if dev := fingerprint(s.core.Devices()); dev != lastDevices {
			lastDevices = dev
			s.emit("event.devices", map[string]any{"devices": s.core.Devices()})
		}
		if mp := fingerprint(s.core.Mappings()); mp != lastMappings {
			lastMappings = mp
			s.emit("event.mappings", map[string]any{"mappings": s.core.Mappings()})
		}
	}

	emitState()
	emitLists()
	statsTicker := time.NewTicker(2 * time.Second)
	defer statsTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick++
			emitState()
			// 列表刷新较重，每 5 秒一次；状态每秒检测。
			if tick%5 == 0 {
				emitLists()
			}
		case <-statsTicker.C:
			s.emit("event.stats", s.core.Status())
		}
	}
}

func (s *Service) emit(method string, params any) {
	if err := s.srv.Notify(method, params); err != nil {
		s.log.Debug("ipc: notify failed", "method", method, "err", err)
	}
}

func decodeParams(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return ipc.Errorf(ipc.CodeInvalidParams, "params are required")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return ipc.Errorf(ipc.CodeInvalidParams, "invalid params: %v", err)
	}
	return nil
}

func serviceIDFor(deviceID, name string) string {
	return protocol.ServiceID(deviceID, name)
}

func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	// 简单稳定键；数据量小，避免额外哈希依赖。
	return string(b)
}
