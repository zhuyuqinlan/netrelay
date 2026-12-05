// Package wsconn 把 gorilla/websocket 连接适配为消息连接与帧读写。
package wsconn

import (
	"errors"
	"fmt"
	"time"

	"github.com/gorilla/websocket"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

// Conn 包装 *websocket.Conn。
type Conn struct {
	ws *websocket.Conn
}

// Wrap 包装一个 WebSocket 连接。
func Wrap(c *websocket.Conn) *Conn {
	return &Conn{ws: c}
}

// Raw 返回底层连接。
func (c *Conn) Raw() *websocket.Conn { return c.ws }

// SetReadLimit 设置单条消息上限。
func (c *Conn) SetReadLimit(n int64) { c.ws.SetReadLimit(n) }

// ReadMessage 读取一条 BinaryMessage。
func (c *Conn) ReadMessage() ([]byte, error) {
	mt, p, err := c.ws.ReadMessage()
	if err != nil {
		return nil, err
	}
	if mt != websocket.BinaryMessage {
		return nil, fmt.Errorf("wsconn: unexpected message type %d", mt)
	}
	return p, nil
}

// WriteMessage 写一条 BinaryMessage。
func (c *Conn) WriteMessage(p []byte) error {
	return c.ws.WriteMessage(websocket.BinaryMessage, p)
}

// SetReadDeadline 设置读截止时间。
func (c *Conn) SetReadDeadline(t time.Time) error { return c.ws.SetReadDeadline(t) }

// SetWriteDeadline 设置写截止时间。
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.ws.SetWriteDeadline(t) }

// Close 关闭连接。
func (c *Conn) Close() error { return c.ws.Close() }

// ReadFrame 读取恰好一个帧，用于握手阶段。
func (c *Conn) ReadFrame() (protocol.Frame, error) {
	msg, err := c.ReadMessage()
	if err != nil {
		return protocol.Frame{}, err
	}
	frames, err := protocol.DecodeFrames(msg)
	if err != nil {
		return protocol.Frame{}, err
	}
	if len(frames) != 1 {
		return protocol.Frame{}, errors.New("wsconn: handshake message must contain exactly one frame")
	}
	return frames[0], nil
}

// WriteFrame 写入一个帧。
func (c *Conn) WriteFrame(f protocol.Frame) error {
	b, err := protocol.EncodeFrame(f)
	if err != nil {
		return err
	}
	return c.WriteMessage(b)
}

// WriteControlFrame 写入一个控制帧。
func (c *Conn) WriteControlFrame(t protocol.Type, v any) error {
	f, err := protocol.Control(t, v)
	if err != nil {
		return err
	}
	return c.WriteFrame(f)
}
