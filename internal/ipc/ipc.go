// Package ipc 实现基于 stdio 的 NDJSON JSON-RPC 2.0 服务端。
//
// 协议约定：输入输出均为「每行一个 JSON 对象」，行内不允许出现裸换行。
// 请求与响应遵循 JSON-RPC 2.0；事件由服务端单向推送，不携带 id。
package ipc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
)

// 最大行长（不含换行符）为 4 MiB。
const maxLineSize = 4 << 20

// Request 是 JSON-RPC 2.0 请求。
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response 是 JSON-RPC 2.0 响应。
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error 是 JSON-RPC 2.0 错误对象。
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// JSON-RPC 2.0 预定义错误码。
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603
	CodeFailed         = -32000
)

// Errorf 按给定错误码与格式化消息创建 *Error。
func Errorf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Handler 处理方法调用。返回 *Error 时原样作为 JSON-RPC 错误；
// 返回其他 error 时转换为 CodeFailed。
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Server 是 NDJSON JSON-RPC 服务端。
type Server struct {
	r   io.Reader
	w   io.Writer
	log *slog.Logger

	// handlers 保存方法名到处理器的映射，可并发注册与读取。
	handlersMu sync.RWMutex
	handlers   map[string]Handler

	// bw 是所有响应的缓冲写入器，writeMu 保证单行原子写。
	bw      *bufio.Writer
	writeMu sync.Mutex

	// 事件按方法合并：pending 只保留每个方法最新的 params。
	evMu    sync.Mutex
	pending map[string]json.RawMessage
	closing bool
	evWake  chan struct{}
	evDone  chan struct{}

	closed    chan struct{}
	closeOnce sync.Once
}

// event 是服务端主动推送的事件。
type event struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// readResult 是读协程向 Serve 投递的一行或错误。
type readResult struct {
	line []byte
	err  error
}

// errLineTooLong 表示某行超过 maxLineSize，该行已被丢弃到换行符。
var errLineTooLong = errors.New("ipc: line too long")

// NewServer 创建 NDJSON 服务端：从 r 逐行读请求，向 w 逐行写响应/事件。
func NewServer(r io.Reader, w io.Writer, log *slog.Logger) *Server {
	s := &Server{
		r:        r,
		w:        w,
		log:      log,
		handlers: make(map[string]Handler),
		bw:       bufio.NewWriter(w),
		pending:  make(map[string]json.RawMessage),
		evWake:   make(chan struct{}, 1),
		evDone:   make(chan struct{}),
		closed:   make(chan struct{}),
	}
	go s.writeLoop()
	return s
}

// Handle 注册方法处理器。同名方法后注册者覆盖先注册者。
func (s *Server) Handle(method string, h Handler) {
	s.handlersMu.Lock()
	s.handlers[method] = h
	s.handlersMu.Unlock()
}

// Notify 推送一个事件。同一方法只保留最新 params，由独立写协程输出。
//
// Notify 并发安全；Server 关闭后返回 net.ErrClosed。
func (s *Server) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}

	s.evMu.Lock()
	if s.closing {
		s.evMu.Unlock()
		return net.ErrClosed
	}
	s.pending[method] = raw
	s.evMu.Unlock()

	// 唤醒写协程；已有待处理信号时无需重复发送。
	select {
	case s.evWake <- struct{}{}:
	default:
	}
	return nil
}

// Serve 读取并处理请求，直到 ctx 取消、输入 EOF 或 Server 关闭。
//
// 正常结束（ctx 取消、EOF、Close）返回 nil。
func (s *Server) Serve(ctx context.Context) error {
	results := make(chan readResult)
	go s.readLoop(ctx, results)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.closed:
			return nil
		case res, ok := <-results:
			if !ok {
				return nil
			}
			if res.err != nil {
				if errors.Is(res.err, errLineTooLong) {
					s.writeError(nil, CodeParseError, "parse error: line too long")
					continue
				}
				// EOF 与其他读取错误均视为输入结束。
				if s.log != nil && !errors.Is(res.err, io.EOF) {
					s.log.Debug("ipc 读取结束", "err", res.err)
				}
				return nil
			}
			s.handleRequest(ctx, res.line)
		}
	}
}

// Close 关闭服务端：停止接收新事件、刷新待发送事件并结束写协程。
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.evMu.Lock()
		s.closing = true
		close(s.closed)
		s.evMu.Unlock()
		// 等待写协程把已合并的事件写完，避免关闭后丢失最后一帧。
		<-s.evDone
	})
	return nil
}

// handleRequest 解析并处理单行请求。
func (s *Server) handleRequest(ctx context.Context, line []byte) {
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeError(nil, CodeParseError, "parse error")
		return
	}

	// 没有 id 字段视为通知；显式 id:null 仍视为请求。
	isNotification := len(req.ID) == 0

	if req.JSONRPC != "2.0" || req.Method == "" {
		// 非法请求始终需要响应；能拿到 id 时原样带回。
		s.writeError(req.ID, CodeInvalidRequest, "invalid request")
		return
	}

	s.handlersMu.RLock()
	h := s.handlers[req.Method]
	s.handlersMu.RUnlock()

	if h == nil {
		if !isNotification {
			s.writeError(req.ID, CodeMethodNotFound, "method not found")
		}
		return
	}

	result, err := h(ctx, req.Params)
	if isNotification {
		// 通知不写响应。
		return
	}
	if err != nil {
		var ipcErr *Error
		if errors.As(err, &ipcErr) {
			s.writeJSON(Response{JSONRPC: "2.0", ID: req.ID, Error: ipcErr})
		} else {
			s.writeJSON(Response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   Errorf(CodeFailed, "%s", err.Error()),
			})
		}
		return
	}
	// 成功响应必须带 result 成员；handler 返回 nil 时显式输出 null。
	if result == nil {
		result = json.RawMessage("null")
	}
	s.writeJSON(Response{JSONRPC: "2.0", ID: req.ID, Result: result})
}

// writeError 写出错误响应。id 为空时省略该字段。
func (s *Server) writeError(id json.RawMessage, code int, message string) {
	s.writeJSON(Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &Error{Code: code, Message: message},
	})
}

// writeJSON 序列化并写出单行 JSON，写完立即 Flush。
func (s *Server) writeJSON(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		if s.log != nil {
			s.log.Debug("ipc 序列化失败", "err", err)
		}
		return
	}
	data = append(data, '\n')

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.bw.Write(data); err != nil {
		if s.log != nil {
			s.log.Debug("ipc 写入失败", "err", err)
		}
		return
	}
	if err := s.bw.Flush(); err != nil && s.log != nil {
		s.log.Debug("ipc 刷新失败", "err", err)
	}
}

// writeLoop 是唯一的事件写协程，负责把合并后的事件输出。
func (s *Server) writeLoop() {
	defer close(s.evDone)
	for {
		select {
		case <-s.evWake:
			s.flushEvents()
		case <-s.closed:
			// 关闭前再冲刷一次，确保关闭前提交的事件被写出。
			s.flushEvents()
			return
		}
	}
}

// flushEvents 取出当前所有待发送事件并逐行写出。
func (s *Server) flushEvents() {
	s.evMu.Lock()
	batch := s.pending
	s.pending = make(map[string]json.RawMessage)
	s.evMu.Unlock()

	for method, params := range batch {
		s.writeJSON(event{JSONRPC: "2.0", Method: method, Params: params})
	}
}

// readLoop 在独立协程中读取输入，使 Serve 可被 ctx/Close 取消。
func (s *Server) readLoop(ctx context.Context, out chan<- readResult) {
	defer close(out)
	br := bufio.NewReaderSize(s.r, 64*1024)

	for {
		line, err := readLine(br)
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				select {
				case out <- readResult{err: err}:
					continue
				case <-ctx.Done():
					return
				case <-s.closed:
					return
				}
			}
			// EOF 或其他读取错误：把结果交给 Serve 后结束读协程。
			select {
			case out <- readResult{err: err}:
			case <-ctx.Done():
			case <-s.closed:
			}
			return
		}
		select {
		case out <- readResult{line: line}:
		case <-ctx.Done():
			return
		case <-s.closed:
			return
		}
	}
}

// readLine 从 br 读取一行，限制最大长度；超长行会丢弃到换行符并返回 errLineTooLong。
func readLine(br *bufio.Reader) ([]byte, error) {
	var buf []byte
	overflow := false

	for {
		frag, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if !overflow {
				if len(buf)+len(frag) > maxLineSize {
					overflow = true
					buf = nil
				} else {
					buf = append(buf, frag...)
				}
			}
			continue
		}

		if err != nil {
			// 读到 EOF（或底层错误）时，残留内容作为最后一行处理。
			if overflow {
				return nil, errLineTooLong
			}
			if len(buf) == 0 && len(frag) == 0 {
				return nil, err
			}
			if len(buf)+len(frag) > maxLineSize {
				return nil, errLineTooLong
			}
			buf = append(buf, frag...)
			return trimLine(buf), nil
		}

		// 读到换行符。
		if overflow || len(buf)+len(frag) > maxLineSize+1 {
			return nil, errLineTooLong
		}
		buf = append(buf, frag...)
		return trimLine(buf), nil
	}
}

// trimLine 去掉行尾的 \n 与 \r。
func trimLine(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte("\n"))
	b = bytes.TrimSuffix(b, []byte("\r"))
	return b
}
