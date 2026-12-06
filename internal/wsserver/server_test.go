package wsserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

func newHintTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Server{}
	cfg.Server.Path = "/znet"
	s, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// 普通 HTTP GET 应返回 426，并提示改用 WebSocket。
func TestPlainHTTPReturnsWebSocketHint(t *testing.T) {
	s := newHintTestServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/znet", nil)
	s.handleWS(rec, req)

	res := rec.Result()
	defer res.Body.Close()
	if res.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusUpgradeRequired)
	}
	if got := res.Header.Get("Upgrade"); got != "websocket" {
		t.Fatalf("Upgrade = %q", got)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q", ct)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"WebSocket", "/znet", "wss://"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("body missing %q: %s", want, body)
		}
	}
}

// Close 应中止仍停留在握手阶段的连接，而不是等到读超时。
func TestCloseAbortsHandshake(t *testing.T) {
	s := newHintTestServer(t)
	ts := httptest.NewServer(http.HandlerFunc(s.handleWS))
	defer ts.Close()

	u := "ws" + strings.TrimPrefix(ts.URL, "http") + "/znet"
	dialer := websocket.Dialer{Subprotocols: []string{protocol.SubProtocol}}
	conn, _, err := dialer.Dial(u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// 不发送 REGISTER，服务端会停在握手读阶段。
	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Close 耗时 %v，握手连接未被及时中止", elapsed)
	}
}

// 非 GET/HEAD 方法应返回 405 并给出 Allow。
func TestNonGetMethodRejected(t *testing.T) {
	s := newHintTestServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/znet", nil)
	s.handleWS(rec, req)

	res := rec.Result()
	defer res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusMethodNotAllowed)
	}
	if got := res.Header.Get("Allow"); !strings.Contains(got, "GET") {
		t.Fatalf("Allow = %q", got)
	}
}
