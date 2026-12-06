package session

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

// RejectError 表示对端拒绝了流。
type RejectError struct {
	Code    protocol.ErrorCode
	Message string
}

func (e *RejectError) Error() string {
	return "stream rejected: " + e.Code.Name()
}

type streamState int

const (
	stateOpening streamState = iota
	stateEstablished
	stateClosed
)

// Stream 是一条逻辑 TCP 流，实现 io.ReadWriteCloser 与 CloseWrite。
type Stream struct {
	id uint32
	s  *Session

	inbound bool
	state   streamState
	mu      sync.Mutex

	acceptCh   chan error
	acceptOnce sync.Once
	openTimer  *time.Timer

	done      chan struct{}
	finishOne sync.Once
	closed    atomic.Bool

	lastActive atomic.Int64

	// 发送方向。
	writeMu     sync.Mutex
	localClosed atomic.Bool
	sendWindow  int
	recvWindow  int
	winMu       sync.Mutex
	winCond     *sync.Cond
	initial     int
	threshold   int
	unacked     int

	// 接收方向。
	inMu    sync.Mutex
	inBuf   [][]byte
	inBytes int
	inEOF   bool
	inErr   error
	inCond  *sync.Cond
}

func newStream(s *Session, id uint32, initial, threshold int) *Stream {
	if initial <= 0 {
		initial = protocol.DefaultLimits().StreamWindowBytes
	}
	if threshold <= 0 || threshold > initial {
		threshold = initial / 4
	}
	st := &Stream{
		id:         id,
		s:          s,
		acceptCh:   make(chan error, 1),
		done:       make(chan struct{}),
		sendWindow: initial,
		recvWindow: initial,
		initial:    initial,
		threshold:  threshold,
	}
	st.winCond = sync.NewCond(&st.winMu)
	st.inCond = sync.NewCond(&st.inMu)
	st.lastActive.Store(time.Now().UnixNano())
	return st
}

// ID 返回流 ID。
func (st *Stream) ID() uint32 { return st.id }

// Accept 接受入站流。
func (st *Stream) Accept() error {
	st.mu.Lock()
	if st.state != stateOpening {
		st.mu.Unlock()
		return ErrClosed
	}
	st.state = stateEstablished
	if st.openTimer != nil {
		st.openTimer.Stop()
	}
	st.mu.Unlock()

	if err := st.s.enqueue(protocol.Frame{
		Type:     protocol.TypeStreamAccept,
		StreamID: st.id,
		Payload:  mustJSON(protocol.StreamAccept{Code: 0}),
	}); err != nil {
		st.abort(err)
		return err
	}
	st.acceptOnce.Do(func() { st.acceptCh <- nil })
	return nil
}

// Reject 拒绝入站流。
func (st *Stream) Reject(code protocol.ErrorCode, message string) error {
	st.mu.Lock()
	if st.state != stateOpening {
		st.mu.Unlock()
		return ErrClosed
	}
	st.state = stateClosed
	if st.openTimer != nil {
		st.openTimer.Stop()
	}
	st.mu.Unlock()

	payload, _ := json.Marshal(protocol.StreamReject{Code: int(code), Message: message})
	err := st.s.enqueue(protocol.Frame{
		Type:     protocol.TypeStreamReject,
		StreamID: st.id,
		Payload:  payload,
	})
	st.acceptOnce.Do(func() {
		st.acceptCh <- errors.New("stream rejected: " + code.Name())
	})
	st.abort(ErrClosed)
	return err
}

func (st *Stream) armOpenTimeout() {
	timeout := time.Duration(st.s.cfg.Limits.OpenTimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	// 与 Accept/Reject/handleFrame 读取 openTimer 使用同一把锁，
	// 避免入站流并发 RST 时出现数据竞争；若流已被处理则不再布置定时器。
	st.mu.Lock()
	if st.state != stateOpening {
		st.mu.Unlock()
		return
	}
	st.openTimer = time.AfterFunc(timeout, func() {
		st.mu.Lock()
		opening := st.state == stateOpening
		st.mu.Unlock()
		if opening {
			_ = st.Reject(protocol.CodeTimeout, "open timeout")
		}
	})
	st.mu.Unlock()
}

func (st *Stream) handleFrame(f protocol.Frame) {
	switch f.Type {
	case protocol.TypeStreamAccept:
		st.mu.Lock()
		if st.state != stateOpening {
			st.mu.Unlock()
			return
		}
		var a protocol.StreamAccept
		if err := json.Unmarshal(f.Payload, &a); err != nil {
			st.mu.Unlock()
			st.resetWithError(ErrProtocol)
			return
		}
		st.state = stateEstablished
		if st.openTimer != nil {
			st.openTimer.Stop()
		}
		st.mu.Unlock()
		st.acceptOnce.Do(func() { st.acceptCh <- nil })

	case protocol.TypeStreamReject:
		var r protocol.StreamReject
		_ = json.Unmarshal(f.Payload, &r)
		st.s.rejects.Add(1)
		st.acceptOnce.Do(func() {
			st.acceptCh <- &RejectError{Code: protocol.ErrorCode(r.Code), Message: r.Message}
		})
		st.abort(ErrClosed)

	case protocol.TypeData:
		st.mu.Lock()
		ok := st.state == stateEstablished
		st.mu.Unlock()
		if !ok {
			st.resetWithError(ErrProtocol)
			return
		}
		st.winMu.Lock()
		st.recvWindow -= len(f.Payload)
		over := st.recvWindow < 0
		st.winMu.Unlock()
		if over {
			st.resetWithError(ErrProtocol)
			return
		}
		st.lastActive.Store(time.Now().UnixNano())
		data := make([]byte, len(f.Payload))
		copy(data, f.Payload)
		if !st.appendIncoming(data) {
			st.resetWithError(ErrQueueFull)
		}

	case protocol.TypeWindowUpdate:
		credit, err := protocol.DecodeWindowUpdate(f.Payload)
		if err != nil || credit == 0 {
			st.resetWithError(ErrProtocol)
			return
		}
		st.winMu.Lock()
		st.sendWindow += int(credit)
		over := st.sendWindow > 2*st.initial
		if !over {
			st.winCond.Broadcast()
		}
		st.winMu.Unlock()
		if over {
			st.resetWithError(ErrProtocol)
		}

	case protocol.TypeCloseStream:
		if f.Flags&protocol.FlagRST != 0 {
			st.remoteReset()
			return
		}
		if f.Flags&protocol.FlagFIN != 0 {
			st.remoteFIN()
		}

	default:
		st.resetWithError(ErrProtocol)
	}
}

func (st *Stream) appendIncoming(data []byte) bool {
	st.inMu.Lock()
	defer st.inMu.Unlock()
	if st.inErr != nil || st.inEOF {
		return false
	}
	if st.inBytes+len(data) > 2*st.initial {
		return false
	}
	st.inBuf = append(st.inBuf, data)
	st.inBytes += len(data)
	st.inCond.Signal()
	return true
}

func (st *Stream) remoteFIN() {
	st.inMu.Lock()
	if !st.inEOF && st.inErr == nil {
		st.inEOF = true
		st.inCond.Broadcast()
	}
	st.inMu.Unlock()

	st.mu.Lock()
	both := st.localClosed.Load()
	st.mu.Unlock()

	if both {
		st.abort(io.EOF)
	}
}

func (st *Stream) remoteReset() {
	st.inMu.Lock()
	if st.inErr == nil {
		st.inErr = ErrReset
	}
	st.inBuf = nil
	st.inBytes = 0
	st.inCond.Broadcast()
	st.inMu.Unlock()
	st.abort(ErrReset)
}

// Read 读取流数据。
func (st *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	st.inMu.Lock()
	for len(st.inBuf) == 0 {
		if st.inErr != nil {
			err := st.inErr
			st.inMu.Unlock()
			return 0, err
		}
		if st.inEOF {
			st.inMu.Unlock()
			return 0, io.EOF
		}
		st.inCond.Wait()
	}
	chunk := st.inBuf[0]
	n := copy(p, chunk)
	if n < len(chunk) {
		st.inBuf[0] = chunk[n:]
	} else {
		st.inBuf = st.inBuf[1:]
	}
	st.inBytes -= n
	st.inMu.Unlock()

	st.lastActive.Store(time.Now().UnixNano())
	st.consumed(n)
	return n, nil
}

func (st *Stream) consumed(n int) {
	if n <= 0 {
		return
	}
	st.winMu.Lock()
	st.recvWindow += n
	st.unacked += n
	send := st.unacked >= st.threshold
	credit := st.unacked
	if send {
		st.unacked = 0
	}
	over := st.recvWindow > st.initial
	st.winMu.Unlock()
	if over {
		st.resetWithError(ErrProtocol)
		return
	}
	if send {
		_ = st.s.enqueue(protocol.Frame{
			Type:     protocol.TypeWindowUpdate,
			StreamID: st.id,
			Payload:  protocol.WindowUpdatePayload(uint32(credit)),
		})
	}
}

// Write 写入流数据，按 32 KiB 分片并等待发送窗口。
func (st *Stream) Write(p []byte) (int, error) {
	st.writeMu.Lock()
	defer st.writeMu.Unlock()
	written := 0
	for len(p) > 0 {
		if st.localClosed.Load() || st.closed.Load() {
			return written, ErrClosed
		}
		n := len(p)
		if n > protocol.MaxDataPayload {
			n = protocol.MaxDataPayload
		}
		if err := st.waitSend(n); err != nil {
			return written, err
		}
		data := make([]byte, n)
		copy(data, p[:n])
		if err := st.s.enqueue(protocol.Frame{
			Type:     protocol.TypeData,
			StreamID: st.id,
			Payload:  data,
		}); err != nil {
			return written, err
		}
		st.lastActive.Store(time.Now().UnixNano())
		written += n
		p = p[n:]
	}
	return written, nil
}

func (st *Stream) waitSend(n int) error {
	st.winMu.Lock()
	defer st.winMu.Unlock()
	for st.sendWindow < n {
		if st.closed.Load() {
			return ErrClosed
		}
		st.winCond.Wait()
	}
	st.sendWindow -= n
	return nil
}

// CloseWrite 发送 FIN，保留读方向。
func (st *Stream) CloseWrite() error {
	st.writeMu.Lock()
	defer st.writeMu.Unlock()
	if st.localClosed.Load() || st.closed.Load() {
		return nil
	}
	st.mu.Lock()
	st.localClosed.Store(true)

	st.inMu.Lock()
	both := st.inEOF || st.inErr != nil
	st.inMu.Unlock()
	st.mu.Unlock()

	err := st.s.enqueue(protocol.Frame{
		Type:     protocol.TypeCloseStream,
		StreamID: st.id,
		Flags:    protocol.FlagFIN,
	})
	if both {
		st.finish()
	}
	return err
}

// Close 以 RST 中止流。
func (st *Stream) Close() error {
	if st.closed.Load() {
		return nil
	}
	st.mu.Lock()
	st.localClosed.Store(true)
	st.state = stateClosed
	st.mu.Unlock()
	err := st.s.enqueue(protocol.Frame{
		Type:     protocol.TypeCloseStream,
		StreamID: st.id,
		Flags:    protocol.FlagRST,
	})
	st.abort(ErrClosed)
	return err
}

// Closed 报告流是否已经释放。
func (st *Stream) Closed() bool { return st.closed.Load() }

func (st *Stream) resetWithError(err error) {
	if st.closed.Load() {
		return
	}
	_ = st.s.enqueue(protocol.Frame{
		Type:     protocol.TypeCloseStream,
		StreamID: st.id,
		Flags:    protocol.FlagRST,
	})
	st.abort(err)
}

func (st *Stream) abort(err error) {
	st.mu.Lock()
	if st.openTimer != nil {
		st.openTimer.Stop()
	}
	st.state = stateClosed
	st.mu.Unlock()

	st.inMu.Lock()
	if st.inErr == nil {
		st.inErr = err
	}
	if errors.Is(err, ErrReset) || errors.Is(err, ErrClosed) || errors.Is(err, ErrProtocol) || errors.Is(err, ErrQueueFull) {
		st.inBuf = nil
		st.inBytes = 0
	}
	st.inCond.Broadcast()
	st.inMu.Unlock()

	st.winMu.Lock()
	st.winCond.Broadcast()
	st.winMu.Unlock()

	st.acceptOnce.Do(func() { st.acceptCh <- err })
	st.finish()
}

func (st *Stream) finish() {
	st.finishOne.Do(func() {
		st.closed.Store(true)
		close(st.done)
		st.s.removeStream(st)
	})
}

// Done 返回流释放通知。
func (st *Stream) Done() <-chan struct{} { return st.done }
