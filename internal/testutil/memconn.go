// Package testutil 提供内存传输等测试辅助。
package testutil

import (
	"errors"
	"sync"
	"time"
)

// MemPair 返回一对内存消息连接。
func MemPair() (*MemConn, *MemConn) {
	a := &MemConn{rx: make(chan []byte, 256), done: make(chan struct{})}
	b := &MemConn{rx: make(chan []byte, 256), done: make(chan struct{})}
	a.peer = b
	b.peer = a
	return a, b
}

// MemConn 是 session.MessageConn 的内存实现。
type MemConn struct {
	rx   chan []byte
	peer *MemConn
	done chan struct{}
	once sync.Once
}

// ReadMessage 读取一条消息。
func (c *MemConn) ReadMessage() ([]byte, error) {
	select {
	case b := <-c.rx:
		return b, nil
	case <-c.done:
		return nil, errors.New("memconn: closed")
	}
}

// WriteMessage 写入一条消息。
func (c *MemConn) WriteMessage(b []byte) error {
	cp := make([]byte, len(b))
	copy(cp, b)
	select {
	case c.peer.rx <- cp:
		return nil
	case <-c.done:
		return errors.New("memconn: closed")
	case <-c.peer.done:
		return errors.New("memconn: peer closed")
	}
}

// SetReadDeadline 是空实现。
func (c *MemConn) SetReadDeadline(time.Time) error { return nil }

// SetWriteDeadline 是空实现。
func (c *MemConn) SetWriteDeadline(time.Time) error { return nil }

// Close 关闭连接；对端会立即感知读结束，模拟真实连接关闭。
func (c *MemConn) Close() error {
	c.once.Do(func() { close(c.done) })
	if c.peer != nil {
		c.peer.once.Do(func() { close(c.peer.done) })
	}
	return nil
}
