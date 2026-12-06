package clientcore

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

var (
	// ErrOffline 表示当前没有可用的服务器会话。
	ErrOffline = errors.New("clientcore: offline")
	// ErrMappingExists 表示映射 ID 重复。
	ErrMappingExists = errors.New("clientcore: mapping already exists")
	// ErrMappingNotFound 表示映射不存在。
	ErrMappingNotFound = errors.New("clientcore: mapping not found")
)

// Status 是客户端核心的运行状态快照。
type Status struct {
	DeviceID     string `json:"device_id"`
	DeviceName   string `json:"device_name"`
	ServerURL    string `json:"server_url"`
	Online       bool   `json:"online"`
	SessionID    string `json:"session_id,omitempty"`
	ConnectedAt  int64  `json:"connected_at,omitempty"`
	UptimeMS     int64  `json:"uptime_ms"`
	Services     int    `json:"services"`
	Published    int    `json:"published"`
	Mappings     int    `json:"mappings"`
	BytesIn      int64  `json:"bytes_in"`
	BytesOut     int64  `json:"bytes_out"`
	StreamsOpen  int64  `json:"streams_open"`
	StreamsTotal uint64 `json:"streams_total"`
	Reconnects   uint64 `json:"reconnects"`
}

// MappingInfo 是映射的只读快照。
type MappingInfo struct {
	ID      string `json:"id"`
	Listen  string `json:"listen"`
	Device  string `json:"device"`
	Service string `json:"service"`
	Enabled bool   `json:"enabled"`
	Addr    string `json:"addr,omitempty"`
}

// Status 返回当前状态快照。
func (c *Core) Status() Status {
	c.mu.RLock()
	sess := c.sess
	services := len(c.services)
	connectedAt := c.connectedAt
	reconnects := c.reconnects.Load()
	c.mu.RUnlock()
	c.pubMu.RLock()
	published := len(c.published)
	c.pubMu.RUnlock()

	c.mu.RLock()
	deviceID := c.deviceID
	c.mu.RUnlock()
	st := Status{
		DeviceID:   deviceID,
		DeviceName: c.cfg.Device.Name,
		ServerURL:  c.cfg.Server.URL,
		Online:     sess != nil,
		Services:   services,
		Published:  published,
		Mappings:   len(c.Mappings()),
		Reconnects: reconnects,
	}
	if sess != nil {
		st.SessionID = sess.ID()
		st.ConnectedAt = connectedAt.Unix()
		ss := sess.Stats()
		st.UptimeMS = ss.UptimeMS
		st.BytesIn = ss.BytesIn
		st.BytesOut = ss.BytesOut
		st.StreamsOpen = ss.StreamsOpen
		st.StreamsTotal = ss.StreamsTotal
	}
	return st
}

// Services 返回最近一次服务列表快照。
func (c *Core) Services() []protocol.ServiceInfo {
	c.mu.RLock()
	out := make([]protocol.ServiceInfo, 0, len(c.services))
	for _, svc := range c.services {
		out = append(out, svc)
	}
	c.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ServiceID < out[j].ServiceID })
	return out
}

// Devices 返回最近一次设备列表快照。
func (c *Core) Devices() []protocol.DeviceInfo {
	c.mu.RLock()
	out := make([]protocol.DeviceInfo, 0, len(c.devices))
	out = append(out, c.devices...)
	c.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// RefreshServices 主动拉取服务列表。
func (c *Core) RefreshServices(ctx context.Context) error {
	sess := c.currentSession()
	if sess == nil {
		return ErrOffline
	}
	return c.refreshServices(ctx, sess)
}

// RefreshDevices 主动拉取设备列表并更新缓存。
func (c *Core) RefreshDevices(ctx context.Context) error {
	sess := c.currentSession()
	if sess == nil {
		return ErrOffline
	}
	offset := 0
	var all []protocol.DeviceInfo
	for {
		id, ch := c.newCall()
		if err := sess.SendControl(protocol.TypeDeviceList, protocol.DeviceList{
			ReqID:  id,
			Offset: offset,
			Limit:  200,
		}); err != nil {
			c.discardCall(id)
			return err
		}
		res, err := c.await(ctx, sess, id, ch)
		if err != nil {
			return err
		}
		var list protocol.DeviceListResult
		if err := protocol.DecodePayload(res.payload, &list); err != nil {
			return err
		}
		all = append(all, list.Devices...)
		if list.NextOffset == nil {
			break
		}
		offset = *list.NextOffset
	}
	c.mu.Lock()
	c.devices = all
	c.mu.Unlock()
	return nil
}

// Mappings 返回全部映射（含禁用项）。
func (c *Core) Mappings() []MappingInfo {
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	out := make([]MappingInfo, 0, len(c.mappings))
	for _, m := range c.mappings {
		out = append(out, m.info())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// AddMapping 动态新增并启动一个映射。
func (c *Core) AddMapping(mcfg config.Mapping) (MappingInfo, error) {
	if mcfg.ID == "" {
		return MappingInfo{}, errors.New("clientcore: mapping id is required")
	}
	if mcfg.Listen == "" || mcfg.Service == "" {
		return MappingInfo{}, errors.New("clientcore: mapping listen and service are required")
	}
	select {
	case <-c.closed:
		return MappingInfo{}, ErrClosedCore
	default:
	}

	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	select {
	case <-c.closed:
		return MappingInfo{}, ErrClosedCore
	default:
	}
	for _, m := range c.mappings {
		if m.ID == mcfg.ID {
			return MappingInfo{}, ErrMappingExists
		}
	}
	m := &Mapping{ID: mcfg.ID, Listen: mcfg.Listen, cfg: mcfg, core: c}
	if mcfg.IsEnabled() {
		ln, err := net.Listen("tcp", mcfg.Listen)
		if err != nil {
			return MappingInfo{}, fmt.Errorf("clientcore: mapping %s listen: %w", mcfg.ID, err)
		}
		m.ln = ln
		m.enabled.Store(true)
		c.wg.Add(1)
		go m.acceptLoop(ln)
	}
	c.mappings = append(c.mappings, m)
	c.syncMappingConfigLocked()
	return m.info(), nil
}

// RemoveMapping 停止并删除一个映射。
func (c *Core) RemoveMapping(id string) error {
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	for i, m := range c.mappings {
		if m.ID != id {
			continue
		}
		m.stop()
		c.mappings = append(c.mappings[:i], c.mappings[i+1:]...)
		c.syncMappingConfigLocked()
		return nil
	}
	return ErrMappingNotFound
}

// SetMappingEnabled 启停一个已有映射，保留配置项。
func (c *Core) SetMappingEnabled(id string, enabled bool) (MappingInfo, error) {
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	for _, m := range c.mappings {
		if m.ID != id {
			continue
		}
		if m.enabled.Load() == enabled {
			return m.info(), nil
		}
		if enabled {
			select {
			case <-c.closed:
				return MappingInfo{}, ErrClosedCore
			default:
			}
			ln, err := net.Listen("tcp", m.Listen)
			if err != nil {
				return MappingInfo{}, fmt.Errorf("clientcore: mapping %s listen: %w", m.ID, err)
			}
			m.ln = ln
			m.enabled.Store(true)
			c.wg.Add(1)
			go m.acceptLoop(ln)
		} else {
			m.stop()
		}
		c.syncMappingConfigLocked()
		return m.info(), nil
	}
	return MappingInfo{}, ErrMappingNotFound
}

// ErrClosedCore 表示核心已关闭。
var ErrClosedCore = errors.New("clientcore: closed")

// syncMappingConfigLocked 让内存配置与运行中的映射保持一致（调用方需持有 mapMu）。
func (c *Core) syncMappingConfigLocked() {
	out := make([]config.Mapping, 0, len(c.mappings))
	for _, m := range c.mappings {
		mc := m.cfg
		enabled := m.enabled.Load()
		mc.Enabled = &enabled
		out = append(out, mc)
	}
	c.cfg.Mappings = out
}

func (m *Mapping) info() MappingInfo {
	info := MappingInfo{
		ID:      m.ID,
		Listen:  m.Listen,
		Device:  m.cfg.Device,
		Service: m.cfg.Service,
		Enabled: m.enabled.Load(),
	}
	if m.ln != nil {
		if a := m.ln.Addr(); a != nil {
			info.Addr = a.String()
		}
	}
	return info
}

func (m *Mapping) stop() {
	m.enabled.Store(false)
	if m.ln != nil {
		_ = m.ln.Close()
		m.ln = nil
	}
}

// Publish 在运行时发布或更新一个服务，并写入内存配置。
func (c *Core) Publish(ctx context.Context, p config.Publish) error {
	if p.Name == "" {
		return errors.New("clientcore: publish name is required")
	}
	if p.Target == "" {
		return errors.New("clientcore: publish target is required")
	}
	c.pubOpMu.Lock()
	defer c.pubOpMu.Unlock()

	sess := c.currentSession()
	if sess == nil {
		return ErrOffline
	}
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
		return err
	}
	var ok protocol.ServicePublishOK
	if err := protocol.DecodePayload(res.payload, &ok); err != nil {
		return err
	}
	c.pubMu.Lock()
	c.published[ok.Name] = p
	c.serviceID[ok.Name] = ok.ServiceID
	c.upsertPublishConfigLocked(p)
	c.pubMu.Unlock()
	c.log.Info("client: service published", "service", ok.Name, "id", ok.ServiceID, "state", ok.State)
	return nil
}

// Unpublish 撤销一个已发布服务。
func (c *Core) Unpublish(ctx context.Context, name string) error {
	c.pubOpMu.Lock()
	defer c.pubOpMu.Unlock()

	c.pubMu.RLock()
	_, ok := c.published[name]
	serviceID := c.serviceID[name]
	c.pubMu.RUnlock()
	if !ok || serviceID == "" {
		return fmt.Errorf("clientcore: service %q is not published", name)
	}
	sess := c.currentSession()
	if sess == nil {
		return ErrOffline
	}
	id, ch := c.newCall()
	if err := sess.SendControl(protocol.TypeServiceRemove, protocol.ServiceUnpublish{
		ReqID:     id,
		ServiceID: serviceID,
	}); err != nil {
		c.discardCall(id)
		return err
	}
	if _, err := c.await(ctx, sess, id, ch); err != nil {
		return err
	}
	c.pubMu.Lock()
	delete(c.published, name)
	delete(c.serviceID, name)
	c.removePublishConfigLocked(name)
	c.pubMu.Unlock()
	c.log.Info("client: service unpublished", "service", name, "id", serviceID)
	return nil
}

// Published 返回当前已发布的服务配置副本。
func (c *Core) Published() []config.Publish {
	c.pubMu.RLock()
	defer c.pubMu.RUnlock()
	out := make([]config.Publish, 0, len(c.published))
	for _, p := range c.published {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (c *Core) upsertPublishConfigLocked(p config.Publish) {
	for i := range c.cfg.Publish {
		if c.cfg.Publish[i].Name == p.Name {
			c.cfg.Publish[i] = p
			return
		}
	}
	c.cfg.Publish = append(c.cfg.Publish, p)
}

func (c *Core) removePublishConfigLocked(name string) {
	out := c.cfg.Publish[:0]
	for _, p := range c.cfg.Publish {
		if p.Name == name {
			continue
		}
		out = append(out, p)
	}
	c.cfg.Publish = out
}

// ConfigSnapshot 返回当前运行时配置的安全副本（含运行期新增的发布与映射）。
// 调用方可以序列化或写盘，不会与核心内部修改产生数据竞争。
func (c *Core) ConfigSnapshot() config.Client {
	c.pubMu.RLock()
	published := append([]config.Publish(nil), c.cfg.Publish...)
	c.pubMu.RUnlock()

	c.mapMu.Lock()
	mappings := append([]config.Mapping(nil), c.cfg.Mappings...)
	c.mapMu.Unlock()

	cfg := config.Client{
		Device:    c.cfg.Device,
		Server:    c.cfg.Server,
		Log:       c.cfg.Log,
		ConfigDir: c.cfg.ConfigDir,
		Publish:   published,
		Mappings:  mappings,
	}
	return cfg
}

// touchConnected 记录连接建立时间。
func (c *Core) touchConnected(t time.Time) {
	c.mu.Lock()
	c.connectedAt = t
	c.mu.Unlock()
}
