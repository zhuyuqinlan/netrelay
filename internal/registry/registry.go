// Package registry 维护内存中的设备与服务目录。
//
// 设备身份完全由服务端在握手时生成：客户端只提供名称，连接断开即从注册表移除。
package registry

import (
	"errors"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/session"
)

var serviceNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Service 是运行时的服务定义。
type Service struct {
	ID          string
	DeviceID    string
	Name        string
	Protocol    string
	Target      string
	Description string
	UpdatedAt   time.Time
}

// Device 是运行时的设备状态。
type Device struct {
	ID          string
	Name        string
	Online      bool
	Session     *session.Session
	LastSeen    time.Time
	Services    map[string]*Service
	MaxServices int
}

// Registry 是内存注册表。
type Registry struct {
	mu       sync.RWMutex
	devices  map[string]*Device
	names    map[string]string // 设备名 -> 设备 ID
	services map[string]*Service
}

// New 创建空注册表。
func New() *Registry {
	return &Registry{
		devices:  make(map[string]*Device),
		names:    make(map[string]string),
		services: make(map[string]*Service),
	}
}

// ErrTakeover 表示同名设备已在线且不允许接管。
var ErrTakeover = errors.New("registry: device name already online")

// ErrDeviceLimit 表示在线设备数已达上限。
var ErrDeviceLimit = errors.New("registry: device limit reached")

// Register 登记一个由服务端分配 ID 的设备并绑定会话。
// 同名设备会自动接管：返回被替换的旧会话，由调用方负责关闭。
// maxDevices > 0 时在同一临界区内校验在线设备上限，避免并发握手超限。
func (r *Registry) Register(id, name string, sess *session.Session, maxServices, maxDevices int, allowTakeover bool) (*session.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if maxServices <= 0 {
		maxServices = protocol.DefaultLimits().MaxServices
	}

	var old *session.Session
	if oldID, ok := r.names[name]; ok {
		prev := r.devices[oldID]
		if prev != nil {
			if prev.Session != nil && prev.Session != sess {
				if !allowTakeover {
					return prev.Session, ErrTakeover
				}
				old = prev.Session
			}
			for _, svc := range prev.Services {
				delete(r.services, svc.ID)
			}
			delete(r.devices, oldID)
		}
		delete(r.names, name)
	}

	if maxDevices > 0 {
		if _, exists := r.devices[id]; !exists && len(r.devices) >= maxDevices {
			return nil, ErrDeviceLimit
		}
	}

	now := time.Now()
	r.devices[id] = &Device{
		ID:          id,
		Name:        name,
		Online:      true,
		Session:     sess,
		LastSeen:    now,
		Services:    make(map[string]*Service),
		MaxServices: maxServices,
	}
	r.names[name] = id
	return old, nil
}

// Touch 更新设备的最后活动时间。
func (r *Registry) Touch(id string) {
	r.mu.Lock()
	if d := r.devices[id]; d != nil {
		d.LastSeen = time.Now()
	}
	r.mu.Unlock()
}

// Unbind 解除会话绑定并删除设备及其服务。仅当会话匹配时生效。
func (r *Registry) Unbind(id string, sess *session.Session) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[id]
	if !ok || d.Session != sess {
		return false
	}
	for _, svc := range d.Services {
		delete(r.services, svc.ID)
	}
	if cur, ok := r.names[d.Name]; ok && cur == id {
		delete(r.names, d.Name)
	}
	delete(r.devices, id)
	return true
}

// Name 返回设备名称。
func (r *Registry) Name(id string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if d, ok := r.devices[id]; ok {
		return d.Name
	}
	return ""
}

// IDByName 按设备名查询当前在线设备 ID。
func (r *Registry) IDByName(name string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.names[name]
	return id, ok
}

// Session 返回在线设备的会话。
func (r *Registry) Session(id string) (*session.Session, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	if !ok || d.Session == nil {
		return nil, false
	}
	return d.Session, true
}

// Publish 发布或更新服务。
func (r *Registry) Publish(deviceID string, p protocol.ServicePublish) (*Service, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[deviceID]
	if !ok {
		return nil, "", errors.New("registry: unknown device")
	}
	name := strings.TrimSpace(p.Name)
	if !serviceNameRE.MatchString(name) {
		return nil, "", protocolErr(protocol.CodeBadRequest, "invalid service name")
	}
	if len(p.Target) > 255 {
		return nil, "", protocolErr(protocol.CodeBadRequest, "target is too long")
	}
	host, port, err := net.SplitHostPort(p.Target)
	if err != nil || host == "" {
		return nil, "", protocolErr(protocol.CodeBadRequest, "target must be host:port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return nil, "", protocolErr(protocol.CodeBadRequest, "invalid target port")
	}
	if len(p.Description) > 200 {
		return nil, "", protocolErr(protocol.CodeBadRequest, "description is too long")
	}

	id := protocol.ServiceID(deviceID, name)
	if other, exists := r.services[id]; exists && other.DeviceID != deviceID {
		return nil, "", protocolErr(protocol.CodeConflict, "service id collision")
	}
	svc, exists := d.Services[name]
	if !exists {
		if len(d.Services) >= d.MaxServices {
			return nil, "", protocolErr(protocol.CodeLimitExceeded, "too many services")
		}
		svc = &Service{ID: id, DeviceID: deviceID, Name: name}
	}
	svc.Protocol = "tcp"
	svc.Target = p.Target
	svc.Description = p.Description
	svc.UpdatedAt = time.Now()
	d.Services[name] = svc
	r.services[id] = svc
	state := "published"
	if exists {
		state = "updated"
	}
	return svc, state, nil
}

// Unpublish 撤销服务，仅允许所属设备操作。
func (r *Registry) Unpublish(deviceID, serviceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	svc, ok := r.services[serviceID]
	if !ok {
		return protocolErr(protocol.CodeNotFound, "service not found")
	}
	if svc.DeviceID != deviceID {
		return protocolErr(protocol.CodeForbidden, "not service owner")
	}
	delete(r.services, serviceID)
	if d := r.devices[deviceID]; d != nil {
		delete(d.Services, svc.Name)
	}
	return nil
}

// Service 按 ID 查询服务。
func (r *Registry) Service(id string) (*Service, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	svc, ok := r.services[id]
	return svc, ok
}

// ServiceByName 按设备 ID 与服务名查询。
func (r *Registry) ServiceByName(deviceID, name string) (*Service, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[deviceID]
	if !ok {
		return nil, false
	}
	svc, ok := d.Services[name]
	return svc, ok
}

// ListServices 返回服务列表，按 Service ID 稳定排序。
func (r *Registry) ListServices(requester string, includeSelf bool) []protocol.ServiceInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]protocol.ServiceInfo, 0, len(r.services))
	for _, svc := range r.services {
		if !includeSelf && svc.DeviceID == requester {
			continue
		}
		d := r.devices[svc.DeviceID]
		info := protocol.ServiceInfo{
			ServiceID:   svc.ID,
			DeviceID:    svc.DeviceID,
			Name:        svc.Name,
			Protocol:    "tcp",
			Description: svc.Description,
			Online:      d != nil && d.Online,
			UpdatedAt:   svc.UpdatedAt.Unix(),
		}
		if d != nil {
			info.DeviceName = d.Name
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServiceID < out[j].ServiceID })
	return out
}

// Counts 是注册表计数快照。
type Counts struct {
	Devices       int
	OnlineDevices int
	Services      int
}

// Counts 返回当前设备与服务计数。
func (r *Registry) Counts() Counts {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c := Counts{Devices: len(r.devices), Services: len(r.services)}
	for _, d := range r.devices {
		if d.Online {
			c.OnlineDevices++
		}
	}
	return c
}

// Devices 返回设备快照。
func (r *Registry) Devices() []protocol.DeviceInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]protocol.DeviceInfo, 0, len(r.devices))
	for _, d := range r.devices {
		info := protocol.DeviceInfo{
			DeviceID:          d.ID,
			DeviceName:        d.Name,
			Online:            d.Online,
			PublishedServices: len(d.Services),
		}
		if !d.LastSeen.IsZero() {
			info.LastSeen = d.LastSeen.Unix()
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// DeviceStatus 返回设备在线与最后在线时间。
func (r *Registry) DeviceStatus(id string) (bool, time.Time) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	if !ok {
		return false, time.Time{}
	}
	return d.Online, d.LastSeen
}

// codedError 是带错误码的错误。
type codedError struct {
	Code    protocol.ErrorCode
	Message string
}

func (e codedError) Error() string { return "registry: " + e.Code.Name() + ": " + e.Message }

func protocolErr(code protocol.ErrorCode, msg string) error {
	return codedError{Code: code, Message: msg}
}

// CodeOf 提取错误码；非带码错误返回 INTERNAL。
func CodeOf(err error) protocol.ErrorCode {
	var ce codedError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return protocol.CodeInternal
}
