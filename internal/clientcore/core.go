// Package clientcore 实现 NetRelay 客户端核心：连接、发布、映射与入站流处理。
package clientcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/handshake"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/relay"
	"github.com/zhuyuqinlan/netrelay/internal/session"
	"github.com/zhuyuqinlan/netrelay/internal/version"
	"github.com/zhuyuqinlan/netrelay/internal/wsclient"
)

type rpcResult struct {
	typ     protocol.Type
	payload []byte
}

// Mapping 是运行中的本地映射。
type Mapping struct {
	ID      string
	Listen  string
	cfg     config.Mapping
	ln      net.Listener
	enabled atomic.Bool
	core    *Core
}

// Addr 返回实际监听地址。
func (m *Mapping) Addr() net.Addr {
	if m.ln == nil {
		return nil
	}
	return m.ln.Addr()
}

// Core 是客户端核心。
type Core struct {
	cfg *config.Client
	log *slog.Logger

	mu          sync.RWMutex
	sess        *session.Session
	deviceID    string // 服务端在握手时分配的临时设备 ID
	services    map[string]protocol.ServiceInfo
	byName      map[string]string
	devices     []protocol.DeviceInfo
	connectedAt time.Time
	reconnects  atomic.Uint64

	// pubMu 保护 published 与 cfg.Publish；pubOpMu 串行化发布/撤销操作，
	// 且不在等待网络响应期间持有 pubMu，避免与读循环中的 handleOpen 死锁。
	pubMu     sync.RWMutex
	pubOpMu   sync.Mutex
	published map[string]config.Publish // 服务名 -> 发布配置
	serviceID map[string]string         // 服务名 -> 当前会话内的服务 ID

	// mapMu 保护映射列表及其监听器。
	mapMu    sync.Mutex
	mappings []*Mapping

	rpcMu   sync.Mutex
	rpcSeq  atomic.Uint64
	pending map[uint64]chan rpcResult

	ready     chan struct{}
	readyOnce sync.Once

	closed    chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// New 创建客户端核心。
func New(cfg *config.Client, log *slog.Logger) *Core {
	if log == nil {
		log = slog.Default()
	}
	c := &Core{
		cfg:       cfg,
		log:       log.With("device", cfg.Device.Name),
		services:  make(map[string]protocol.ServiceInfo),
		byName:    make(map[string]string),
		published: make(map[string]config.Publish),
		serviceID: make(map[string]string),
		pending:   make(map[uint64]chan rpcResult),
		ready:     make(chan struct{}),
		closed:    make(chan struct{}),
	}
	for _, p := range cfg.Publish {
		c.published[p.Name] = p
	}
	return c
}

// Start 启动本地映射监听与连接循环。
func (c *Core) Start(ctx context.Context) error {
	for _, mcfg := range c.cfg.Mappings {
		m := &Mapping{ID: mcfg.ID, Listen: mcfg.Listen, cfg: mcfg, core: c}
		if mcfg.IsEnabled() {
			ln, err := net.Listen("tcp", mcfg.Listen)
			if err != nil {
				c.closeMappings()
				return fmt.Errorf("clientcore: mapping %s listen: %w", mcfg.ID, err)
			}
			m.ln = ln
			m.enabled.Store(true)
			c.wg.Add(1)
			go m.acceptLoop(ln)
		}
		c.mapMu.Lock()
		c.mappings = append(c.mappings, m)
		c.mapMu.Unlock()
	}
	c.wg.Add(1)
	go c.loop(ctx)
	return nil
}

// WaitReady 等待首次认证与发布完成。
func (c *Core) WaitReady(ctx context.Context) error {
	select {
	case <-c.ready:
		return nil
	case <-c.closed:
		return session.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close 关闭核心。
func (c *Core) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		c.closeMappings()
		c.mu.RLock()
		sess := c.sess
		c.mu.RUnlock()
		if sess != nil {
			_ = sess.SendControl(protocol.TypeGoodbye, protocol.Goodbye{
				Code:   4000,
				Reason: "client_shutdown",
			})
			_ = sess.Close()
		}
	})
	return nil
}

// Wait 等待后台协程退出。
func (c *Core) Wait() { c.wg.Wait() }

// MappingAddr 返回映射实际监听地址。
func (c *Core) MappingAddr(id string) string {
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	for _, m := range c.mappings {
		if m.ID == id {
			if a := m.Addr(); a != nil {
				return a.String()
			}
		}
	}
	return ""
}

// Online 报告是否已连接。
func (c *Core) Online() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sess != nil
}

func (c *Core) closeMappings() {
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	for _, m := range c.mappings {
		m.stop()
	}
}

func (c *Core) loop(ctx context.Context) {
	defer c.wg.Done()
	backoff := c.cfg.Server.Reconnect.MinDelay.D()
	if backoff <= 0 {
		backoff = time.Second
	}
	maxBackoff := c.cfg.Server.Reconnect.MaxDelay.D()
	if maxBackoff < backoff {
		maxBackoff = backoff
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.closed:
			return
		default:
		}
		err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		select {
		case <-c.closed:
			return
		default:
		}
		c.reconnects.Add(1)
		c.log.Warn("client: disconnected, retrying", "err", err, "backoff", backoff)
		jitter := time.Duration(rand.Float64() * c.cfg.Server.Reconnect.Jitter * float64(backoff))
		timer := time.NewTimer(backoff + jitter)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-c.closed:
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (c *Core) connectAndServe(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, c.cfg.Server.ConnectTimeout.D())
	defer cancel()
	wc, err := wsclient.Dial(dialCtx, c.cfg)
	if err != nil {
		return err
	}
	res, err := handshake.Client(dialCtx, wc, handshake.ClientConfig{
		DeviceName:    c.cfg.Device.Name,
		Password:      c.cfg.Server.Password,
		ClientVersion: version.Version,
	})
	if err != nil {
		wc.Close()
		return err
	}
	limits := res.Limits
	if limits.HeartbeatIntervalMS <= 0 {
		limits.HeartbeatIntervalMS = int(c.cfg.Server.HeartbeatInterval.D() / time.Millisecond)
	}
	sess := session.New(wc, session.Config{
		Side:      session.ClientSide,
		DeviceID:  res.DeviceID,
		SessionID: res.SessionID,
		Remote:    c.cfg.Server.URL,
		Limits:    limits,
		Logger:    c.log.With("session", res.SessionID),
	})
	sess.SetControlHandler(c.handleControl)
	sess.SetOpenHandler(c.handleOpen)
	sess.Start()

	c.mu.Lock()
	c.deviceID = res.DeviceID
	c.mu.Unlock()
	c.setSession(sess)
	c.touchConnected(time.Now())
	c.log.Info("client: connected", "session", res.SessionID)

	pubCtx, pubCancel := context.WithTimeout(ctx, 15*time.Second)
	err = c.publishAll(pubCtx, sess)
	if err == nil {
		err = c.refreshServices(pubCtx, sess)
	}
	if err == nil {
		err = c.RefreshDevices(pubCtx)
	}
	pubCancel()
	if err != nil {
		c.log.Warn("client: initial publish failed", "err", err)
	}
	c.readyOnce.Do(func() { close(c.ready) })

	select {
	case <-ctx.Done():
	case <-c.closed:
		_ = sess.SendControl(protocol.TypeGoodbye, protocol.Goodbye{Code: 4000, Reason: "client_shutdown"})
	case <-sess.Done():
	}

	c.mu.Lock()
	if c.sess == sess {
		c.sess = nil
		c.deviceID = ""
	}
	c.mu.Unlock()
	_ = sess.Close()
	return sess.Err()
}

func (c *Core) setSession(sess *session.Session) {
	c.mu.Lock()
	c.sess = sess
	c.mu.Unlock()
}

func (c *Core) currentSession() *session.Session {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sess
}

// waitSession 在断线期间为本地映射保留一个短等待窗口，避免客户端
// 恰好在重连时把用户连接直接拒绝。
func (c *Core) waitSession(ctx context.Context, d time.Duration) *session.Session {
	if s := c.currentSession(); s != nil {
		return s
	}
	if d <= 0 {
		return nil
	}
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if s := c.currentSession(); s != nil {
			return s
		}
		select {
		case <-ctx.Done():
			return nil
		case <-c.closed:
			return nil
		case <-deadline.C:
			return nil
		case <-ticker.C:
		}
	}
}

func (c *Core) handleControl(s *session.Session, t protocol.Type, payload []byte) {
	var idr struct {
		ReqID uint64 `json:"req_id"`
	}
	_ = json.Unmarshal(payload, &idr)
	c.rpcMu.Lock()
	ch := c.pending[idr.ReqID]
	if ch != nil {
		delete(c.pending, idr.ReqID)
	}
	c.rpcMu.Unlock()
	if ch != nil {
		select {
		case ch <- rpcResult{typ: t, payload: payload}:
		default:
		}
		return
	}
	c.log.Debug("client: unsolicited control", "type", t)
}

func (c *Core) newCall() (uint64, chan rpcResult) {
	id := c.rpcSeq.Add(1)
	ch := make(chan rpcResult, 1)
	c.rpcMu.Lock()
	c.pending[id] = ch
	c.rpcMu.Unlock()
	return id, ch
}

// discardCall 在请求未能进入 await 时清理 pending，避免发送失败后条目泄漏。
func (c *Core) discardCall(id uint64) {
	c.rpcMu.Lock()
	delete(c.pending, id)
	c.rpcMu.Unlock()
}

func (c *Core) await(ctx context.Context, sess *session.Session, id uint64, ch chan rpcResult) (rpcResult, error) {
	select {
	case r := <-ch:
		if r.typ == protocol.TypeError {
			var e protocol.Error
			_ = protocol.DecodePayload(r.payload, &e)
			return r, fmt.Errorf("client: server error %s: %s", protocol.ErrorCode(e.Code).Name(), e.Message)
		}
		return r, nil
	case <-ctx.Done():
	case <-sess.Done():
	case <-c.closed:
	}
	c.rpcMu.Lock()
	delete(c.pending, id)
	c.rpcMu.Unlock()
	if ctx.Err() != nil {
		return rpcResult{}, ctx.Err()
	}
	return rpcResult{}, session.ErrClosed
}

func (c *Core) publishAll(ctx context.Context, sess *session.Session) error {
	c.pubOpMu.Lock()
	defer c.pubOpMu.Unlock()
	c.pubMu.RLock()
	pubs := append([]config.Publish(nil), c.cfg.Publish...)
	c.pubMu.RUnlock()
	var firstErr error
	for _, p := range pubs {
		id, ch := c.newCall()
		req := protocol.ServicePublish{
			ReqID:       id,
			Name:        p.Name,
			Protocol:    "tcp",
			Target:      p.Target,
			Description: p.Description,
		}
		if err := sess.SendControl(protocol.TypeServicePublish, req); err != nil {
			c.discardCall(id)
			return err
		}
		res, err := c.await(ctx, sess, id, ch)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			// 发布失败时清掉上一会话遗留的 service ID，避免 Unpublish 使用失效 ID。
			c.pubMu.Lock()
			delete(c.serviceID, p.Name)
			c.pubMu.Unlock()
			c.log.Warn("client: publish failed", "service", p.Name, "err", err)
			continue
		}
		var ok protocol.ServicePublishOK
		if err := protocol.DecodePayload(res.payload, &ok); err != nil {
			return err
		}
		c.pubMu.Lock()
		c.serviceID[ok.Name] = ok.ServiceID
		c.pubMu.Unlock()
		c.log.Info("client: service published", "service", ok.Name, "id", ok.ServiceID, "state", ok.State)
	}
	return firstErr
}

func (c *Core) refreshServices(ctx context.Context, sess *session.Session) error {
	offset := 0
	seen := make(map[string]protocol.ServiceInfo)
	byName := make(map[string]string)
	for {
		id, ch := c.newCall()
		if err := sess.SendControl(protocol.TypeServiceList, protocol.ServiceList{
			ReqID:       id,
			Offset:      offset,
			Limit:       200,
			IncludeSelf: true,
		}); err != nil {
			c.discardCall(id)
			return err
		}
		res, err := c.await(ctx, sess, id, ch)
		if err != nil {
			return err
		}
		var list protocol.ServiceListResult
		if err := protocol.DecodePayload(res.payload, &list); err != nil {
			return err
		}
		for _, svc := range list.Services {
			seen[svc.ServiceID] = svc
			byName[svc.DeviceName+"\x00"+svc.Name] = svc.ServiceID
		}
		if list.NextOffset == nil {
			break
		}
		offset = *list.NextOffset
	}
	c.mu.Lock()
	c.services = seen
	c.byName = byName
	c.mu.Unlock()
	return nil
}

func (c *Core) resolve(ctx context.Context, sess *session.Session, deviceName, name string) (string, error) {
	if deviceName == "" {
		deviceName = c.cfg.Device.Name
	}
	key := deviceName + "\x00" + name
	c.mu.RLock()
	id := c.byName[key]
	c.mu.RUnlock()
	if id != "" {
		return id, nil
	}
	if err := c.refreshServices(ctx, sess); err != nil {
		return "", err
	}
	c.mu.RLock()
	id = c.byName[key]
	c.mu.RUnlock()
	if id == "" {
		return "", fmt.Errorf("client: service %s/%s not found", deviceName, name)
	}
	return id, nil
}

func (m *Mapping) acceptLoop(ln net.Listener) {
	defer m.core.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-m.core.closed:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			m.core.log.Warn("mapping: accept", "mapping", m.ID, "err", err)
			continue
		}
		m.core.wg.Add(1)
		go func() {
			defer m.core.wg.Done()
			m.core.handleLocal(m, m.cfg, conn)
		}()
	}
}

func (c *Core) handleLocal(m *Mapping, mcfg config.Mapping, conn net.Conn) {
	defer conn.Close()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 10*time.Second)
	sess := c.waitSession(waitCtx, 10*time.Second)
	waitCancel()
	if sess == nil {
		c.log.Warn("mapping: no active session", "mapping", m.ID)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	serviceID, err := c.resolve(ctx, sess, mcfg.Device, mcfg.Service)
	if err != nil {
		c.log.Warn("mapping: resolve", "mapping", m.ID, "err", err)
		return
	}
	open := func(id string) (*session.Stream, error) {
		return sess.OpenStream(ctx, protocol.OpenStream{
			ServiceID: id,
			MappingID: m.ID,
		})
	}
	st, err := open(serviceID)
	if err != nil && isStaleService(err) {
		// 目标设备可能已重连并拿到新的服务 ID：刷新列表后重试一次。
		if rerr := c.refreshServices(ctx, sess); rerr == nil {
			if id, rerr := c.resolve(ctx, sess, mcfg.Device, mcfg.Service); rerr == nil {
				st, err = open(id)
			}
		}
	}
	if err != nil {
		c.log.Warn("mapping: open stream", "mapping", m.ID, "err", err)
		return
	}
	relay.Pipe(st, conn)
}

func (c *Core) handleOpen(_ *session.Session, st *session.Stream, open protocol.OpenStream) {
	c.pubMu.RLock()
	pub, ok := c.published[open.ServiceName]
	c.pubMu.RUnlock()
	if !ok {
		_ = st.Reject(protocol.CodeNotFound, "service not published")
		return
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.Dial("tcp", pub.Target)
	if err != nil {
		c.log.Warn("client: dial target failed", "service", pub.Name, "err", err)
		_ = st.Reject(protocol.CodeInternal, "target dial failed")
		return
	}
	if err := st.Accept(); err != nil {
		conn.Close()
		return
	}
	c.log.Info("client: inbound stream", "service", pub.Name, "from", open.OriginDeviceID, "stream", st.ID())
	relay.Pipe(conn, st)
}

// isStaleService 判断打开失败是否可能因为缓存的服务 ID 过期。
func isStaleService(err error) bool {
	var rej *session.RejectError
	if errors.As(err, &rej) {
		switch rej.Code {
		case protocol.CodeNotFound, protocol.CodeOffline:
			return true
		}
	}
	return false
}
