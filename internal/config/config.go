// Package config 加载并校验服务端与客户端 YAML 配置。
//
// 约定：
//   - 未知字段直接报错；
//   - ${ENV_NAME} 在解析 YAML 前展开；
//   - 证书/密钥/CA 的相对路径相对于配置文件所在目录。
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

// DefaultServerPort 是服务端默认监听的 TCP 端口，也是客户端简写补全时使用的端口。
const DefaultServerPort = "32920"

// Duration 支持 "10s"、"1m" 等 YAML 字符串。
type Duration time.Duration

// UnmarshalYAML 实现 yaml.Unmarshaler。
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("config: duration must be a string, got %s", value.Tag)
	}
	v, err := time.ParseDuration(value.Value)
	if err != nil {
		return fmt.Errorf("config: invalid duration %q: %w", value.Value, err)
	}
	*d = Duration(v)
	return nil
}

// MarshalYAML 实现 yaml.Marshaler，保证写回配置时仍是 "10s" 形式。
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// D 返回 time.Duration。
func (d Duration) D() time.Duration { return time.Duration(d) }

// TLSConfig 是服务端 TLS 配置。CertFile 与 KeyFile 同时为空表示不启用 TLS。
type TLSConfig struct {
	CertFile   string `yaml:"cert_file"`
	KeyFile    string `yaml:"key_file"`
	MinVersion string `yaml:"min_version"`
}

// BehindProxy 配置反向代理场景。
type BehindProxy struct {
	TrustedCIDRs          []string `yaml:"trusted_cidrs"`
	RequireForwardedProto bool     `yaml:"require_forwarded_proto"`
}

// HeartbeatConfig 是心跳参数。
type HeartbeatConfig struct {
	Interval Duration `yaml:"interval"`
	Timeout  Duration `yaml:"timeout"`
}

// LimitsConfig 是会话与资源限制。
type LimitsConfig struct {
	MaxDevices             int      `yaml:"max_devices"`
	MaxConnsPerIP          int      `yaml:"max_conns_per_ip"`
	MaxStreamsPerDevice    int      `yaml:"max_streams_per_device"`
	MaxStreamsGlobal       int      `yaml:"max_streams_global"`
	MaxFrameBytes          int      `yaml:"max_frame_bytes"`
	MaxControlBytes        int      `yaml:"max_control_bytes"`
	StreamWindowBytes      int      `yaml:"stream_window_bytes"`
	WindowUpdateThreshold  int      `yaml:"window_update_threshold_bytes"`
	SessionWriteQueueBytes int      `yaml:"session_write_queue_bytes"`
	MaxServicesPerDevice   int      `yaml:"max_services_per_device"`
	IdleStreamTimeout      Duration `yaml:"idle_stream_timeout"`
	OpenTimeout            Duration `yaml:"open_timeout"`
}

// ToProtocol 转换为协议下发格式。
func (l LimitsConfig) ToProtocol() protocol.Limits {
	return protocol.Limits{
		MaxFrameBytes:          l.MaxFrameBytes,
		MaxControlBytes:        l.MaxControlBytes,
		StreamWindowBytes:      l.StreamWindowBytes,
		WindowUpdateThreshold:  l.WindowUpdateThreshold,
		MaxStreams:             l.MaxStreamsPerDevice,
		MaxStreamsGlobal:       l.MaxStreamsGlobal,
		IdleStreamTimeoutMS:    int(l.IdleStreamTimeout.D() / time.Millisecond),
		OpenTimeoutMS:          int(l.OpenTimeout.D() / time.Millisecond),
		MaxServices:            l.MaxServicesPerDevice,
		SessionWriteQueueBytes: l.SessionWriteQueueBytes,
	}
}

// AuthConfig 是认证与限流参数。
type AuthConfig struct {
	ChallengeTTL     Duration `yaml:"challenge_ttl"`
	MaxFailuresPerIP int      `yaml:"max_failures_per_ip"`
	BanDuration      Duration `yaml:"ban_duration"`
}

// AdminConfig 是只读管理接口。
type AdminConfig struct {
	Enabled    bool   `yaml:"enabled"`
	UnixSocket string `yaml:"unix_socket"`
}

// LogConfig 是日志参数。
type LogConfig struct {
	Level     string `yaml:"level"`
	Format    string `yaml:"format"`
	AuditFile string `yaml:"audit_file"`
}

// ServerSection 是服务端主配置段。
type ServerSection struct {
	Listen string `yaml:"listen"`
	Path   string `yaml:"path"`
	// Password 是共享连接密码；为空表示不校验凭证（开放模式）。
	Password         string          `yaml:"password"`
	TLS              TLSConfig       `yaml:"tls"`
	BehindProxy      BehindProxy     `yaml:"behind_proxy"`
	HandshakeTimeout Duration        `yaml:"handshake_timeout"`
	AuthTimeout      Duration        `yaml:"auth_timeout"`
	AllowTakeover    bool            `yaml:"allow_takeover"`
	Heartbeat        HeartbeatConfig `yaml:"heartbeat"`
	Limits           LimitsConfig    `yaml:"limits"`
	Auth             AuthConfig      `yaml:"auth"`
	Admin            AdminConfig     `yaml:"admin"`
	Log              LogConfig       `yaml:"log"`
}

// Server 是服务端完整配置。
type Server struct {
	Server ServerSection `yaml:"server"`

	// ConfigDir 是配置文件所在目录，用于相对路径解析；不参与 YAML。
	ConfigDir string `yaml:"-"`
}

// ClientDevice 是客户端身份。设备 ID 由服务端在握手时分配，客户端只需提供名称。
type ClientDevice struct {
	Name string `yaml:"name"`
}

// ClientTLS 是客户端 TLS 配置。
type ClientTLS struct {
	CAFile             string `yaml:"ca_file"`
	ServerName         string `yaml:"server_name"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify"`
}

// Reconnect 是重连退避参数。
type Reconnect struct {
	MinDelay Duration `yaml:"min_delay"`
	MaxDelay Duration `yaml:"max_delay"`
	Jitter   float64  `yaml:"jitter"`
}

// ClientServer 是服务器连接参数。
type ClientServer struct {
	URL               string    `yaml:"url"`
	Password          string    `yaml:"password"`
	ConnectTimeout    Duration  `yaml:"connect_timeout"`
	TLS               ClientTLS `yaml:"tls"`
	HeartbeatInterval Duration  `yaml:"heartbeat_interval"`
	Reconnect         Reconnect `yaml:"reconnect"`
}

// Publish 是客户端发布的本地服务。
// json 标签用于通过 Wails 绑定暴露给前端（字段名与前端类型一致）。
type Publish struct {
	Name        string `yaml:"name" json:"name"`
	Target      string `yaml:"target" json:"target"`
	Description string `yaml:"description" json:"description"`
}

// Mapping 是客户端本地端口映射。Device 是目标设备名称；留空表示映射本机发布的服务。
type Mapping struct {
	ID      string `yaml:"id" json:"id"`
	Listen  string `yaml:"listen" json:"listen"`
	Device  string `yaml:"device" json:"device"`
	Service string `yaml:"service" json:"service"`
	Enabled *bool  `yaml:"enabled" json:"enabled,omitempty"`
}

// IsEnabled 返回映射是否启用，默认 true。
func (m Mapping) IsEnabled() bool { return m.Enabled == nil || *m.Enabled }

// Client 是客户端完整配置。
type Client struct {
	Device   ClientDevice `yaml:"device"`
	Server   ClientServer `yaml:"server"`
	Publish  []Publish    `yaml:"publish"`
	Mappings []Mapping    `yaml:"mappings"`
	Log      LogConfig    `yaml:"log"`

	ConfigDir string `yaml:"-"`
}

var envPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv 展开 ${NAME}；变量未设置时报错，避免密码静默为空。
func expandEnv(in string) (string, error) {
	var missing []string
	out := envPattern.ReplaceAllStringFunc(in, func(m string) string {
		name := m[2 : len(m)-1]
		v, ok := os.LookupEnv(name)
		if !ok {
			missing = append(missing, name)
			return m
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("config: environment variable(s) not set: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

func readYAML(path string, out any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	expanded, err := expandEnv(string(raw))
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(strings.NewReader(expanded))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("config: parse %s: %w", path, err)
	}
	return nil
}

func absDir(path string) (string, error) {
	a, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Dir(a), nil
}

func resolvePath(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// DefaultServer 返回带默认值的服务端配置。
func DefaultServer() *Server {
	limits := protocol.DefaultLimits()
	return &Server{
		Server: ServerSection{
			Listen:           "0.0.0.0:" + DefaultServerPort,
			Path:             "/znet",
			TLS:              TLSConfig{MinVersion: "1.2"},
			HandshakeTimeout: Duration(10 * time.Second),
			AuthTimeout:      Duration(10 * time.Second),
			AllowTakeover:    true,
			Heartbeat: HeartbeatConfig{
				Interval: Duration(20 * time.Second),
				Timeout:  Duration(90 * time.Second),
			},
			Limits: LimitsConfig{
				MaxDevices:             64,
				MaxConnsPerIP:          8,
				MaxStreamsPerDevice:    limits.MaxStreams,
				MaxStreamsGlobal:       limits.MaxStreamsGlobal,
				MaxFrameBytes:          limits.MaxFrameBytes,
				MaxControlBytes:        limits.MaxControlBytes,
				StreamWindowBytes:      limits.StreamWindowBytes,
				WindowUpdateThreshold:  limits.WindowUpdateThreshold,
				SessionWriteQueueBytes: limits.SessionWriteQueueBytes,
				MaxServicesPerDevice:   limits.MaxServices,
				IdleStreamTimeout:      Duration(time.Duration(limits.IdleStreamTimeoutMS) * time.Millisecond),
				OpenTimeout:            Duration(time.Duration(limits.OpenTimeoutMS) * time.Millisecond),
			},
			Auth: AuthConfig{
				ChallengeTTL:     Duration(30 * time.Second),
				MaxFailuresPerIP: 5,
				BanDuration:      Duration(60 * time.Second),
			},
			Admin: AdminConfig{UnixSocket: "/run/netrelay/admin.sock"},
			Log:   LogConfig{Level: "info", Format: "text"},
		},
	}
}

// LoadServer 读取并校验服务端配置。
func LoadServer(path string) (*Server, error) {
	cfg := DefaultServer()
	if err := readYAML(path, cfg); err != nil {
		return nil, err
	}
	dir, err := absDir(path)
	if err != nil {
		return nil, err
	}
	cfg.ConfigDir = dir
	cfg.Server.TLS.CertFile = resolvePath(dir, cfg.Server.TLS.CertFile)
	cfg.Server.TLS.KeyFile = resolvePath(dir, cfg.Server.TLS.KeyFile)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate 校验服务端配置。
func (c *Server) Validate() error {
	if c.Server.Listen == "" {
		return errors.New("config: server.listen is required")
	}
	if !strings.HasPrefix(c.Server.Path, "/") {
		return errors.New("config: server.path must start with /")
	}
	cert, key := c.Server.TLS.CertFile, c.Server.TLS.KeyFile
	if (cert == "") != (key == "") {
		return errors.New("config: tls.cert_file and tls.key_file must be set together or both empty")
	}
	if cert != "" {
		if _, err := os.Stat(cert); err != nil {
			return fmt.Errorf("config: tls.cert_file: %w", err)
		}
		if _, err := os.Stat(key); err != nil {
			return fmt.Errorf("config: tls.key_file: %w", err)
		}
	}
	if c.Server.Admin.Enabled && strings.TrimSpace(c.Server.Admin.UnixSocket) == "" {
		return errors.New("config: admin.unix_socket is required when admin is enabled")
	}
	if c.Server.Heartbeat.Interval.D() <= 0 || c.Server.Heartbeat.Timeout.D() <= c.Server.Heartbeat.Interval.D() {
		return errors.New("config: heartbeat.timeout must be greater than heartbeat.interval")
	}
	if c.Server.Limits.StreamWindowBytes <= 0 || c.Server.Limits.MaxFrameBytes <= 0 || c.Server.Limits.MaxFrameBytes > c.Server.Limits.StreamWindowBytes {
		return errors.New("config: invalid stream window or frame size")
	}
	if c.Server.Limits.WindowUpdateThreshold <= 0 || c.Server.Limits.WindowUpdateThreshold > c.Server.Limits.StreamWindowBytes {
		return errors.New("config: window_update_threshold_bytes must be within (0, stream_window_bytes]")
	}
	return nil
}

// NormalizeServerURL 把用户输入的服务器地址补全成标准 wss/ws 地址。
//
// 接受三种写法：
//   - 完整地址：wss://host:32920/znet（原样保留）
//   - 省略路径：wss://host:32920 → 补 /znet
//   - 省略协议：host 或 host:32920 → 补 wss:// 与默认端口 32920、/znet
//
// 服务端默认只监听一个 TLS 端口并挂在 /znet 路径下，因此简写按该默认值补全。
func NormalizeServerURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	explicitScheme := strings.HasPrefix(s, "ws://") || strings.HasPrefix(s, "wss://") ||
		strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
	switch {
	case strings.HasPrefix(s, "https://"):
		s = "wss://" + strings.TrimPrefix(s, "https://")
	case strings.HasPrefix(s, "http://"):
		s = "ws://" + strings.TrimPrefix(s, "http://")
	case !explicitScheme:
		s = "wss://" + s
	}

	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return s
	}
	if !explicitScheme && u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), DefaultServerPort)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/znet"
	}
	return u.String()
}

// DefaultDeviceName 返回适合作为设备名称的本机主机名。
// 取不到主机名时返回空字符串，由调用方决定回退值。
func DefaultDeviceName() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(name)
}

// DefaultClient 返回带默认值的客户端配置。
func DefaultClient() *Client {
	return &Client{
		Server: ClientServer{
			ConnectTimeout:    Duration(10 * time.Second),
			HeartbeatInterval: Duration(20 * time.Second),
			Reconnect: Reconnect{
				MinDelay: Duration(time.Second),
				MaxDelay: Duration(60 * time.Second),
				Jitter:   0.2,
			},
		},
		Log: LogConfig{Level: "info"},
	}
}

// LoadClient 读取并校验客户端配置。
func LoadClient(path string) (*Client, error) {
	cfg := DefaultClient()
	if err := readYAML(path, cfg); err != nil {
		return nil, err
	}
	dir, err := absDir(path)
	if err != nil {
		return nil, err
	}
	cfg.ConfigDir = dir
	cfg.Server.TLS.CAFile = resolvePath(dir, cfg.Server.TLS.CAFile)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// SaveClient 校验并原子写入客户端配置（含 token，权限 0600）。
// 主要用于桌面端首次配置与设置页保存。
func SaveClient(path string, cfg *Client) error {
	if cfg == nil {
		return errors.New("config: nil client config")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".client-*.yaml")
	if err != nil {
		return fmt.Errorf("config: write: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("config: chmod: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("config: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: write: %w", err)
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return fmt.Errorf("config: rename: %w", err)
	}
	cfg.ConfigDir = dir
	return nil
}

// Validate 校验客户端配置。
func (c *Client) Validate() error {
	c.Server.URL = NormalizeServerURL(c.Server.URL)
	if strings.TrimSpace(c.Device.Name) == "" {
		return errors.New("config: device.name is required")
	}
	u := strings.TrimSpace(c.Server.URL)
	if !strings.HasPrefix(u, "ws://") && !strings.HasPrefix(u, "wss://") {
		return errors.New("config: server.url must be ws:// or wss://")
	}
	if c.Server.ConnectTimeout.D() <= 0 {
		c.Server.ConnectTimeout = Duration(10 * time.Second)
	}
	if c.Server.HeartbeatInterval.D() <= 0 {
		c.Server.HeartbeatInterval = Duration(20 * time.Second)
	}
	if c.Server.Reconnect.MinDelay.D() <= 0 {
		c.Server.Reconnect.MinDelay = Duration(time.Second)
	}
	if c.Server.Reconnect.MaxDelay.D() < c.Server.Reconnect.MinDelay.D() {
		c.Server.Reconnect.MaxDelay = c.Server.Reconnect.MinDelay
	}
	names := make(map[string]struct{}, len(c.Publish))
	for i, p := range c.Publish {
		if p.Name == "" {
			return fmt.Errorf("config: publish[%d].name is required", i)
		}
		if p.Target == "" {
			return fmt.Errorf("config: publish[%d].target is required", i)
		}
		if _, dup := names[p.Name]; dup {
			return fmt.Errorf("config: duplicate publish name %q", p.Name)
		}
		names[p.Name] = struct{}{}
	}
	ids := make(map[string]struct{}, len(c.Mappings))
	for i, m := range c.Mappings {
		if m.ID == "" || m.Listen == "" || m.Service == "" {
			return fmt.Errorf("config: mappings[%d] requires id, listen and service", i)
		}
		if _, dup := ids[m.ID]; dup {
			return fmt.Errorf("config: duplicate mapping id %q", m.ID)
		}
		ids[m.ID] = struct{}{}
	}
	return nil
}
