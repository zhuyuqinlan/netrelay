package wsserver

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhuyuqinlan/netrelay/internal/config"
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
