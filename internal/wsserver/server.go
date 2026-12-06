// Package wsserver 提供单端口的 WSS 服务端。
package wsserver

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/zhuyuqinlan/netrelay/internal/admin"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/handshake"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/registry"
	"github.com/zhuyuqinlan/netrelay/internal/relay"
	"github.com/zhuyuqinlan/netrelay/internal/session"
	"github.com/zhuyuqinlan/netrelay/internal/wsconn"
)

// Server 是 NetRelay 服务端。
type Server struct {
	cfg   *config.Server
	reg   *registry.Registry
	relay *relay.Handler
	log   *slog.Logger

	ln        net.Listener
	httpSrv   *http.Server
	errCh     chan error
	certs     *certReloader
	adminSrv  *admin.Server
	startedAt time.Time

	mu       sync.Mutex
	sessions map[*session.Session]struct{}
	ipConns  map[string]int
	// handshakes 记录仍处于握手阶段的连接，便于 Close 及时中止。
	handshakes map[*wsconn.Conn]struct{}
	closed     bool

	limiter *failLimiter
}

// New 创建服务端。
func New(cfg *config.Server, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	reg := registry.New()
	h := relay.New(reg, int64(cfg.Server.Limits.MaxStreamsGlobal), log)
	return &Server{
		cfg:        cfg,
		reg:        reg,
		relay:      h,
		log:        log,
		errCh:      make(chan error, 1),
		sessions:   make(map[*session.Session]struct{}),
		ipConns:    make(map[string]int),
		handshakes: make(map[*wsconn.Conn]struct{}),
		limiter:    newFailLimiter(cfg.Server.Auth.MaxFailuresPerIP, cfg.Server.Auth.BanDuration.D()),
	}, nil
}

// Start 开始监听。若未配置证书则以明文 WS 运行（供反向代理或测试使用）。
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.Server.Listen)
	if err != nil {
		return err
	}
	if s.cfg.Server.TLS.CertFile != "" {
		cr, err := newCertReloader(s.cfg.Server.TLS.CertFile, s.cfg.Server.TLS.KeyFile)
		if err != nil {
			ln.Close()
			return err
		}
		s.certs = cr
		tc := &tls.Config{
			MinVersion:     tlsMinVersion(s.cfg.Server.TLS.MinVersion),
			GetCertificate: cr.GetCertificate,
		}
		ln = tls.NewListener(ln, tc)
		s.log.Info("wss: TLS enabled", "cert", s.cfg.Server.TLS.CertFile)
	} else {
		s.log.Warn("wss: TLS disabled (plain ws), use only behind a reverse proxy or on a trusted network")
	}
	s.ln = ln
	s.startedAt = time.Now()

	if s.cfg.Server.Admin.Enabled {
		a, err := admin.New(s.cfg.Server.Admin.UnixSocket, s.Stats, s.log)
		if err != nil {
			ln.Close()
			return err
		}
		if err := a.Start(); err != nil {
			ln.Close()
			return err
		}
		s.adminSrv = a
	}

	mux := http.NewServeMux()
	mux.HandleFunc(s.cfg.Server.Path, s.handleWS)
	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	go func() {
		err := s.httpSrv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.errCh <- err
		}
	}()
	s.log.Info("wss: listening", "addr", ln.Addr().String(), "path", s.cfg.Server.Path)
	return nil
}

// Addr 返回监听地址。
func (s *Server) Addr() net.Addr {
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Errors 返回服务端错误。
func (s *Server) Errors() <-chan error { return s.errCh }

// ReloadConfig 重新加载配置文件中的设备与 Token/ACL，并热重载证书。
// 监听地址、路径与证书路径变更需要重启进程。
func (s *Server) ReloadConfig(path string) error {
	cfg, err := config.LoadServer(path)
	if err != nil {
		return err
	}
	if cfg.Server.Listen != s.cfg.Server.Listen || cfg.Server.Path != s.cfg.Server.Path {
		return errors.New("wss: listen/path changes require restart")
	}
	if cfg.Server.TLS.CertFile != s.cfg.Server.TLS.CertFile || cfg.Server.TLS.KeyFile != s.cfg.Server.TLS.KeyFile {
		return errors.New("wss: tls file path changes require restart")
	}
	if s.certs != nil {
		if err := s.certs.load(); err != nil {
			return err
		}
	}
	// 新密码只影响后续连接，已建立的会话保持有效。
	s.mu.Lock()
	s.cfg.Server.Password = cfg.Server.Password
	s.mu.Unlock()
	s.log.Info("wss: configuration reloaded")
	return nil
}

// authPassword 在锁内读取当前共享密码，避免与 SIGHUP 重载并发冲突。
func (s *Server) authPassword() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Server.Password
}

// Stats 返回管理接口所需的运行状态。
func (s *Server) Stats() admin.Snapshot {
	s.mu.Lock()
	sessions := len(s.sessions)
	s.mu.Unlock()
	c := s.reg.Counts()
	return admin.Snapshot{
		Status:        "ok",
		UptimeSeconds: int64(time.Since(s.startedAt) / time.Second),
		Sessions:      sessions,
		Devices:       c.Devices,
		OnlineDevices: c.OnlineDevices,
		Services:      c.Services,
	}
}

// Reload 重新加载 TLS 证书；明文模式为空操作。
func (s *Server) Reload() error {
	if s.certs == nil {
		return nil
	}
	if err := s.certs.load(); err != nil {
		return err
	}
	s.log.Info("wss: certificate reloaded", "cert", s.cfg.Server.TLS.CertFile)
	return nil
}

// Close 优雅关闭服务端。
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	adminSrv := s.adminSrv
	s.adminSrv = nil
	list := make([]*session.Session, 0, len(s.sessions))
	for sess := range s.sessions {
		list = append(list, sess)
	}
	hs := make([]*wsconn.Conn, 0, len(s.handshakes))
	for c := range s.handshakes {
		hs = append(hs, c)
	}
	s.mu.Unlock()

	// 先中止仍在握手的连接，避免 http.Server.Shutdown 等待读超时。
	for _, c := range hs {
		_ = c.Close()
	}

	if adminSrv != nil {
		if err := adminSrv.Close(ctx); err != nil {
			s.log.Warn("admin: shutdown", "err", err)
		}
	}
	for _, sess := range list {
		_ = sess.SendControl(protocol.TypeGoodbye, protocol.Goodbye{
			Code:    4003,
			Reason:  "server_shutdown",
			Message: "server is shutting down",
		})
		_ = sess.Close()
	}
	if s.httpSrv != nil {
		return s.httpSrv.Shutdown(ctx)
	}
	return nil
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed: use a WebSocket GET request", http.StatusMethodNotAllowed)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		// 普通 HTTP 访问时给出明确提示，避免用户误以为服务端故障。
		w.Header().Set("Upgrade", "websocket")
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUpgradeRequired)
		_, _ = w.Write([]byte("netrelay: WebSocket upgrade required.\n" +
			"此端点仅接受 WebSocket 连接，普通的 HTTP 访问无法使用。\n" +
			"请使用 WebSocket 客户端连接 wss://<host>:<port>" + s.cfg.Server.Path + "\n" +
			"并要求子协议 " + protocol.SubProtocol + "。\n"))
		return
	}
	if !hasSubProtocol(r, protocol.SubProtocol) {
		http.Error(w, "unsupported subprotocol", http.StatusBadRequest)
		return
	}
	ip := remoteIP(r)
	if !s.acquireIP(ip) {
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer s.releaseIP(ip)
	if !s.limiter.Allow(ip) {
		http.Error(w, "too many failures", http.StatusTooManyRequests)
		return
	}
	up := websocket.Upgrader{
		HandshakeTimeout: 10 * time.Second,
		ReadBufferSize:   32 * 1024,
		WriteBufferSize:  32 * 1024,
		Subprotocols:     []string{protocol.SubProtocol},
		CheckOrigin:      checkOrigin,
	}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		s.log.Warn("wss: upgrade failed", "remote", ip, "err", err)
		return
	}
	wc := wsconn.Wrap(conn)
	wc.SetReadLimit(protocol.MaxMessageSize)

	// 握手阶段也纳入关闭管理：Close 时主动断开，避免 Shutdown 被慢握手拖住。
	s.mu.Lock()
	s.handshakes[wc] = struct{}{}
	s.mu.Unlock()
	removeHandshake := func() {
		s.mu.Lock()
		delete(s.handshakes, wc)
		s.mu.Unlock()
	}

	limits := s.cfg.Server.Limits.ToProtocol()
	limits.HeartbeatIntervalMS = int(s.cfg.Server.Heartbeat.Interval.D() / time.Millisecond)
	res, err := handshake.Server(r.Context(), wc, handshake.ServerConfig{
		AuthTimeout:       s.cfg.Server.AuthTimeout.D(),
		ChallengeTTL:      s.cfg.Server.Auth.ChallengeTTL.D(),
		HeartbeatInterval: s.cfg.Server.Heartbeat.Interval.D(),
		Limits:            limits,
		Password:          s.authPassword(),
		Logger:            s.log,
	})
	removeHandshake()
	if err != nil {
		s.limiter.Fail(ip)
		s.log.Warn("wss: handshake failed", "remote", ip, "err", err)
		wc.Close()
		return
	}
	s.limiter.Success(ip)

	sess := session.New(wc, session.Config{
		Side:             session.ServerSide,
		DeviceID:         res.DeviceID,
		SessionID:        res.SessionID,
		Remote:           ip,
		Limits:           res.Limits,
		HeartbeatTimeout: s.cfg.Server.Heartbeat.Timeout.D(),
		Logger:           s.log.With("device", res.DeviceID, "session", res.SessionID),
	})
	sess.SetControlHandler(s.relay.HandleControl)
	sess.SetOpenHandler(s.relay.HandleOpen)

	old, err := s.reg.Register(res.DeviceID, res.DeviceName, sess, s.cfg.Server.Limits.MaxServicesPerDevice, s.cfg.Server.Limits.MaxDevices, s.cfg.Server.AllowTakeover)
	if err != nil {
		code := int(protocol.CodeConflict)
		msg := "device name already connected"
		if errors.Is(err, registry.ErrDeviceLimit) {
			code = int(protocol.CodeLimitExceeded)
			msg = "server device limit reached"
		}
		_ = wc.WriteControlFrame(protocol.TypeError, protocol.Error{
			Code:    code,
			Message: msg,
			Fatal:   true,
		})
		wc.Close()
		return
	}
	if old != nil {
		_ = old.SendControl(protocol.TypeGoodbye, protocol.Goodbye{
			Code:    4002,
			Reason:  "takeover",
			Message: "session taken over by a new connection",
		})
		_ = old.Close()
	}

	s.mu.Lock()
	s.sessions[sess] = struct{}{}
	s.mu.Unlock()
	s.log.Info("wss: device online", "device", res.DeviceID, "remote", ip)

	sess.Start()
	sess.Wait()

	s.mu.Lock()
	delete(s.sessions, sess)
	s.mu.Unlock()
	s.reg.Unbind(res.DeviceID, sess)
	s.log.Info("wss: device offline", "device", res.DeviceID, "err", sess.Err())
}

func (s *Server) acquireIP(ip string) bool {
	max := s.cfg.Server.Limits.MaxConnsPerIP
	if max <= 0 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ipConns[ip] >= max {
		return false
	}
	s.ipConns[ip]++
	return true
}

func (s *Server) releaseIP(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.ipConns[ip]; n > 1 {
		s.ipConns[ip] = n - 1
	} else {
		delete(s.ipConns, ip)
	}
}

func hasSubProtocol(r *http.Request, want string) bool {
	for _, p := range websocket.Subprotocols(r) {
		if p == want {
			return true
		}
	}
	return false
}

func checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// certReloader 支持通过 SIGHUP 原子切换证书。
type certReloader struct {
	certFile string
	keyFile  string
	current  atomic.Pointer[tls.Certificate]
}

func newCertReloader(certFile, keyFile string) (*certReloader, error) {
	r := &certReloader{certFile: certFile, keyFile: keyFile}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *certReloader) load() error {
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return err
	}
	r.current.Store(&cert)
	return nil
}

func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert := r.current.Load()
	if cert == nil {
		return nil, errors.New("wss: no certificate loaded")
	}
	return cert, nil
}

func tlsMinVersion(s string) uint16 {
	switch s {
	case "1.3":
		return tls.VersionTLS13
	default:
		return tls.VersionTLS12
	}
}

type failEntry struct {
	count       int
	windowStart time.Time
	bannedUntil time.Time
}

type failLimiter struct {
	mu        sync.Mutex
	max       int
	ban       time.Duration
	entries   map[string]*failEntry
	lastSweep time.Time
}

func newFailLimiter(max int, ban time.Duration) *failLimiter {
	if max <= 0 {
		max = 5
	}
	if ban <= 0 {
		ban = time.Minute
	}
	return &failLimiter{max: max, ban: ban, entries: make(map[string]*failEntry), lastSweep: time.Now()}
}

func (l *failLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[ip]
	if !ok {
		return true
	}
	now := time.Now()
	if now.Before(e.bannedUntil) {
		return false
	}
	if now.Sub(e.windowStart) > time.Minute {
		delete(l.entries, ip)
	}
	return true
}

func (l *failLimiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	// 定期回收已过期的条目，避免大量一次性失败 IP 让 map 无限增长。
	if now.Sub(l.lastSweep) > time.Minute {
		for k, e := range l.entries {
			if now.After(e.bannedUntil) && now.Sub(e.windowStart) > time.Minute {
				delete(l.entries, k)
			}
		}
		l.lastSweep = now
	}
	e, ok := l.entries[ip]
	if !ok || now.Sub(e.windowStart) > time.Minute {
		e = &failEntry{windowStart: now}
		l.entries[ip] = e
	}
	e.count++
	if e.count >= l.max {
		e.bannedUntil = now.Add(l.ban)
		e.count = 0
		e.windowStart = now
	}
}

func (l *failLimiter) Success(ip string) {
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}
