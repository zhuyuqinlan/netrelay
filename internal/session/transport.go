// Package session 实现一条 WebSocket 连接上的多路复用会话。
package session

import (
	"time"
)

// MessageConn 是会话依赖的最小传输接口。
// 生产环境由 internal/wsconn 包装 *websocket.Conn，测试可用内存实现。
type MessageConn interface {
	ReadMessage() ([]byte, error)
	WriteMessage([]byte) error
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	Close() error
}

// Side 表示会话的哪一端。
type Side int

const (
	ClientSide Side = iota
	ServerSide
)

func (s Side) String() string {
	if s == ServerSide {
		return "server"
	}
	return "client"
}
