package protocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// ErrorCode 是控制面与流级错误码。
type ErrorCode int

const (
	CodeOK ErrorCode = iota
	CodeBadRequest
	CodeUnauthorized
	CodeForbidden
	CodeNotFound
	CodeConflict
	CodeOffline
	CodeLimitExceeded
	CodeTimeout
	CodeProtocolError
	CodeInternal
	CodeUnsupportedVersion
	CodeRateLimited
)

var codeNames = map[ErrorCode]string{
	CodeOK:                 "OK",
	CodeBadRequest:         "BAD_REQUEST",
	CodeUnauthorized:       "UNAUTHORIZED",
	CodeForbidden:          "FORBIDDEN",
	CodeNotFound:           "NOT_FOUND",
	CodeConflict:           "CONFLICT",
	CodeOffline:            "OFFLINE",
	CodeLimitExceeded:      "LIMIT_EXCEEDED",
	CodeTimeout:            "TIMEOUT",
	CodeProtocolError:      "PROTOCOL_ERROR",
	CodeInternal:           "INTERNAL",
	CodeUnsupportedVersion: "UNSUPPORTED_VERSION",
	CodeRateLimited:        "RATE_LIMITED",
}

// Name 返回错误码名称。
func (c ErrorCode) Name() string {
	if s, ok := codeNames[c]; ok {
		return s
	}
	return "UNKNOWN"
}

// AccessMode 是服务的访问策略。
type AccessMode string

const (
	AccessPublic    AccessMode = "public"
	AccessAllowlist AccessMode = "allowlist"
	AccessPrivate   AccessMode = "private"
)

// SubProtocol 是 WebSocket 子协议名。
const SubProtocol = "netrelay.v1"

// Register 是客户端连接后的第一条控制消息。
type Register struct {
	Proto         int      `json:"proto"`
	MinProto      int      `json:"min_proto"`
	DeviceID      string   `json:"device_id"`
	DeviceName    string   `json:"device_name,omitempty"`
	ClientVersion string   `json:"client_version,omitempty"`
	Capabilities  []string `json:"capabilities,omitempty"`
}

// Challenge 是服务端下发的认证挑战。
type Challenge struct {
	ReqID uint64 `json:"req_id"`
	Nonce string `json:"nonce"`
	TS    int64  `json:"ts"`
	Exp   int64  `json:"exp"`
	Alg   string `json:"alg"`
}

// Auth 是客户端提交的认证证明。
type Auth struct {
	ReqID    uint64 `json:"req_id"`
	DeviceID string `json:"device_id"`
	Nonce    string `json:"nonce"`
	Proof    string `json:"proof"`
}

// Limits 是服务端下发给客户端的会话限制。
type Limits struct {
	MaxFrameBytes          int `json:"max_frame_bytes"`
	MaxControlBytes        int `json:"max_control_bytes"`
	StreamWindowBytes      int `json:"stream_window_bytes"`
	WindowUpdateThreshold  int `json:"window_update_threshold_bytes"`
	MaxStreams             int `json:"max_streams"`
	MaxStreamsGlobal       int `json:"max_streams_global"`
	IdleStreamTimeoutMS    int `json:"idle_stream_timeout_ms"`
	OpenTimeoutMS          int `json:"open_timeout_ms"`
	MaxServices            int `json:"max_services"`
	HeartbeatIntervalMS    int `json:"heartbeat_interval_ms"`
	SessionWriteQueueBytes int `json:"session_write_queue_bytes"`
}

// DefaultLimits 返回保守的默认限制。
func DefaultLimits() Limits {
	return Limits{
		MaxFrameBytes:          MaxDataPayload,
		MaxControlBytes:        MaxControlPayload,
		StreamWindowBytes:      256 * 1024,
		WindowUpdateThreshold:  64 * 1024,
		MaxStreams:             64,
		MaxStreamsGlobal:       1024,
		IdleStreamTimeoutMS:    300000,
		OpenTimeoutMS:          10000,
		MaxServices:            32,
		HeartbeatIntervalMS:    20000,
		SessionWriteQueueBytes: 4 * 1024 * 1024,
	}
}

// AuthOK 是认证成功后的会话参数。
type AuthOK struct {
	DeviceID            string `json:"device_id"`
	DeviceName          string `json:"device_name"`
	SessionID           string `json:"session_id"`
	Proto               int    `json:"proto"`
	ServerTime          int64  `json:"server_time"`
	HeartbeatIntervalMS int    `json:"heartbeat_interval_ms"`
	Limits              Limits `json:"limits"`
}

// Error 是控制面错误。
type Error struct {
	ReqID    uint64 `json:"req_id,omitempty"`
	Code     int    `json:"code"`
	Message  string `json:"message,omitempty"`
	Fatal    bool   `json:"fatal,omitempty"`
	StreamID uint32 `json:"stream_id,omitempty"`
}

// Goodbye 表示优雅关闭。
type Goodbye struct {
	Code         int    `json:"code"`
	Reason       string `json:"reason"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`
	Message      string `json:"message,omitempty"`
}

// Heartbeat 是应用层心跳。
type Heartbeat struct {
	Seq uint64 `json:"seq"`
	TS  int64  `json:"ts"`
}

// HeartbeatAck 是心跳回应。
type HeartbeatAck struct {
	Seq        uint64 `json:"seq"`
	ServerTime int64  `json:"server_time"`
	LastSeenMS int64  `json:"last_seen_ms"`
}

// DeviceInfo 是设备列表中的一项。
type DeviceInfo struct {
	DeviceID          string `json:"device_id"`
	DeviceName        string `json:"device_name"`
	Online            bool   `json:"online"`
	LastSeen          int64  `json:"last_seen"`
	PublishedServices int    `json:"published_services"`
	ClientVersion     string `json:"client_version,omitempty"`
}

// DeviceList 请求设备列表。
type DeviceList struct {
	ReqID  uint64 `json:"req_id"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// DeviceListResult 返回设备列表。
type DeviceListResult struct {
	ReqID      uint64       `json:"req_id"`
	Devices    []DeviceInfo `json:"devices"`
	NextOffset *int         `json:"next_offset"`
}

// ServicePublish 发布或更新服务。
type ServicePublish struct {
	ReqID          uint64   `json:"req_id"`
	ServiceID      string   `json:"service_id,omitempty"`
	Name           string   `json:"name"`
	Protocol       string   `json:"protocol,omitempty"`
	Target         string   `json:"target"`
	Access         string   `json:"access"`
	AllowedDevices []string `json:"allowed_devices,omitempty"`
	Description    string   `json:"description,omitempty"`
}

// ServicePublishOK 是发布结果。
type ServicePublishOK struct {
	ReqID     uint64 `json:"req_id"`
	ServiceID string `json:"service_id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	UpdatedAt int64  `json:"updated_at"`
}

// ServiceUnpublish 撤销服务。
type ServiceUnpublish struct {
	ReqID     uint64 `json:"req_id"`
	ServiceID string `json:"service_id"`
}

// ServiceUnpublishOK 是撤销结果。
type ServiceUnpublishOK struct {
	ReqID     uint64 `json:"req_id"`
	ServiceID string `json:"service_id"`
	State     string `json:"state"`
}

// ServiceList 查询可访问服务。
type ServiceList struct {
	ReqID       uint64 `json:"req_id"`
	Offset      int    `json:"offset"`
	Limit       int    `json:"limit"`
	IncludeSelf bool   `json:"include_self"`
}

// ServiceInfo 是服务列表中的一项。
type ServiceInfo struct {
	ServiceID   string `json:"service_id"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Description string `json:"description,omitempty"`
	Access      string `json:"access"`
	Online      bool   `json:"online"`
	UpdatedAt   int64  `json:"updated_at"`
}

// ServiceListResult 返回服务列表。
type ServiceListResult struct {
	ReqID      uint64        `json:"req_id"`
	Services   []ServiceInfo `json:"services"`
	NextOffset *int          `json:"next_offset,omitempty"`
}

// ServiceEvent 是服务变更事件。
type ServiceEvent struct {
	Event   string       `json:"event"`
	Service *ServiceInfo `json:"service,omitempty"`
}

// OpenStream 请求建立逻辑流。
type OpenStream struct {
	ServiceID        string `json:"service_id"`
	MappingID        string `json:"mapping_id,omitempty"`
	ReqID            uint64 `json:"req_id,omitempty"`
	OriginDeviceID   string `json:"origin_device_id,omitempty"`
	OriginDeviceName string `json:"origin_device_name,omitempty"`
	OriginStreamID   uint32 `json:"origin_stream_id,omitempty"`
	ServiceName      string `json:"service_name,omitempty"`
	OpenedAt         int64  `json:"opened_at,omitempty"`
}

// StreamAccept 接受流。
type StreamAccept struct {
	Code int `json:"code"`
}

// StreamReject 拒绝流。
type StreamReject struct {
	Code    int    `json:"code"`
	Message string `json:"message,omitempty"`
}

// Stats 请求统计。
type Stats struct {
	ReqID uint64 `json:"req_id"`
}

// StatsResult 返回统计。
type StatsResult struct {
	ReqID          uint64 `json:"req_id"`
	DeviceID       string `json:"device_id"`
	UptimeMS       int64  `json:"uptime_ms"`
	StreamsOpen    int    `json:"streams_open"`
	StreamsTotal   uint64 `json:"streams_total"`
	BytesUp        uint64 `json:"bytes_up"`
	BytesDown      uint64 `json:"bytes_down"`
	StreamRejects  uint64 `json:"stream_rejects"`
	ReconnectCount uint64 `json:"reconnect_count"`
}

// ServiceID 计算确定性的 Service ID。
func ServiceID(deviceID, serviceName string) string {
	sum := sha256.Sum256([]byte(deviceID + "\n" + serviceName))
	return "svc_" + hex.EncodeToString(sum[:])[:20]
}
