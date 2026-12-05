package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lockedBuffer 是并发安全的输出缓冲，供 Serve 与事件写协程共用。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// slowBuffer 模拟写入缓慢的 UI，用于观察事件合并效果。
type slowBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	delay time.Duration
}

func (b *slowBuffer) Write(p []byte) (int, error) {
	time.Sleep(b.delay)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *slowBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// rpcResponse 是测试中用于解析响应行的结构。
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *Error          `json:"error"`
}

func decodeResponses(t *testing.T, out string) []rpcResponse {
	t.Helper()
	out = strings.TrimSpace(out)
	if out == "" {
		return nil
	}
	var resps []rpcResponse
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		var r rpcResponse
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("响应不是合法 JSON: %v, 行: %s", err, line)
		}
		if r.JSONRPC != "2.0" {
			t.Fatalf("响应 jsonrpc 字段错误: %s", line)
		}
		resps = append(resps, r)
	}
	return resps
}

func TestServeRequestResponseAndIDTypes(t *testing.T) {
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"echo","params":{"n":1}}`,
		`{"jsonrpc":"2.0","id":"abc","method":"echo","params":"hi"}`,
		`{"jsonrpc":"2.0","id":null,"method":"echo","params":true}`,
	}, "\n") + "\n")

	out := &lockedBuffer{}
	s := NewServer(in, out, testLogger())
	s.Handle("echo", func(_ context.Context, params json.RawMessage) (any, error) {
		return json.RawMessage(params), nil
	})

	if err := s.Serve(context.Background()); err != nil {
		t.Fatalf("Serve 返回错误: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}

	resps := decodeResponses(t, out.String())
	if len(resps) != 3 {
		t.Fatalf("期望 3 个响应，实际 %d 个: %q", len(resps), out.String())
	}

	// ID 类型必须保持原样。
	if got := string(resps[0].ID); got != "1" {
		t.Errorf("数字 ID 被改写: %s", got)
	}
	if got := string(resps[1].ID); got != `"abc"` {
		t.Errorf("字符串 ID 被改写: %s", got)
	}
	if got := string(resps[2].ID); got != "null" {
		t.Errorf("显式 null ID 被改写: %s", got)
	}

	if got := string(resps[0].Result); got != `{"n":1}` {
		t.Errorf("第一个 result 不符: %s", got)
	}
	if got := string(resps[1].Result); got != `"hi"` {
		t.Errorf("第二个 result 不符: %s", got)
	}
	if got := string(resps[2].Result); got != "true" {
		t.Errorf("第三个 result 不符: %s", got)
	}
}

func TestServeInvalidRequests(t *testing.T) {
	// 超长行：应返回 parse error 并继续处理后续行。
	longLine := strings.Repeat("a", maxLineSize+10)
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":7,"method":"missing"}`,
		`not-json`,
		`{"jsonrpc":"1.0","id":8,"method":"echo"}`,
		`{"jsonrpc":"2.0","id":9}`,
		longLine,
		`{"jsonrpc":"2.0","id":10,"method":"echo"}`,
	}, "\n") + "\n")

	out := &lockedBuffer{}
	s := NewServer(in, out, testLogger())
	s.Handle("echo", func(_ context.Context, params json.RawMessage) (any, error) {
		return json.RawMessage(params), nil
	})

	if err := s.Serve(context.Background()); err != nil {
		t.Fatalf("Serve 返回错误: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}

	resps := decodeResponses(t, out.String())
	if len(resps) != 6 {
		t.Fatalf("期望 6 个响应，实际 %d 个: %q", len(resps), out.String())
	}

	if resps[0].Error == nil || resps[0].Error.Code != CodeMethodNotFound {
		t.Errorf("未知方法错误码不符: %+v", resps[0].Error)
	}
	if string(resps[0].ID) != "7" {
		t.Errorf("未知方法未带回 ID: %s", resps[0].ID)
	}

	// 非法 JSON：parse error，且不返回 id。
	if resps[1].Error == nil || resps[1].Error.Code != CodeParseError {
		t.Errorf("非法 JSON 错误码不符: %+v", resps[1].Error)
	}
	if len(resps[1].ID) != 0 {
		t.Errorf("parse error 不应带 ID: %s", resps[1].ID)
	}

	// 非法 jsonrpc。
	if resps[2].Error == nil || resps[2].Error.Code != CodeInvalidRequest {
		t.Errorf("非法 jsonrpc 错误码不符: %+v", resps[2].Error)
	}
	if string(resps[2].ID) != "8" {
		t.Errorf("非法 jsonrpc 未带回 ID: %s", resps[2].ID)
	}

	// 缺少 method。
	if resps[3].Error == nil || resps[3].Error.Code != CodeInvalidRequest {
		t.Errorf("缺少 method 错误码不符: %+v", resps[3].Error)
	}

	// 超长行 parse error 后仍能继续处理。
	if resps[4].Error == nil || resps[4].Error.Code != CodeParseError {
		t.Errorf("超长行错误码不符: %+v", resps[4].Error)
	}
	if string(resps[5].ID) != "10" || resps[5].Error != nil {
		t.Errorf("超长行后的请求未被处理: %+v", resps[5])
	}
}

func TestHandlerErrorConversion(t *testing.T) {
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"fail"}`,
		`{"jsonrpc":"2.0","id":2,"method":"oops"}`,
	}, "\n") + "\n")

	out := &lockedBuffer{}
	s := NewServer(in, out, testLogger())
	s.Handle("fail", func(_ context.Context, _ json.RawMessage) (any, error) {
		return nil, Errorf(CodeInvalidParams, "bad %s", "param")
	})
	s.Handle("oops", func(_ context.Context, _ json.RawMessage) (any, error) {
		return nil, errors.New("oops")
	})

	if err := s.Serve(context.Background()); err != nil {
		t.Fatalf("Serve 返回错误: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}

	resps := decodeResponses(t, out.String())
	if len(resps) != 2 {
		t.Fatalf("期望 2 个响应，实际 %d 个", len(resps))
	}
	if resps[0].Error == nil || resps[0].Error.Code != CodeInvalidParams || resps[0].Error.Message != "bad param" {
		t.Errorf("*Error 未被原样使用: %+v", resps[0].Error)
	}
	if resps[1].Error == nil || resps[1].Error.Code != CodeFailed || resps[1].Error.Message != "oops" {
		t.Errorf("普通 error 转换不符: %+v", resps[1].Error)
	}

	if got := Errorf(CodeInternal, "x=%d", 1).Error(); got != "x=1" {
		t.Errorf("Error() 返回不符: %q", got)
	}
}

func TestNotificationWritesNoResponse(t *testing.T) {
	var calls atomic.Int32
	in := strings.NewReader(`{"jsonrpc":"2.0","method":"note","params":1}` + "\n")

	out := &lockedBuffer{}
	s := NewServer(in, out, testLogger())
	s.Handle("note", func(_ context.Context, _ json.RawMessage) (any, error) {
		calls.Add(1)
		return "ignored", nil
	})

	if err := s.Serve(context.Background()); err != nil {
		t.Fatalf("Serve 返回错误: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}

	if calls.Load() != 1 {
		t.Errorf("通知处理器调用次数不符: %d", calls.Load())
	}
	if out.String() != "" {
		t.Errorf("通知不应产生输出: %q", out.String())
	}
}

func TestNotifyCoalescesByMethod(t *testing.T) {
	const n = 500
	out := &slowBuffer{delay: 2 * time.Millisecond}
	s := NewServer(strings.NewReader(""), out, testLogger())

	for i := 0; i < n; i++ {
		if err := s.Notify("event.stats", i); err != nil {
			t.Fatalf("Notify(event.stats) 失败: %v", err)
		}
		if err := s.Notify("event.other", i*2); err != nil {
			t.Fatalf("Notify(event.other) 失败: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) == 1 && lines[0] == "" {
		t.Fatal("没有写出任何事件")
	}

	statsCount := 0
	lastStats := -1
	lastOther := -1
	sawOther := false
	for _, line := range lines {
		var ev event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("事件不是合法 JSON: %v, 行: %s", err, line)
		}
		if ev.JSONRPC != "2.0" {
			t.Errorf("事件 jsonrpc 字段错误: %s", line)
		}
		var v int
		if err := json.Unmarshal(ev.Params, &v); err != nil {
			t.Fatalf("事件 params 解析失败: %v, 行: %s", err, line)
		}
		switch ev.Method {
		case "event.stats":
			statsCount++
			lastStats = v
		case "event.other":
			sawOther = true
			lastOther = v
		}
	}

	if lastStats != n-1 {
		t.Errorf("event.stats 未保留最新值: %d", lastStats)
	}
	if !sawOther || lastOther != (n-1)*2 {
		t.Errorf("event.other 未保留最新值: saw=%v last=%d", sawOther, lastOther)
	}
	// 同一方法的多次 Notify 应被合并，而不是逐条输出。
	if statsCount >= n {
		t.Errorf("同方法事件未合并，输出了 %d 条", statsCount)
	}
}

func TestServeEOFAndClose(t *testing.T) {
	// 输入 EOF：Serve 应正常返回 nil。
	out := &lockedBuffer{}
	s := NewServer(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), out, testLogger())
	s.Handle("ping", func(_ context.Context, _ json.RawMessage) (any, error) {
		return "pong", nil
	})
	if err := s.Serve(context.Background()); err != nil {
		t.Fatalf("EOF 时 Serve 返回错误: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}
	resps := decodeResponses(t, out.String())
	if len(resps) != 1 || string(resps[0].Result) != `"pong"` {
		t.Fatalf("EOF 前请求未正确处理: %q", out.String())
	}

	// 输入阻塞时，Close 应让 Serve 尽快退出。
	pr, pw := io.Pipe()
	defer pw.Close()
	s2 := NewServer(pr, &lockedBuffer{}, testLogger())
	done := make(chan error, 1)
	go func() {
		done <- s2.Serve(context.Background())
	}()

	time.Sleep(10 * time.Millisecond)
	if err := s2.Close(); err != nil {
		t.Fatalf("Close 返回错误: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close 后 Serve 应返回 nil，实际: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close 后 Serve 未退出")
	}

	if err := s2.Notify("event.x", 1); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Close 后 Notify 应返回 net.ErrClosed，实际: %v", err)
	}
}
