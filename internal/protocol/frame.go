// Package protocol 定义 NetRelay 的二进制帧格式与控制消息。
//
// 本包不进行任何网络 I/O，便于单元测试与 fuzz。
package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// Version 是当前帧协议版本。
	Version uint8 = 1

	// HeaderSize 是固定帧头长度。
	HeaderSize = 12

	// MaxDataPayload 是单个 DATA 帧的最大负载。
	MaxDataPayload = 32 * 1024

	// MaxControlPayload 是控制消息 JSON 的最大长度。
	MaxControlPayload = 64 * 1024

	// MaxMessageSize 是单条 WebSocket 消息的最大长度。
	MaxMessageSize = 1 << 20
)

// Type 是帧类型。
type Type uint8

const (
	// 控制帧：stream_id 必须为 0。
	TypeRegister       Type = 0x01
	TypeChallenge      Type = 0x02
	TypeAuth           Type = 0x03
	TypeAuthOK         Type = 0x04
	TypeHeartbeat      Type = 0x05
	TypeHeartbeatAck   Type = 0x06
	TypeError          Type = 0x07
	TypeGoodbye        Type = 0x08
	TypeStats          Type = 0x09
	TypeStatsResult    Type = 0x0A
	TypeDeviceList     Type = 0x10
	TypeDeviceListRes  Type = 0x11
	TypeDeviceEvent    Type = 0x12
	TypeServicePublish Type = 0x13
	TypePublishOK      Type = 0x14
	TypeServiceRemove  Type = 0x15
	TypeRemoveOK       Type = 0x16
	TypeServiceList    Type = 0x17
	TypeServiceListRes Type = 0x18
	TypeServiceEvent   Type = 0x19

	// 流帧：stream_id 必须非 0。
	TypeOpenStream   Type = 0x20
	TypeStreamAccept Type = 0x21
	TypeStreamReject Type = 0x22
	TypeData         Type = 0x23
	TypeCloseStream  Type = 0x24
	TypeWindowUpdate Type = 0x25
)

// IsControl 报告该类型是否为控制帧。
func (t Type) IsControl() bool { return t >= 0x01 && t < 0x20 }

// IsStream 报告该类型是否为流帧。
func (t Type) IsStream() bool { return t >= 0x20 && t < 0x30 }

// Flags 是帧标志位。
type Flags uint16

const (
	// FlagFIN 表示本端不再发送 DATA，但仍可接收。
	FlagFIN Flags = 0x0001

	// FlagRST 表示立即中止双向流。
	FlagRST Flags = 0x0002
)

// Frame 是一个完整的协议帧。
type Frame struct {
	Type     Type
	Flags    Flags
	StreamID uint32
	Payload  []byte
}

// Validate 校验帧的静态合法性。
func (f Frame) Validate() error {
	if !f.Type.IsControl() && !f.Type.IsStream() {
		return fmt.Errorf("protocol: unknown frame type 0x%02x", uint8(f.Type))
	}
	if f.Type.IsControl() {
		if f.StreamID != 0 {
			return fmt.Errorf("protocol: control frame type 0x%02x must use stream_id 0", uint8(f.Type))
		}
		if len(f.Payload) > MaxControlPayload {
			return fmt.Errorf("protocol: control payload too large: %d", len(f.Payload))
		}
	}
	if f.Type.IsStream() {
		if f.StreamID == 0 {
			return fmt.Errorf("protocol: stream frame type 0x%02x must use non-zero stream_id", uint8(f.Type))
		}
		switch f.Type {
		case TypeData:
			if len(f.Payload) == 0 {
				return errors.New("protocol: empty DATA frame")
			}
			if len(f.Payload) > MaxDataPayload {
				return fmt.Errorf("protocol: DATA payload too large: %d", len(f.Payload))
			}
		case TypeCloseStream:
			if len(f.Payload) != 0 {
				return errors.New("protocol: CLOSE_STREAM payload must be empty")
			}
			if f.Flags != FlagFIN && f.Flags != FlagRST {
				return fmt.Errorf("protocol: CLOSE_STREAM requires exactly one of FIN/RST, got %#x", uint16(f.Flags))
			}
		case TypeWindowUpdate:
			if len(f.Payload) != 4 {
				return fmt.Errorf("protocol: WINDOW_UPDATE payload must be 4 bytes, got %d", len(f.Payload))
			}
		default:
			if len(f.Payload) > MaxControlPayload {
				return fmt.Errorf("protocol: stream payload too large: %d", len(f.Payload))
			}
		}
	}
	if f.Type != TypeCloseStream && f.Flags != 0 {
		return fmt.Errorf("protocol: flags are only valid on CLOSE_STREAM, got %#x", uint16(f.Flags))
	}
	return nil
}

// AppendFrame 把帧编码后追加到 dst。
func AppendFrame(dst []byte, f Frame) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	var hdr [HeaderSize]byte
	hdr[0] = Version
	hdr[1] = byte(f.Type)
	binary.BigEndian.PutUint16(hdr[2:4], uint16(f.Flags))
	binary.BigEndian.PutUint32(hdr[4:8], f.StreamID)
	binary.BigEndian.PutUint32(hdr[8:12], uint32(len(f.Payload)))
	dst = append(dst, hdr[:]...)
	dst = append(dst, f.Payload...)
	return dst, nil
}

// EncodeFrame 编码单个帧。
func EncodeFrame(f Frame) ([]byte, error) { return AppendFrame(nil, f) }

// DecodeFrames 解析一条 WebSocket 消息中的全部完整帧。
func DecodeFrames(msg []byte) ([]Frame, error) {
	if len(msg) == 0 {
		return nil, errors.New("protocol: empty WebSocket message")
	}
	if len(msg) > MaxMessageSize {
		return nil, fmt.Errorf("protocol: message too large: %d", len(msg))
	}
	frames := make([]Frame, 0, 1)
	for len(msg) > 0 {
		if len(msg) < HeaderSize {
			return nil, fmt.Errorf("protocol: truncated frame header: %d bytes", len(msg))
		}
		if msg[0] != Version {
			return nil, fmt.Errorf("protocol: unsupported frame version %d", msg[0])
		}
		f := Frame{
			Type:     Type(msg[1]),
			Flags:    Flags(binary.BigEndian.Uint16(msg[2:4])),
			StreamID: binary.BigEndian.Uint32(msg[4:8]),
		}
		plen := int(binary.BigEndian.Uint32(msg[8:12]))
		if plen > MaxMessageSize || plen > len(msg)-HeaderSize {
			return nil, fmt.Errorf("protocol: invalid payload length %d (remaining %d)", plen, len(msg)-HeaderSize)
		}
		f.Payload = msg[HeaderSize : HeaderSize+plen]
		if err := f.Validate(); err != nil {
			return nil, err
		}
		frames = append(frames, f)
		msg = msg[HeaderSize+plen:]
	}
	return frames, nil
}

// Control 把 JSON 对象编码为控制帧。
func Control(t Type, v any) (Frame, error) {
	if !t.IsControl() {
		return Frame{}, fmt.Errorf("protocol: type 0x%02x is not a control frame", uint8(t))
	}
	b, err := json.Marshal(v)
	if err != nil {
		return Frame{}, err
	}
	if len(b) > MaxControlPayload {
		return Frame{}, fmt.Errorf("protocol: control payload too large: %d", len(b))
	}
	return Frame{Type: t, Payload: b}, nil
}

// DecodeControl 把控制帧负载解析到 v。
func DecodeControl(f Frame, v any) error {
	if !f.Type.IsControl() {
		return fmt.Errorf("protocol: type 0x%02x is not a control frame", uint8(f.Type))
	}
	return json.Unmarshal(f.Payload, v)
}

// JSONFrame 把 JSON 对象编码为指定类型的帧（控制帧或流帧）。
func JSONFrame(t Type, streamID uint32, v any) (Frame, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return Frame{}, err
	}
	if len(b) > MaxControlPayload {
		return Frame{}, fmt.Errorf("protocol: JSON payload too large: %d", len(b))
	}
	return Frame{Type: t, StreamID: streamID, Payload: b}, nil
}

// DecodeJSON 把任意帧的 JSON 负载解析到 v。
func DecodeJSON(f Frame, v any) error {
	return json.Unmarshal(f.Payload, v)
}

// DecodePayload 解析裸 JSON 负载。
func DecodePayload(payload []byte, v any) error {
	return json.Unmarshal(payload, v)
}

// WindowUpdatePayload 编码一个窗口增量。
func WindowUpdatePayload(credit uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], credit)
	return b[:]
}

// DecodeWindowUpdate 解码窗口增量。
func DecodeWindowUpdate(p []byte) (uint32, error) {
	if len(p) != 4 {
		return 0, fmt.Errorf("protocol: WINDOW_UPDATE payload must be 4 bytes, got %d", len(p))
	}
	return binary.BigEndian.Uint32(p), nil
}
