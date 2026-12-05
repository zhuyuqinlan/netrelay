package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/zhuyuqinlan/netrelay/internal/auth"
	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/logging"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/version"
)

// Service 是绑定给前端的应用服务：单进程内直接驱动 clientcore。
type Service struct {
	app    *application.App
	window *application.WebviewWindow

	mu      sync.Mutex
	cfg     *config.Client
	cfgPath string
	core    *clientcore.Core
	ring    *logging.Ring
	log     *slog.Logger
	cancel  context.CancelFunc
	lastErr string
	started bool
}

// NewService 创建应用服务。
func NewService() *Service {
	return &Service{
		ring: logging.NewRing(2000),
		log:  slog.Default().With("component", "desktop"),
	}
}

// SetApp 注入 Wails 应用实例。
func (s *Service) SetApp(app *application.App) { s.app = app }

// SetWindow 注入主窗口。
func (s *Service) SetWindow(w *application.WebviewWindow) { s.window = w }

// ShowWindow 显示并聚焦主窗口（托盘与单实例复用）。
func (s *Service) ShowWindow() {
	if s.window == nil {
		return
	}
	s.window.Show()
	s.window.Restore()
	s.window.Focus()
}

// Start 读取配置并启动客户端核心；配置缺失或无效时不阻止界面打开。
func (s *Service) Start() {
	path, exists := resolveConfigPath()
	s.mu.Lock()
	s.cfgPath = path
	s.mu.Unlock()

	if !exists {
		s.setLastError("")
		return
	}
	cfg, err := config.LoadClient(path)
	if err != nil {
		s.setLastError(err.Error())
		return
	}
	s.mu.Lock()
	s.cfg = cfg
	s.ring = logging.NewRing(2000)
	s.mu.Unlock()
	if err := s.startCore(); err != nil {
		s.setLastError(err.Error())
	}
}

// Stop 停止客户端核心（应用退出时调用）。
func (s *Service) Stop() {
	s.stopCore()
}

// Running 返回应用是否仍在运行；单进程模式下恒为 true。
func (s *Service) Running() bool { return true }

// Restart 重新加载配置文件并重建核心连接。
func (s *Service) Restart() error {
	s.stopCore()

	s.mu.Lock()
	path := s.cfgPath
	s.mu.Unlock()
	if path == "" {
		return errors.New("尚未配置客户端")
	}
	cfg, err := config.LoadClient(path)
	if err != nil {
		s.setLastError(err.Error())
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.ring = logging.NewRing(2000)
	s.lastErr = ""
	s.mu.Unlock()
	if err := s.startCore(); err != nil {
		s.setLastError(err.Error())
		return err
	}
	return nil
}

// Quit 退出应用。
func (s *Service) Quit() {
	if s.app != nil {
		s.app.Quit()
	}
}

// Version 返回版本信息。
func (s *Service) Version() version.Info { return version.Get("netrelay-desktop") }

func (s *Service) setLastError(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

func (s *Service) startCore() error {
	s.mu.Lock()
	if s.cfg == nil {
		s.mu.Unlock()
		return errors.New("尚未配置客户端")
	}
	if s.core != nil {
		s.mu.Unlock()
		return nil
	}
	cfg := s.cfg
	if s.ring == nil {
		s.ring = logging.NewRing(2000)
	}
	log := logging.NewWithRing(cfg.Log, "client", s.ring)
	core := clientcore.New(cfg, log)
	ctx, cancel := context.WithCancel(context.Background())
	s.core = core
	s.cancel = cancel
	s.log = log
	s.lastErr = ""
	s.mu.Unlock()

	if err := core.Start(ctx); err != nil {
		cancel()
		s.mu.Lock()
		s.core = nil
		s.cancel = nil
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	go s.eventLoop(ctx, core)
	return nil
}

func (s *Service) stopCore() {
	s.mu.Lock()
	core := s.core
	cancel := s.cancel
	s.core = nil
	s.cancel = nil
	s.started = false
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if core == nil {
		return
	}
	_ = core.Close()
	done := make(chan struct{})
	go func() {
		core.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (s *Service) currentCore() (*clientcore.Core, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.core == nil {
		return nil, errors.New("客户端尚未启动，请先完成配置")
	}
	return s.core, nil
}

// Request 是前端访问客户端的统一入口，方法名与旧 IPC 协议保持一致。
func (s *Service) Request(method string, params map[string]any) (any, error) {
	if params == nil {
		params = map[string]any{}
	}
	switch method {
	case "status":
		return s.status(), nil
	case "devices.list":
		return s.listDevices(params), nil
	case "services.list":
		return s.listServices(params), nil
	case "services.publish":
		return s.publish(params)
	case "services.unpublish":
		return s.unpublish(params)
	case "mappings.list":
		return s.listMappings(), nil
	case "mappings.add":
		return s.addMapping(params)
	case "mappings.update":
		return s.updateMapping(params)
	case "mappings.remove":
		return s.removeMapping(params)
	case "logs.query":
		return s.queryLogs(params), nil
	case "config.get":
		return s.configSnapshot(), nil
	case "config.state":
		return s.configState(), nil
	case "config.save":
		return s.saveConfig(params)
	case "device.generate":
		return s.generateDevice()
	case "core.restart":
		if err := s.Restart(); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "core.shutdown":
		s.stopCore()
		return map[string]any{"ok": true}, nil
	case "core.running":
		return true, nil
	case "app.quit":
		go s.Quit()
		return map[string]any{"ok": true}, nil
	default:
		return nil, fmt.Errorf("unknown method %q", method)
	}
}

func (s *Service) status() clientcore.Status {
	s.mu.Lock()
	core := s.core
	cfg := s.cfg
	s.mu.Unlock()
	if core != nil {
		return core.Status()
	}
	st := clientcore.Status{}
	if cfg != nil {
		st.DeviceID = cfg.Device.ID
		st.DeviceName = cfg.Device.Name
		st.ServerURL = cfg.Server.URL
	}
	return st
}

func (s *Service) listDevices(map[string]any) any {
	core, err := s.currentCore()
	if err != nil {
		return map[string]any{"devices": []protocol.DeviceInfo{}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := core.RefreshDevices(ctx); err != nil {
		s.log.Debug("refresh devices failed", "err", err)
	}
	return map[string]any{"devices": core.Devices()}
}

func (s *Service) listServices(map[string]any) any {
	core, err := s.currentCore()
	if err != nil {
		return map[string]any{"services": []protocol.ServiceInfo{}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := core.RefreshServices(ctx); err != nil {
		s.log.Debug("refresh services failed", "err", err)
	}
	return map[string]any{"services": core.Services()}
}

func (s *Service) listMappings() any {
	core, err := s.currentCore()
	if err != nil {
		return map[string]any{"mappings": []clientcore.MappingInfo{}}
	}
	return map[string]any{"mappings": core.Mappings()}
}

type publishParams struct {
	Name           string   `json:"name"`
	Target         string   `json:"target"`
	Access         string   `json:"access"`
	AllowedDevices []string `json:"allowed_devices"`
	Description    string   `json:"description"`
}

func (s *Service) publish(params map[string]any) (any, error) {
	core, err := s.currentCore()
	if err != nil {
		return nil, err
	}
	var p publishParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pub := config.Publish{
		Name:           p.Name,
		Target:         p.Target,
		Access:         p.Access,
		AllowedDevices: p.AllowedDevices,
		Description:    p.Description,
	}
	if err := core.Publish(ctx, pub); err != nil {
		return nil, fmt.Errorf("发布失败: %w", err)
	}
	return map[string]any{"ok": true, "published": core.Published()}, nil
}

func (s *Service) unpublish(params map[string]any) (any, error) {
	core, err := s.currentCore()
	if err != nil {
		return nil, err
	}
	var p struct {
		Name      string `json:"name"`
		ServiceID string `json:"service_id"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	name := p.Name
	if name == "" && p.ServiceID != "" {
		for _, pub := range core.Published() {
			if p.ServiceID == protocol.ServiceID(core.Status().DeviceID, pub.Name) {
				name = pub.Name
				break
			}
		}
	}
	if name == "" {
		return nil, errors.New("name 或 service_id 必填")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := core.Unpublish(ctx, name); err != nil {
		return nil, fmt.Errorf("撤销发布失败: %w", err)
	}
	return map[string]any{"ok": true, "published": core.Published()}, nil
}

type mappingParams struct {
	ID      string `json:"id"`
	Listen  string `json:"listen"`
	Device  string `json:"device"`
	Service string `json:"service"`
	Enabled *bool  `json:"enabled"`
}

func (s *Service) addMapping(params map[string]any) (any, error) {
	core, err := s.currentCore()
	if err != nil {
		return nil, err
	}
	var p mappingParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	info, err := core.AddMapping(config.Mapping{
		ID:      p.ID,
		Listen:  p.Listen,
		Device:  p.Device,
		Service: p.Service,
		Enabled: p.Enabled,
	})
	if err != nil {
		return nil, fmt.Errorf("新增映射失败: %w", err)
	}
	return map[string]any{"ok": true, "mapping": info}, nil
}

func (s *Service) updateMapping(params map[string]any) (any, error) {
	core, err := s.currentCore()
	if err != nil {
		return nil, err
	}
	var p struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if p.ID == "" || p.Enabled == nil {
		return nil, errors.New("id 和 enabled 必填")
	}
	info, err := core.SetMappingEnabled(p.ID, *p.Enabled)
	if err != nil {
		return nil, fmt.Errorf("更新映射失败: %w", err)
	}
	return map[string]any{"ok": true, "mapping": info}, nil
}

func (s *Service) removeMapping(params map[string]any) (any, error) {
	core, err := s.currentCore()
	if err != nil {
		return nil, err
	}
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if p.ID == "" {
		return nil, errors.New("id 必填")
	}
	if err := core.RemoveMapping(p.ID); err != nil {
		return nil, fmt.Errorf("删除映射失败: %w", err)
	}
	return map[string]any{"ok": true, "mappings": core.Mappings()}, nil
}

func (s *Service) queryLogs(params map[string]any) any {
	var p struct {
		Level string `json:"level"`
		Limit int    `json:"limit"`
	}
	_ = decodeParams(params, &p)
	s.mu.Lock()
	ring := s.ring
	s.mu.Unlock()
	if ring == nil {
		return map[string]any{"logs": []logging.Entry{}}
	}
	return map[string]any{"logs": ring.Query(p.Level, p.Limit)}
}

// ConfigState 描述当前配置是否可用。
type ConfigState struct {
	Configured bool   `json:"configured"`
	Path       string `json:"path"`
	Error      string `json:"error,omitempty"`
}

func (s *Service) configState() ConfigState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ConfigState{Configured: s.cfg != nil, Path: s.cfgPath, Error: s.lastErr}
}

func (s *Service) configSnapshot() map[string]any {
	s.mu.Lock()
	cfg := s.cfg
	core := s.core
	path := s.cfgPath
	lastErr := s.lastErr
	s.mu.Unlock()

	snap := map[string]any{
		"config_path": path,
		"configured":  cfg != nil,
		"error":       lastErr,
		"publish":     []config.Publish{},
		"mappings":    []clientcore.MappingInfo{},
	}
	if cfg == nil {
		return snap
	}
	token := ""
	if cfg.Device.Token != "" {
		token = "***"
	}
	snap["device"] = map[string]any{
		"id":    cfg.Device.ID,
		"name":  cfg.Device.Name,
		"token": token,
	}
	snap["server"] = map[string]any{
		"url":                cfg.Server.URL,
		"connect_timeout":    cfg.Server.ConnectTimeout.D().String(),
		"heartbeat_interval": cfg.Server.HeartbeatInterval.D().String(),
		"tls": map[string]any{
			"ca_file":              cfg.Server.TLS.CAFile,
			"server_name":          cfg.Server.TLS.ServerName,
			"insecure_skip_verify": cfg.Server.TLS.InsecureSkipVerify,
		},
		"reconnect": map[string]any{
			"min_delay": cfg.Server.Reconnect.MinDelay.D().String(),
			"max_delay": cfg.Server.Reconnect.MaxDelay.D().String(),
			"jitter":    cfg.Server.Reconnect.Jitter,
		},
	}
	snap["log"] = map[string]any{
		"level":  cfg.Log.Level,
		"format": cfg.Log.Format,
	}
	if core != nil {
		snap["publish"] = core.Published()
		snap["mappings"] = core.Mappings()
	}
	return snap
}

type configInput struct {
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	DeviceToken string `json:"device_token"`
	ServerURL   string `json:"server_url"`
	LogLevel    string `json:"log_level"`
	LogFormat   string `json:"log_format"`
}

func (s *Service) saveConfig(params map[string]any) (any, error) {
	var in configInput
	if err := decodeParams(params, &in); err != nil {
		return nil, err
	}

	s.mu.Lock()
	existing := s.cfg
	path := s.cfgPath
	s.mu.Unlock()
	if path == "" {
		var exists bool
		path, exists = resolveConfigPath()
		_ = exists
	}

	cfg := config.DefaultClient()
	if existing != nil {
		cp := *existing
		cfg = &cp
	}
	cfg.Device.ID = trimSpace(in.DeviceID)
	cfg.Device.Name = trimSpace(in.DeviceName)
	if in.DeviceName == "" {
		cfg.Device.Name = cfg.Device.ID
	}
	// 空值或掩码表示沿用已有 token。
	if t := trimSpace(in.DeviceToken); t != "" && t != "***" {
		cfg.Device.Token = t
	}
	cfg.Server.URL = trimSpace(in.ServerURL)
	if in.LogLevel != "" {
		cfg.Log.Level = trimSpace(in.LogLevel)
	}
	if in.LogFormat != "" {
		cfg.Log.Format = trimSpace(in.LogFormat)
	}

	if err := config.SaveClient(path, cfg); err != nil {
		return nil, err
	}

	s.stopCore()
	s.mu.Lock()
	s.cfg = cfg
	s.cfgPath = path
	s.ring = logging.NewRing(2000)
	s.lastErr = ""
	s.mu.Unlock()
	if err := s.startCore(); err != nil {
		// 配置已保存；连接失败通过 state.error 反馈，不吞掉保存结果。
		s.setLastError(err.Error())
	}
	return map[string]any{"ok": true, "state": s.configState()}, nil
}

func (s *Service) generateDevice() (any, error) {
	id, err := auth.GenerateDeviceID()
	if err != nil {
		return nil, err
	}
	// 连接凭证由服务端启动密码决定，客户端只生成设备 ID。
	return map[string]any{"device_id": id, "token": ""}, nil
}

func decodeParams(params map[string]any, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("参数无效: %w", err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("参数无效: %w", err)
	}
	return nil
}

func trimSpace(s string) string { return strings.TrimSpace(s) }
