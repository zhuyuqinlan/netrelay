// Package registry 维护设备、服务、在线状态与访问控制。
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

	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/session"
)

var serviceNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// AuthInfo 是握手需要的设备身份。
type AuthInfo struct {
	ID    string
	Name  string
	Token string
}

// Service 是运行时的服务定义。
type Service struct {
	ID          string
	DeviceID    string
	Name        string
	Protocol    string
	Target      string
	Access      protocol.AccessMode
	Allowed     map[string]struct{}
	Description string
	UpdatedAt   time.Time
}

// Device 是运行时的设备状态。
type Device struct {
	ID             string
	Name           string
	Token          string
	Online         bool
	Session        *session.Session
	LastSeen       time.Time
	Services       map[string]*Service
	MaxServices    int
	CanPublish     bool
	AllowedOwners  map[string]struct{}
	AllowAllOwners bool
	// Auto 表示该设备是握手时自动登记（非配置文件列出），热重载时保留。
	Auto bool
}

// Registry 是内存注册表。
type Registry struct {
	mu       sync.RWMutex
	devices  map[string]*Device
	services map[string]*Service
}

// New 根据服务端配置创建设备种子。
func New(devices []config.ServerDevice, defaultMaxServices int) *Registry {
	r := &Registry{
		devices:  make(map[string]*Device, len(devices)),
		services: make(map[string]*Service),
	}
	for _, d := range devices {
		dev := newDeviceState(d, defaultMaxServices)
		r.devices[dev.ID] = dev
	}
	return r
}

func newDeviceState(d config.ServerDevice, defaultMaxServices int) *Device {
	dev := &Device{
		ID:            d.ID,
		Name:          d.Name,
		Token:         d.Token,
		Services:      make(map[string]*Service),
		MaxServices:   d.Permissions.MaxServices,
		CanPublish:    d.Permissions.CanPublish(),
		AllowedOwners: make(map[string]struct{}),
	}
	if dev.MaxServices <= 0 {
		dev.MaxServices = defaultMaxServices
	}
	for _, owner := range d.Permissions.AllowedOwners {
		if owner == "*" {
			dev.AllowAllOwners = true
			continue
		}
		dev.AllowedOwners[owner] = struct{}{}
	}
	return dev
}

// ApplyDevices 用新配置更新设备身份与权限：保留在线会话和已发布服务，
// 新增设备处于离线状态，删除的设备返回其会话供调用方关闭。
func (r *Registry) ApplyDevices(devices []config.ServerDevice, defaultMaxServices int) []*session.Session {
	r.mu.Lock()
	defer r.mu.Unlock()

	next := make(map[string]*Device, len(devices))
	var removed []*session.Session
	for _, d := range devices {
		if cur, ok := r.devices[d.ID]; ok {
			cur.Name = d.Name
			cur.Token = d.Token
			cur.Auto = false
			cur.MaxServices = d.Permissions.MaxServices
			if cur.MaxServices <= 0 {
				cur.MaxServices = defaultMaxServices
			}
			cur.CanPublish = d.Permissions.CanPublish()
			cur.AllowedOwners = make(map[string]struct{})
			cur.AllowAllOwners = false
			for _, owner := range d.Permissions.AllowedOwners {
				if owner == "*" {
					cur.AllowAllOwners = true
					continue
				}
				cur.AllowedOwners[owner] = struct{}{}
			}
			next[d.ID] = cur
			continue
		}
		next[d.ID] = newDeviceState(d, defaultMaxServices)
	}

	for id, old := range r.devices {
		if _, ok := next[id]; ok {
			continue
		}
		// 握手时自动登记的设备不在配置中，热重载时保留，避免踢掉在线会话。
		if old.Auto {
			next[id] = old
			continue
		}
		for _, svc := range old.Services {
			delete(r.services, svc.ID)
		}
		if old.Session != nil {
			removed = append(removed, old.Session)
		}
	}
	r.devices = next
	return removed
}

// EnsureDevice 为未知设备创建默认身份：允许发布、允许映射所有设备。
// 用于服务端未显式列出的设备（共享密码或免凭证模式）。
func (r *Registry) EnsureDevice(id, name string, defaultMaxServices int) {
	if id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.devices[id]; ok {
		return
	}
	if name == "" {
		name = id
	}
	r.devices[id] = &Device{
		ID:             id,
		Name:           name,
		Services:       make(map[string]*Service),
		MaxServices:    defaultMaxServices,
		CanPublish:     true,
		AllowedOwners:  make(map[string]struct{}),
		AllowAllOwners: true,
		Auto:           true,
	}
}

// Lookup 返回握手所需的设备身份。
func (r *Registry) Lookup(id string) (AuthInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	if !ok {
		return AuthInfo{}, false
	}
	return AuthInfo{ID: d.ID, Name: d.Name, Token: d.Token}, true
}

// ErrTakeover 表示设备已在线且不允许接管。
var ErrTakeover = errors.New("registry: device already online")

// Bind 绑定会话；返回被替换的旧会话（由调用方关闭）。
func (r *Registry) Bind(id string, sess *session.Session, allowTakeover bool) (*session.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[id]
	if !ok {
		return nil, errors.New("registry: unknown device")
	}
	old := d.Session
	if old != nil && !allowTakeover {
		return old, ErrTakeover
	}
	d.Session = sess
	d.Online = true
	d.LastSeen = time.Now()
	return old, nil
}

// Unbind 解除会话绑定，并删除该设备的服务。仅当会话匹配时生效。
func (r *Registry) Unbind(id string, sess *session.Session) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[id]
	if !ok || d.Session != sess {
		return false
	}
	d.Session = nil
	d.Online = false
	d.LastSeen = time.Now()
	for name, svc := range d.Services {
		delete(r.services, svc.ID)
		delete(d.Services, name)
	}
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
	if !d.CanPublish {
		return nil, "", protocolErr(protocol.CodeForbidden, "publishing is disabled")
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
	access := protocol.AccessMode(p.Access)
	if access == "" {
		access = protocol.AccessPublic
	}
	switch access {
	case protocol.AccessPublic, protocol.AccessPrivate, protocol.AccessAllowlist:
	default:
		return nil, "", protocolErr(protocol.CodeBadRequest, "invalid access mode")
	}
	if len(p.AllowedDevices) > 64 {
		return nil, "", protocolErr(protocol.CodeLimitExceeded, "too many allowed devices")
	}
	if access == protocol.AccessAllowlist && len(p.AllowedDevices) == 0 {
		return nil, "", protocolErr(protocol.CodeBadRequest, "allowlist requires allowed_devices")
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
	svc.Access = access
	svc.Description = p.Description
	svc.UpdatedAt = time.Now()
	svc.Allowed = make(map[string]struct{}, len(p.AllowedDevices))
	for _, allowed := range p.AllowedDevices {
		svc.Allowed[allowed] = struct{}{}
	}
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

// ServiceByName 按设备与服务名查询。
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

// CanAccess 判断请求者能否访问该服务。
func (r *Registry) CanAccess(requester string, svc *Service) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.canAccessLocked(requester, svc)
}

func (r *Registry) canAccessLocked(requester string, svc *Service) bool {
	if svc.DeviceID == requester {
		return true
	}
	rd, ok := r.devices[requester]
	if !ok {
		return false
	}
	if !rd.AllowAllOwners {
		if _, ok := rd.AllowedOwners[svc.DeviceID]; !ok {
			return false
		}
	}
	switch svc.Access {
	case protocol.AccessPublic:
		return true
	case protocol.AccessPrivate:
		return false
	case protocol.AccessAllowlist:
		_, ok := svc.Allowed[requester]
		return ok
	default:
		return false
	}
}

// ListServices 返回请求者可见的服务，按 Service ID 稳定排序。
func (r *Registry) ListServices(requester string, includeSelf bool) []protocol.ServiceInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]protocol.ServiceInfo, 0, len(r.services))
	for _, svc := range r.services {
		if !includeSelf && svc.DeviceID == requester {
			continue
		}
		if !r.canAccessLocked(requester, svc) {
			continue
		}
		d := r.devices[svc.DeviceID]
		info := protocol.ServiceInfo{
			ServiceID:   svc.ID,
			DeviceID:    svc.DeviceID,
			Name:        svc.Name,
			Protocol:    "tcp",
			Description: svc.Description,
			Access:      string(svc.Access),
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
