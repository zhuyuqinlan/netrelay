package session

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/testutil"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newPair(t *testing.T) (*Session, *Session) {
	t.Helper()
	return newPairWith(t, nil)
}

func newPairWith(t *testing.T, tweak func(*protocol.Limits)) (*Session, *Session) {
	t.Helper()
	a, b := testutil.MemPair()
	limits := protocol.DefaultLimits()
	limits.StreamWindowBytes = 64 * 1024
	limits.WindowUpdateThreshold = 16 * 1024
	limits.HeartbeatIntervalMS = 1000
	limits.IdleStreamTimeoutMS = 0
	if tweak != nil {
		tweak(&limits)
	}
	client := New(a, Config{
		Side:     ClientSide,
		DeviceID: "dev_client",
		Limits:   limits,
		Logger:   quietLogger(),
	})
	server := New(b, Config{
		Side:             ServerSide,
		DeviceID:         "dev_server",
		Limits:           limits,
		HeartbeatTimeout: 5 * time.Second,
		Logger:           quietLogger(),
	})
	return client, server
}

func TestEchoAndHalfClose(t *testing.T) {
	client, server := newPair(t)
	server.SetOpenHandler(func(_ *Session, st *Stream, _ protocol.OpenStream) {
		go func() {
			if err := st.Accept(); err != nil {
				return
			}
			data, err := io.ReadAll(st)
			if err != nil {
				t.Errorf("server read: %v", err)
				return
			}
			_, _ = st.Write(append([]byte("echo:"), data...))
			_ = st.CloseWrite()
		}()
	})
	client.Start()
	server.Start()
	defer client.Close()
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.OpenStream(ctx, protocol.OpenStream{ServiceID: "svc_x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(st)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "echo:hello" {
		t.Fatalf("got %q", got)
	}
}

func TestReject(t *testing.T) {
	client, server := newPair(t)
	server.SetOpenHandler(func(_ *Session, st *Stream, _ protocol.OpenStream) {
		_ = st.Reject(protocol.CodeForbidden, "nope")
	})
	client.Start()
	server.Start()
	defer client.Close()
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := client.OpenStream(ctx, protocol.OpenStream{ServiceID: "svc_x"})
	if err == nil || !strings.Contains(err.Error(), "FORBIDDEN") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSessionCloseAbortsStreams(t *testing.T) {
	client, server := newPair(t)
	got := make(chan struct{})
	server.SetOpenHandler(func(_ *Session, st *Stream, _ protocol.OpenStream) {
		go func() {
			_ = st.Accept()
			_, _ = st.Read(make([]byte, 1))
			close(got)
		}()
	})
	client.Start()
	server.Start()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.OpenStream(ctx, protocol.OpenStream{ServiceID: "svc_x"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Write([]byte("x"))
	_ = client.Close()
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("server stream did not unblock")
	}
	server.Close()
}

func TestStreamWindowBackpressure(t *testing.T) {
	client, server := newPair(t)
	received := make(chan int, 1)
	server.SetOpenHandler(func(_ *Session, st *Stream, _ protocol.OpenStream) {
		go func() {
			_ = st.Accept()
			buf := make([]byte, 4096)
			total := 0
			for {
				n, err := st.Read(buf)
				total += n
				if err != nil {
					received <- total
					return
				}
				if total >= 96*1024 {
					received <- total
					return
				}
			}
		}()
	})
	client.Start()
	server.Start()
	defer client.Close()
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.OpenStream(ctx, protocol.OpenStream{ServiceID: "svc_x"})
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 96*1024)
	if _, err := st.Write(payload); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-received:
		if n < 96*1024 {
			t.Fatalf("received %d", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for data")
	}
}

func TestIdleStreamTimeout(t *testing.T) {
	client, server := newPairWith(t, func(l *protocol.Limits) {
		l.IdleStreamTimeoutMS = 200
	})
	block := make(chan struct{})
	defer close(block)
	server.SetOpenHandler(func(_ *Session, st *Stream, _ protocol.OpenStream) {
		go func() {
			if err := st.Accept(); err != nil {
				return
			}
			<-block
		}()
	})
	client.Start()
	server.Start()
	defer client.Close()
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.OpenStream(ctx, protocol.OpenStream{ServiceID: "svc_x"})
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1)
	_, err = st.Read(buf)
	// 两端都启用了空闲回收，先超时的一侧会发 RST，另一侧可能收到 RST 而非本地超时。
	if !errors.Is(err, ErrTimeout) && !errors.Is(err, ErrReset) {
		t.Fatalf("expected idle timeout/reset, got %v", err)
	}
}

func TestMultiStreamIsolation(t *testing.T) {
	client, server := newPair(t)
	release := make(chan struct{})
	server.SetOpenHandler(func(_ *Session, st *Stream, open protocol.OpenStream) {
		go func() {
			if err := st.Accept(); err != nil {
				return
			}
			if open.MappingID == "block" {
				<-release
				return
			}
			data, err := io.ReadAll(st)
			if err != nil {
				t.Errorf("server read: %v", err)
				return
			}
			_, _ = st.Write(append([]byte("echo:"), data...))
			_ = st.CloseWrite()
		}()
	})
	client.Start()
	server.Start()
	defer client.Close()
	defer server.Close()
	defer close(release)

	blocked, err := client.OpenStream(context.Background(), protocol.OpenStream{ServiceID: "svc_x", MappingID: "block"})
	if err != nil {
		t.Fatal(err)
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := blocked.Write(make([]byte, 512*1024))
		writeDone <- err
	}()

	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	echo, err := client.OpenStream(ctx, protocol.OpenStream{ServiceID: "svc_x", MappingID: "echo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := echo.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := echo.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(echo)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "echo:hello" {
		t.Fatalf("got %q", got)
	}

	select {
	case err := <-writeDone:
		t.Fatalf("blocked stream should still be blocked, write returned %v", err)
	default:
	}
}

type stallConn struct {
	in     chan []byte
	closed chan struct{}
	once   sync.Once
}

func newStallConn() *stallConn {
	return &stallConn{in: make(chan []byte), closed: make(chan struct{})}
}

func (c *stallConn) ReadMessage() ([]byte, error) {
	select {
	case <-c.closed:
		return nil, io.EOF
	case b := <-c.in:
		return b, nil
	}
}

func (c *stallConn) WriteMessage([]byte) error {
	<-c.closed
	return io.ErrClosedPipe
}

func (c *stallConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stallConn) SetWriteDeadline(time.Time) error { return nil }

func (c *stallConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func TestQueueBudgetBlocksAndUnblocksOnClose(t *testing.T) {
	conn := newStallConn()
	limits := protocol.DefaultLimits()
	limits.StreamWindowBytes = 64 * 1024
	limits.WindowUpdateThreshold = 16 * 1024
	limits.SessionWriteQueueBytes = 64 * 1024
	limits.HeartbeatIntervalMS = 3600 * 1000
	s := New(conn, Config{
		Side:     ClientSide,
		DeviceID: "dev_test",
		Limits:   limits,
		Logger:   quietLogger(),
	})
	s.Start()

	st := newStream(s, 1, limits.StreamWindowBytes, limits.WindowUpdateThreshold)
	st.state = stateEstablished
	if !s.addStream(st) {
		t.Fatal("add stream failed")
	}

	done := make(chan error, 1)
	go func() {
		_, err := st.Write(make([]byte, 256*1024))
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("write should be blocked by queue budget, got %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	_ = s.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("expected ErrClosed after close, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write did not unblock after close")
	}
}

func TestFINDoesNotOvertakeQueuedData(t *testing.T) {
	conn := newStallConn()
	limits := protocol.DefaultLimits()
	limits.StreamWindowBytes = 64 * 1024
	limits.WindowUpdateThreshold = 16 * 1024
	s := New(conn, Config{
		Side:     ClientSide,
		DeviceID: "dev_test",
		Limits:   limits,
		Logger:   quietLogger(),
	})
	st := newStream(s, 1, limits.StreamWindowBytes, limits.WindowUpdateThreshold)
	st.state = stateEstablished
	if !s.addStream(st) {
		t.Fatal("add stream failed")
	}
	if _, err := st.Write([]byte("payload")); err != nil {
		t.Fatal(err)
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	// 数据与 FIN 都必须进入有序队列，且 DATA 在前；FIN 不允许走优先控制队列。
	decode := func(b []byte) protocol.Frame {
		t.Helper()
		frames, err := protocol.DecodeFrames(b)
		if err != nil || len(frames) != 1 {
			t.Fatalf("decode: %v frames=%d", err, len(frames))
		}
		return frames[0]
	}
	first := decode(<-s.dataCh)
	if first.Type != protocol.TypeData || string(first.Payload) != "payload" {
		t.Fatalf("first frame = %v %q", first.Type, first.Payload)
	}
	second := decode(<-s.dataCh)
	if second.Type != protocol.TypeCloseStream || second.Flags&protocol.FlagFIN == 0 {
		t.Fatalf("second frame = %v flags=%d", second.Type, second.Flags)
	}
	select {
	case b := <-s.ctrlCh:
		t.Fatalf("FIN went to priority control queue: %v", decode(b).Type)
	default:
	}
}
