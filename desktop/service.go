package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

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

	appReady     chan struct{}
	appReadyOnce sync.Once

	// lifecycleMu 串行化 Start/Stop/Restart 与保存配置的建连流程，
	// 避免托盘重启、前端重启与退出并发拆建 core。
	lifecycleMu sync.Mutex
}

// NewService 创建应用服务。
func NewService() *Service {
	return &Service{
		ring:     logging.NewRing(2000),
		log:      slog.Default().With("component", "desktop"),
		appReady: make(chan struct{}),
	}
}

// MarkAppReady 在 Wails 运行时启动后通知事件循环可以向前端推送。
func (s *Service) MarkAppReady() {
	s.appReadyOnce.Do(func() { close(s.appReady) })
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
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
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
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.stopCore()
}

// Running 返回客户端核心是否已启动（配置存在且核心已创建）。
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.core != nil && s.started
}

// Restart 重新加载配置文件并重建核心连接。
func (s *Service) Restart() error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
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
		return s.queryLogs(params)
	case "config.get":
		return s.configSnapshot(), nil
	case "config.state":
		return s.configState(), nil
	case "config.defaults":
		return s.configDefaults(), nil
	case "config.save":
		return s.saveConfig(params)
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
		return nil, fmt.Errorf("不支持的操作: %s", method)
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
	devices := core.Devices()
	if devices == nil {
		devices = []protocol.DeviceInfo{}
	}
	return map[string]any{"devices": devices}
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
	services := core.Services()
	if services == nil {
		services = []protocol.ServiceInfo{}
	}
	return map[string]any{"services": services}
}

func (s *Service) listMappings() any {
	core, err := s.currentCore()
	if err != nil {
		return map[string]any{"mappings": []clientcore.MappingInfo{}}
	}
	mappings := core.Mappings()
	if mappings == nil {
		mappings = []clientcore.MappingInfo{}
	}
	return map[string]any{"mappings": mappings}
}

type publishParams struct {
	Name        string `json:"name"`
	Target      string `json:"target"`
	Description string `json:"description"`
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
	name := strings.TrimSpace(p.Name)
	target := strings.TrimSpace(p.Target)
	description := strings.TrimSpace(p.Description)
	if err := validatePublishParams(name, target, description); err != nil {
		return nil, err
	}
	if name == "" {
		name = autoPublishName(target, core.Published())
	}
	pub := config.Publish{
		Name:        name,
		Target:      target,
		Description: description,
	}
	if err := core.Publish(ctx, pub); err != nil {
		return nil, translateCoreError("发布失败", err)
	}
	s.persistConfig(core)
	return map[string]any{"ok": true, "published": core.Published()}, nil
}

func (s *Service) unpublish(params map[string]any) (any, error) {
	core, err := s.currentCore()
	if err != nil {
		return nil, err
	}
	var p struct {
		Name string `json:"name"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	name := trimSpace(p.Name)
	if name == "" {
		return nil, errors.New("服务名称不能为空")
	}
	published := false
	for _, item := range core.Published() {
		if item.Name == name {
			published = true
			break
		}
	}
	if !published {
		return nil, fmt.Errorf("服务「%s」未发布或已被撤销", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := core.Unpublish(ctx, name); err != nil {
		return nil, translateCoreError("撤销发布失败", err)
	}
	s.persistConfig(core)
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
	id := strings.TrimSpace(p.ID)
	listen := strings.TrimSpace(p.Listen)
	device := strings.TrimSpace(p.Device)
	service := strings.TrimSpace(p.Service)
	if err := validateMappingParams(id, listen, service); err != nil {
		return nil, err
	}
	if id == "" {
		id = autoMappingID(listen, core.Mappings())
	}
	info, err := core.AddMapping(config.Mapping{
		ID:      id,
		Listen:  listen,
		Device:  device,
		Service: service,
		Enabled: p.Enabled,
	})
	if err != nil {
		return nil, formatMappingError("新增映射失败", id, err)
	}
	s.persistConfig(core)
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
	id := trimSpace(p.ID)
	if id == "" {
		return nil, errors.New("映射 ID 不能为空")
	}
	if p.Enabled == nil {
		return nil, errors.New("启用状态不能为空")
	}
	info, err := core.SetMappingEnabled(id, *p.Enabled)
	if err != nil {
		return nil, formatMappingError("更新映射失败", id, err)
	}
	s.persistConfig(core)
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
	id := trimSpace(p.ID)
	if id == "" {
		return nil, errors.New("映射 ID 不能为空")
	}
	if err := core.RemoveMapping(id); err != nil {
		return nil, translateCoreError("删除映射失败", err)
	}
	s.persistConfig(core)
	return map[string]any{"ok": true, "mappings": core.Mappings()}, nil
}

func (s *Service) queryLogs(params map[string]any) (any, error) {
	var p struct {
		Level string `json:"level"`
		Limit int    `json:"limit"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if err := validateLogQuery(p.Level, p.Limit); err != nil {
		return nil, err
	}
	s.mu.Lock()
	ring := s.ring
	s.mu.Unlock()
	if ring == nil {
		return map[string]any{"logs": []logging.Entry{}}, nil
	}
	return map[string]any{"logs": ring.Query(strings.ToLower(trimSpace(p.Level)), p.Limit)}, nil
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
	password := ""
	if cfg.Server.Password != "" {
		password = "***"
	}
	snap["device"] = map[string]any{
		"name":     cfg.Device.Name,
		"password": password,
	}
	snap["server"] = map[string]any{
		"url":             cfg.Server.URL,
		"connect_timeout": cfg.Server.ConnectTimeout.D().String(),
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
		published := core.Published()
		if published == nil {
			published = []config.Publish{}
		}
		mappings := core.Mappings()
		if mappings == nil {
			mappings = []clientcore.MappingInfo{}
		}
		snap["publish"] = published
		snap["mappings"] = mappings
	}
	return snap
}

type configInput struct {
	DeviceName     string `json:"device_name"`
	ServerPassword string `json:"server_password"`
	ServerURL      string `json:"server_url"`
	LogLevel       string `json:"log_level"`
	LogFormat      string `json:"log_format"`
}

// persistConfig 把运行时新增/修改的发布与映射写回配置文件，
// 保证重启应用后自动恢复上次的连接与条目。
func (s *Service) persistConfig(core *clientcore.Core) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.Lock()
	path := s.cfgPath
	log := s.log
	s.mu.Unlock()
	if path == "" || core == nil {
		return
	}
	snap := core.ConfigSnapshot()
	if err := config.SaveClient(path, &snap); err != nil {
		if log != nil {
			log.Warn("保存客户端配置失败", "err", err)
		}
		s.setLastError("保存客户端配置失败：" + describeConfigSaveError(err).Error())
	}
}

// configDefaults 返回新建配置时的建议值，减少用户输入。
func (s *Service) configDefaults() map[string]any {
	return map[string]any{
		"device_name": config.DefaultDeviceName(),
		"server_url":  "",
	}
}

func (s *Service) saveConfig(params map[string]any) (any, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	var in configInput
	if err := decodeParams(params, &in); err != nil {
		return nil, err
	}
	serverURL, err := validateServerURL(in.ServerURL)
	if err != nil {
		return nil, err
	}
	logLevel, logFormat, err := validateLogOptions(in.LogLevel, in.LogFormat)
	if err != nil {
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
		// 深拷贝切片，避免与运行中的 core 共享底层数组。
		cp.Publish = append([]config.Publish(nil), existing.Publish...)
		cp.Mappings = append([]config.Mapping(nil), existing.Mappings...)
		cfg = &cp
	}
	deviceName := trimSpace(in.DeviceName)
	if deviceName == "" {
		deviceName = config.DefaultDeviceName()
	}
	if deviceName == "" {
		deviceName = "netrelay"
	}
	cfg.Device.Name = deviceName
	// 空值或掩码表示沿用已有密码。
	if p := trimSpace(in.ServerPassword); p != "" && p != "***" {
		cfg.Server.Password = p
	}
	// 已在上方校验并归一化为 ws:// 或 wss:// 地址。
	cfg.Server.URL = serverURL
	if logLevel != "" {
		cfg.Log.Level = logLevel
	}
	if logFormat != "" {
		cfg.Log.Format = logFormat
	}

	if err := config.SaveClient(path, cfg); err != nil {
		return nil, describeConfigSaveError(err)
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

// autoPublishName 在未填写服务名称时，用目标端口生成可读名称（如 svc-8080）。
func autoPublishName(target string, existing []config.Publish) string {
	base := "svc"
	if _, port, err := net.SplitHostPort(strings.TrimSpace(target)); err == nil && port != "" {
		base = "svc-" + port
	}
	used := make(map[string]struct{}, len(existing))
	for _, p := range existing {
		used[p.Name] = struct{}{}
	}
	name := base
	for i := 2; ; i++ {
		if _, dup := used[name]; !dup {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// autoMappingID 在未填写映射 ID 时，用监听端口生成合法 ID（如 map-18080）。
func autoMappingID(listen string, existing []clientcore.MappingInfo) string {
	base := "map"
	if _, port, err := net.SplitHostPort(strings.TrimSpace(listen)); err == nil && port != "" {
		base = "map-" + port
	}
	used := make(map[string]struct{}, len(existing))
	for _, m := range existing {
		used[m.ID] = struct{}{}
	}
	id := base
	for i := 2; ; i++ {
		if _, dup := used[id]; !dup {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
}

func trimSpace(s string) string { return strings.TrimSpace(s) }
