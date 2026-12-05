package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

var (
	// ErrClosed 表示会话已关闭。
	ErrClosed = errors.New("session: closed")
	// ErrReset 表示流被 RST。
	ErrReset = errors.New("session: stream reset")
	// ErrProtocol 表示对端违反协议。
	ErrProtocol = errors.New("session: protocol error")
	// ErrTimeout 表示操作超时。
	ErrTimeout = errors.New("session: timeout")
	// ErrQueueFull 表示发送队列或接收队列超出预算。
	ErrQueueFull = errors.New("session: queue full")
	// ErrLimit 表示流数超出限制。
	ErrLimit = errors.New("session: stream limit reached")
)

// Config 是会话参数。
type Config struct {
	Side             Side
	DeviceID         string
	SessionID        string
	Remote           string
	Limits           protocol.Limits
	HeartbeatTimeout time.Duration
	WriteTimeout     time.Duration
	Logger           *slog.Logger
}

// ControlHandler 处理除心跳/错误/GOODBYE 之外的控制帧。
type ControlHandler func(*Session, protocol.Type, []byte)

// OpenHandler 处理对端发起的 OPEN_STREAM。实现必须调用 Accept 或 Reject。
type OpenHandler func(*Session, *Stream, protocol.OpenStream)

// CloseHandler 在会话关闭后调用一次。
type CloseHandler func(*Session, error)

// Session 是一条连接上的多路复用会话。
type Session struct {
	cfg  Config
	conn MessageConn

	ctrlCh chan []byte
	dataCh chan []byte

	closed    chan struct{}
	closeOnce sync.Once

	errMu sync.Mutex
	err   error

	streamsMu sync.Mutex
	streams   map[uint32]*Stream
	nextID    atomic.Uint32

	onControl ControlHandler
	onOpen    OpenHandler
	onClose   CloseHandler

	startedAt time.Time
	lastRead  atomic.Int64
	lastAck   atomic.Int64

	bytesIn     atomic.Int64
	bytesOut    atomic.Int64
	streamsOpen atomic.Int64
	streamsTot  atomic.Uint64
	rejects     atomic.Uint64

	wg sync.WaitGroup

	// 发送队列字节预算，控制帧与数据帧共享上限，数据帧预留控制余量。
	queueMu    sync.Mutex
	queueCond  *sync.Cond
	queueBytes int
	queueLimit int
	dataLimit  int
}

// New 创建会话，但不会启动读写循环。
func New(conn MessageConn, cfg Config) *Session {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Limits.StreamWindowBytes <= 0 {
		cfg.Limits = protocol.DefaultLimits()
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 10 * time.Second
	}
	if cfg.Limits.SessionWriteQueueBytes <= 0 {
		cfg.Limits.SessionWriteQueueBytes = 4 * 1024 * 1024
	}
	s := &Session{
		cfg:     cfg,
		conn:    conn,
		ctrlCh:  make(chan []byte, 512),
		dataCh:  make(chan []byte, 2048),
		closed:  make(chan struct{}),
		streams: make(map[uint32]*Stream),
	}
	s.queueLimit = cfg.Limits.SessionWriteQueueBytes
	s.dataLimit = s.queueLimit - s.queueLimit/4
	if s.dataLimit < 64*1024 {
		s.dataLimit = s.queueLimit
	}
	s.queueCond = sync.NewCond(&s.queueMu)
	if cfg.Side == ClientSide {
		s.nextID.Store(1)
	} else {
		s.nextID.Store(2)
	}
	return s
}

// SetControlHandler 设置控制处理器，必须在 Start 前调用。
func (s *Session) SetControlHandler(h ControlHandler) { s.onControl = h }

// SetOpenHandler 设置入站流处理器，必须在 Start 前调用。
func (s *Session) SetOpenHandler(h OpenHandler) { s.onOpen = h }

// SetCloseHandler 设置关闭回调。
func (s *Session) SetCloseHandler(h CloseHandler) { s.onClose = h }

// ID 返回会话 ID。
func (s *Session) ID() string { return s.cfg.SessionID }

// DeviceID 返回认证后的设备 ID。
func (s *Session) DeviceID() string { return s.cfg.DeviceID }

// Remote 返回远端地址描述。
func (s *Session) Remote() string { return s.cfg.Remote }

// Side 返回会话端。
func (s *Session) Side() Side { return s.cfg.Side }

// Limits 返回会话限制。
func (s *Session) Limits() protocol.Limits { return s.cfg.Limits }

// Logger 返回会话日志器。
func (s *Session) Logger() *slog.Logger { return s.cfg.Logger }

// Start 启动读、写与心跳循环。
func (s *Session) Start() {
	now := time.Now()
	s.startedAt = now
	s.lastRead.Store(now.UnixNano())
	s.lastAck.Store(now.UnixNano())
	s.wg.Add(3)
	go s.readLoop()
	go s.writeLoop()
	go s.heartbeatLoop()
	if idle := time.Duration(s.cfg.Limits.IdleStreamTimeoutMS) * time.Millisecond; idle > 0 {
		s.wg.Add(1)
		go s.idleLoop(idle)
	}
}

// Wait 等待会话全部协程退出。
func (s *Session) Wait() { s.wg.Wait() }

// Close 关闭会话。
func (s *Session) Close() error {
	s.fail(ErrClosed)
	return nil
}

// Err 返回会话关闭原因。
func (s *Session) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Done 返回关闭通知。
func (s *Session) Done() <-chan struct{} { return s.closed }

// SendControl 发送控制帧。
func (s *Session) SendControl(t protocol.Type, v any) error {
	f, err := protocol.Control(t, v)
	if err != nil {
		return err
	}
	return s.enqueue(f)
}

// OpenStream 发起一条逻辑流并等待接受。
func (s *Session) OpenStream(ctx context.Context, payload protocol.OpenStream) (*Stream, error) {
	id, ok := s.allocStreamID()
	if !ok {
		return nil, errors.New("session: stream id exhausted")
	}
	st := newStream(s, id, s.cfg.Limits.StreamWindowBytes, s.cfg.Limits.WindowUpdateThreshold)
	st.state = stateOpening
	if !s.addStream(st) {
		if s.Err() != nil {
			return nil, ErrClosed
		}
		return nil, ErrLimit
	}
	openFrame, err := protocol.JSONFrame(protocol.TypeOpenStream, id, payload)
	if err != nil {
		st.abort(err)
		return nil, err
	}
	if err := s.enqueue(openFrame); err != nil {
		st.abort(err)
		return nil, err
	}
	select {
	case err := <-st.acceptCh:
		if err != nil {
			return nil, err
		}
		return st, nil
	case <-ctx.Done():
		st.resetWithError(ErrTimeout)
		return nil, ErrTimeout
	case <-s.closed:
		return nil, ErrClosed
	}
}

func (s *Session) allocStreamID() (uint32, bool) {
	id := s.nextID.Add(2) - 2
	if id == 0 || id > 0xFFFFFFFE {
		s.fail(errors.New("session: stream id exhausted"))
		return 0, false
	}
	return id, true
}

func (s *Session) acceptsIncomingID(id uint32) bool {
	if s.cfg.Side == ClientSide {
		return id%2 == 0
	}
	return id%2 == 1
}

func (s *Session) addStream(st *Stream) bool {
	s.streamsMu.Lock()
	defer s.streamsMu.Unlock()
	select {
	case <-s.closed:
		return false
	default:
	}
	if max := s.cfg.Limits.MaxStreams; max > 0 && s.streamsOpen.Load() >= int64(max) {
		return false
	}
	s.streams[st.id] = st
	s.streamsOpen.Add(1)
	s.streamsTot.Add(1)
	return true
}

func (s *Session) removeStream(st *Stream) {
	s.streamsMu.Lock()
	if cur, ok := s.streams[st.id]; ok && cur == st {
		delete(s.streams, st.id)
		s.streamsOpen.Add(-1)
	}
	s.streamsMu.Unlock()
}

func (s *Session) getStream(id uint32) *Stream {
	s.streamsMu.Lock()
	defer s.streamsMu.Unlock()
	return s.streams[id]
}

func (s *Session) fail(err error) {
	s.closeOnce.Do(func() {
		s.errMu.Lock()
		if s.err == nil {
			s.err = err
		}
		s.errMu.Unlock()
		close(s.closed)
		s.queueMu.Lock()
		s.queueCond.Broadcast()
		s.queueMu.Unlock()
		_ = s.conn.Close()

		s.streamsMu.Lock()
		list := make([]*Stream, 0, len(s.streams))
		for _, st := range s.streams {
			list = append(list, st)
		}
		s.streamsMu.Unlock()
		for _, st := range list {
			st.abort(err)
		}
		if s.onClose != nil {
			s.onClose(s, err)
		}
	})
}

func (s *Session) enqueue(f protocol.Frame) error {
	b, err := protocol.EncodeFrame(f)
	if err != nil {
		return err
	}
	if len(b) > protocol.MaxMessageSize {
		return fmt.Errorf("session: frame too large: %d", len(b))
	}
	// DATA 与 FIN 必须共用同一有序队列，避免 FIN 越过仍在排队的数据帧；
	// RST 属于中止语义，可以走优先控制队列。
	isData := f.Type == protocol.TypeData ||
		(f.Type == protocol.TypeCloseStream && f.Flags&protocol.FlagRST == 0)
	if !s.acquireQueue(len(b), isData) {
		select {
		case <-s.closed:
			return ErrClosed
		default:
			return ErrQueueFull
		}
	}
	sent := false
	defer func() {
		if !sent {
			s.releaseQueue(len(b))
		}
	}()

	if isData {
		select {
		case s.dataCh <- b:
			sent = true
			return nil
		case <-s.closed:
			return ErrClosed
		}
	}
	select {
	case s.ctrlCh <- b:
		sent = true
		return nil
	case <-s.closed:
		return ErrClosed
	}
}

// acquireQueue 预留队列字节，数据帧受更严格的 dataLimit 限制，
// 为控制帧保留余量；会话关闭时返回 false。
func (s *Session) acquireQueue(n int, data bool) bool {
	limit := s.queueLimit
	if data {
		limit = s.dataLimit
	}
	if n > limit {
		return false
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	for s.queueBytes+n > limit {
		select {
		case <-s.closed:
			return false
		default:
		}
		s.queueCond.Wait()
	}
	s.queueBytes += n
	return true
}

func (s *Session) releaseQueue(n int) {
	s.queueMu.Lock()
	if s.queueBytes >= n {
		s.queueBytes -= n
	} else {
		s.queueBytes = 0
	}
	s.queueCond.Broadcast()
	s.queueMu.Unlock()
}

func (s *Session) nextMessage() ([]byte, bool) {
	select {
	case b := <-s.ctrlCh:
		return b, true
	default:
	}
	select {
	case b := <-s.ctrlCh:
		return b, true
	case b := <-s.dataCh:
		return b, true
	case <-s.closed:
		return nil, false
	}
}

func (s *Session) writeLoop() {
	defer s.wg.Done()
	for {
		b, ok := s.nextMessage()
		if !ok {
			return
		}
		_ = s.conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
		if err := s.conn.WriteMessage(b); err != nil {
			s.fail(fmt.Errorf("session: write: %w", err))
			return
		}
		s.releaseQueue(len(b))
		s.bytesOut.Add(int64(len(b)))
	}
}

func (s *Session) readLoop() {
	defer s.wg.Done()
	for {
		msg, err := s.conn.ReadMessage()
		if err != nil {
			s.fail(fmt.Errorf("session: read: %w", err))
			return
		}
		s.lastRead.Store(time.Now().UnixNano())
		s.bytesIn.Add(int64(len(msg)))
		frames, err := protocol.DecodeFrames(msg)
		if err != nil {
			s.sendError(protocol.CodeProtocolError, err.Error(), true)
			s.fail(fmt.Errorf("session: decode: %w", err))
			return
		}
		for _, f := range frames {
			if f.Type.IsControl() {
				if s.handleControl(f) {
					return
				}
			} else {
				s.handleStreamFrame(f)
			}
		}
	}
}

// handleControl 返回 true 表示会话应退出。
func (s *Session) handleControl(f protocol.Frame) bool {
	switch f.Type {
	case protocol.TypeHeartbeat:
		if s.cfg.Side == ServerSide {
			var hb protocol.Heartbeat
			if err := protocol.DecodeControl(f, &hb); err == nil {
				_ = s.SendControl(protocol.TypeHeartbeatAck, protocol.HeartbeatAck{
					Seq:        hb.Seq,
					ServerTime: time.Now().Unix(),
					LastSeenMS: time.Since(time.Unix(0, s.lastRead.Load())).Milliseconds(),
				})
			}
		}
		return false
	case protocol.TypeHeartbeatAck:
		s.lastAck.Store(time.Now().UnixNano())
		return false
	case protocol.TypeGoodbye:
		var g protocol.Goodbye
		_ = protocol.DecodeControl(f, &g)
		s.cfg.Logger.Info("session: goodbye", "device", s.cfg.DeviceID, "reason", g.Reason, "message", g.Message)
		s.fail(fmt.Errorf("session: goodbye: %s", g.Reason))
		return true
	case protocol.TypeError:
		var e protocol.Error
		_ = protocol.DecodeControl(f, &e)
		if s.onControl != nil {
			s.onControl(s, f.Type, f.Payload)
		}
		if e.Fatal || protocol.ErrorCode(e.Code) == protocol.CodeProtocolError {
			s.fail(fmt.Errorf("session: peer error %s: %s", protocol.ErrorCode(e.Code).Name(), e.Message))
			return true
		}
		return false
	default:
		if s.onControl != nil {
			s.onControl(s, f.Type, f.Payload)
		}
		return false
	}
}

func (s *Session) handleStreamFrame(f protocol.Frame) {
	st := s.getStream(f.StreamID)
	if st == nil {
		if f.Type == protocol.TypeOpenStream {
			if !s.acceptsIncomingID(f.StreamID) {
				s.sendError(protocol.CodeProtocolError, "invalid stream id parity", true)
				s.fail(fmt.Errorf("session: invalid incoming stream id %d", f.StreamID))
				return
			}
			var open protocol.OpenStream
			if err := protocol.DecodeJSON(f, &open); err != nil {
				s.sendStreamReject(f.StreamID, protocol.CodeBadRequest, "invalid open payload")
				return
			}
			st = newStream(s, f.StreamID, s.cfg.Limits.StreamWindowBytes, s.cfg.Limits.WindowUpdateThreshold)
			st.state = stateOpening
			st.inbound = true
			if !s.addStream(st) {
				s.sendStreamReject(f.StreamID, protocol.CodeLimitExceeded, "stream limit reached")
				return
			}
			if s.onOpen == nil {
				st.Reject(protocol.CodeNotFound, "no open handler")
				return
			}
			handler := s.onOpen
			go func() {
				st.armOpenTimeout()
				handler(s, st, open)
			}()
			return
		}
		if f.Type != protocol.TypeCloseStream {
			s.cfg.Logger.Debug("session: frame for unknown stream", "stream", f.StreamID, "type", f.Type)
		}
		return
	}
	st.handleFrame(f)
}

func (s *Session) sendStreamReject(id uint32, code protocol.ErrorCode, msg string) {
	_ = s.enqueue(protocol.Frame{
		Type:     protocol.TypeStreamReject,
		StreamID: id,
		Payload:  mustJSON(protocol.StreamReject{Code: int(code), Message: msg}),
	})
}

func (s *Session) sendError(code protocol.ErrorCode, msg string, fatal bool) {
	_ = s.SendControl(protocol.TypeError, protocol.Error{
		Code:    int(code),
		Message: msg,
		Fatal:   fatal,
	})
}

func (s *Session) heartbeatLoop() {
	defer s.wg.Done()
	interval := time.Duration(s.cfg.Limits.HeartbeatIntervalMS) * time.Millisecond
	if interval <= 0 {
		interval = 20 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var seq uint64
	for {
		select {
		case <-ticker.C:
		case <-s.closed:
			return
		}
		now := time.Now()
		if s.cfg.Side == ServerSide {
			timeout := s.cfg.HeartbeatTimeout
			if timeout <= 0 {
				timeout = 3 * interval
			}
			last := time.Unix(0, s.lastRead.Load())
			if now.Sub(last) > timeout {
				s.fail(fmt.Errorf("session: heartbeat timeout (%s)", now.Sub(last)))
				return
			}
			continue
		}
		lastAck := time.Unix(0, s.lastAck.Load())
		if now.Sub(lastAck) > 3*interval {
			s.fail(fmt.Errorf("session: heartbeat ack timeout (%s)", now.Sub(lastAck)))
			return
		}
		seq++
		_ = s.SendControl(protocol.TypeHeartbeat, protocol.Heartbeat{Seq: seq, TS: now.Unix()})
	}
}

// idleLoop 周期性回收长时间无数据的流。
func (s *Session) idleLoop(idle time.Duration) {
	defer s.wg.Done()
	interval := idle / 4
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
		case <-s.closed:
			return
		}
		now := time.Now().UnixNano()
		for _, st := range s.snapshotStreams() {
			if st.Closed() {
				continue
			}
			st.mu.Lock()
			opening := st.state == stateOpening
			st.mu.Unlock()
			if opening {
				continue
			}
			if now-st.lastActive.Load() > int64(idle) {
				st.resetWithError(ErrTimeout)
			}
		}
	}
}

func (s *Session) snapshotStreams() []*Stream {
	s.streamsMu.Lock()
	defer s.streamsMu.Unlock()
	out := make([]*Stream, 0, len(s.streams))
	for _, st := range s.streams {
		out = append(out, st)
	}
	return out
}

// Stats 是会话统计快照。
type Stats struct {
	UptimeMS     int64
	StreamsOpen  int64
	StreamsTotal uint64
	BytesIn      int64
	BytesOut     int64
	Rejects      uint64
}

// Stats 返回统计快照。
func (s *Session) Stats() Stats {
	return Stats{
		UptimeMS:     time.Since(s.startedAt).Milliseconds(),
		StreamsOpen:  s.streamsOpen.Load(),
		StreamsTotal: s.streamsTot.Load(),
		BytesIn:      s.bytesIn.Load(),
		BytesOut:     s.bytesOut.Load(),
		Rejects:      s.rejects.Load(),
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}
