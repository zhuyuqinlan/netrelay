// Package handshake 实现 WebSocket 升级后的 REGISTER/CHALLENGE/AUTH/AUTH_OK 握手。
package handshake

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/auth"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/wsconn"
)

// Error 是带错误码的握手失败。
type Error struct {
	Code    protocol.ErrorCode
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("handshake: %s: %s", e.Code.Name(), e.Message) }

// ServerConfig 是服务端握手参数。
type ServerConfig struct {
	AuthTimeout       time.Duration
	ChallengeTTL      time.Duration
	HeartbeatInterval time.Duration
	Limits            protocol.Limits
	// Password 是服务端配置的共享密码；为空表示不校验凭证。
	Password string
	Logger   *slog.Logger
}

// Result 是握手结果。
type Result struct {
	DeviceID    string
	DeviceName  string
	SessionID   string
	Proto       int
	Limits      protocol.Limits
	ChallengeTS int64
}

const writeTimeout = 10 * time.Second

// watchCancel 在 ctx 取消时关闭连接，确保进行中的握手能被及时中止。
// 返回的 stop 必须调用，以保证监听协程在握手结束后退出。
func watchCancel(ctx context.Context, c *wsconn.Conn) (stop func()) {
	if ctx == nil || ctx.Done() == nil {
		return func() {}
	}
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
			_ = c.Close()
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-exited
	}
}

func writeControl(c *wsconn.Conn, t protocol.Type, v any) error {
	_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
	return c.WriteControlFrame(t, v)
}

func reject(c *wsconn.Conn, code protocol.ErrorCode, msg string) error {
	_ = writeControl(c, protocol.TypeError, protocol.Error{
		Code:    int(code),
		Message: msg,
		Fatal:   true,
	})
	return &Error{Code: code, Message: msg}
}

// Server 在已升级的连接上执行服务端握手。
func Server(ctx context.Context, c *wsconn.Conn, cfg ServerConfig) (*Result, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.AuthTimeout <= 0 {
		cfg.AuthTimeout = 10 * time.Second
	}
	if cfg.ChallengeTTL <= 0 {
		cfg.ChallengeTTL = 30 * time.Second
	}
	stop := watchCancel(ctx, c)
	defer stop()

	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	f, err := c.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("handshake: read register: %w", err)
	}
	if f.Type != protocol.TypeRegister {
		return nil, reject(c, protocol.CodeBadRequest, "expected REGISTER")
	}
	var reg protocol.Register
	if err := protocol.DecodeControl(f, &reg); err != nil {
		return nil, reject(c, protocol.CodeBadRequest, "invalid REGISTER")
	}
	if reg.Proto < 1 || reg.MinProto > int(protocol.Version) {
		return nil, reject(c, protocol.CodeUnsupportedVersion, "no common protocol version")
	}
	deviceName := strings.TrimSpace(reg.DeviceName)
	if deviceName == "" {
		return nil, reject(c, protocol.CodeBadRequest, "device_name is required")
	}
	deviceID, err := auth.GenerateDeviceID()
	if err != nil {
		return nil, reject(c, protocol.CodeInternal, "cannot generate device id")
	}
	secret := cfg.Password

	nonce, err := auth.GenerateNonce()
	if err != nil {
		return nil, reject(c, protocol.CodeInternal, "cannot generate nonce")
	}
	ts := time.Now().Unix()
	exp := ts + int64(cfg.ChallengeTTL/time.Second)
	if err := writeControl(c, protocol.TypeChallenge, protocol.Challenge{
		DeviceID: deviceID,
		Nonce:    nonce,
		TS:       ts,
		Exp:      exp,
		Alg:      "HMAC-SHA256",
	}); err != nil {
		return nil, fmt.Errorf("handshake: write challenge: %w", err)
	}

	_ = c.SetReadDeadline(time.Now().Add(cfg.AuthTimeout))
	f, err = c.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("handshake: read auth: %w", err)
	}
	if f.Type != protocol.TypeAuth {
		return nil, reject(c, protocol.CodeBadRequest, "expected AUTH")
	}
	var a protocol.Auth
	if err := protocol.DecodeControl(f, &a); err != nil {
		return nil, reject(c, protocol.CodeBadRequest, "invalid AUTH")
	}
	if a.DeviceID != deviceID || a.Nonce != nonce || time.Now().Unix() > exp {
		cfg.Logger.Warn("auth: challenge mismatch", "device_id", deviceID)
		return nil, reject(c, protocol.CodeUnauthorized, "authentication failed")
	}
	if secret != "" && !auth.Verify(secret, deviceID, nonce, a.Proof, ts) {
		cfg.Logger.Warn("auth: invalid proof", "device_id", deviceID)
		return nil, reject(c, protocol.CodeUnauthorized, "authentication failed")
	}

	sessionID, err := auth.GenerateSessionID()
	if err != nil {
		return nil, reject(c, protocol.CodeInternal, "cannot generate session id")
	}
	hb := cfg.HeartbeatInterval
	if hb <= 0 {
		hb = 20 * time.Second
	}
	ack := protocol.AuthOK{
		DeviceID:            deviceID,
		DeviceName:          deviceName,
		SessionID:           sessionID,
		Proto:               int(protocol.Version),
		ServerTime:          time.Now().Unix(),
		HeartbeatIntervalMS: int(hb / time.Millisecond),
		Limits:              cfg.Limits,
	}
	if err := writeControl(c, protocol.TypeAuthOK, ack); err != nil {
		return nil, fmt.Errorf("handshake: write auth_ok: %w", err)
	}
	_ = c.SetReadDeadline(time.Time{})
	_ = c.SetWriteDeadline(time.Time{})
	return &Result{
		DeviceID:    deviceID,
		DeviceName:  deviceName,
		SessionID:   sessionID,
		Proto:       int(protocol.Version),
		Limits:      cfg.Limits,
		ChallengeTS: ts,
	}, nil
}

// ClientConfig 是客户端握手参数。设备 ID 由服务端分配。
type ClientConfig struct {
	DeviceName    string
	Password      string
	ClientVersion string
	Timeout       time.Duration
}

// Client 在已升级的连接上执行客户端握手。
func Client(ctx context.Context, c *wsconn.Conn, cfg ClientConfig) (*Result, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	stop := watchCancel(ctx, c)
	defer stop()
	if err := writeControl(c, protocol.TypeRegister, protocol.Register{
		Proto:         int(protocol.Version),
		MinProto:      int(protocol.Version),
		DeviceName:    cfg.DeviceName,
		ClientVersion: cfg.ClientVersion,
		Capabilities:  []string{"tcp", "publish", "mapping", "stats", "half-close"},
	}); err != nil {
		return nil, fmt.Errorf("handshake: write register: %w", err)
	}

	_ = c.SetReadDeadline(time.Now().Add(cfg.Timeout))
	f, err := c.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("handshake: read challenge: %w", err)
	}
	if f.Type == protocol.TypeError {
		var e protocol.Error
		_ = protocol.DecodeControl(f, &e)
		return nil, &Error{Code: protocol.ErrorCode(e.Code), Message: e.Message}
	}
	if f.Type != protocol.TypeChallenge {
		return nil, fmt.Errorf("handshake: expected CHALLENGE, got 0x%02x", uint8(f.Type))
	}
	var ch protocol.Challenge
	if err := protocol.DecodeControl(f, &ch); err != nil {
		return nil, fmt.Errorf("handshake: invalid CHALLENGE: %w", err)
	}
	if ch.DeviceID == "" {
		return nil, errors.New("handshake: server did not assign a device id")
	}
	proof := auth.Proof(cfg.Password, ch.DeviceID, ch.Nonce, ch.TS)
	if err := writeControl(c, protocol.TypeAuth, protocol.Auth{
		DeviceID: ch.DeviceID,
		Nonce:    ch.Nonce,
		Proof:    proof,
	}); err != nil {
		return nil, fmt.Errorf("handshake: write auth: %w", err)
	}

	_ = c.SetReadDeadline(time.Now().Add(cfg.Timeout))
	f, err = c.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("handshake: read auth_ok: %w", err)
	}
	if f.Type == protocol.TypeError {
		var e protocol.Error
		_ = protocol.DecodeControl(f, &e)
		return nil, &Error{Code: protocol.ErrorCode(e.Code), Message: e.Message}
	}
	if f.Type != protocol.TypeAuthOK {
		return nil, fmt.Errorf("handshake: expected AUTH_OK, got 0x%02x", uint8(f.Type))
	}
	var ack protocol.AuthOK
	if err := protocol.DecodeControl(f, &ack); err != nil {
		return nil, fmt.Errorf("handshake: invalid AUTH_OK: %w", err)
	}
	if ack.DeviceID != ch.DeviceID {
		return nil, errors.New("handshake: server returned a different device id")
	}
	if ack.Limits.StreamWindowBytes <= 0 {
		ack.Limits = protocol.DefaultLimits()
	}
	_ = c.SetReadDeadline(time.Time{})
	_ = c.SetWriteDeadline(time.Time{})
	return &Result{
		DeviceID:   ack.DeviceID,
		DeviceName: ack.DeviceName,
		SessionID:  ack.SessionID,
		Proto:      ack.Proto,
		Limits:     ack.Limits,
	}, nil
}
