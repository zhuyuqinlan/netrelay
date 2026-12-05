package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/ipcservice"
	"github.com/zhuyuqinlan/netrelay/internal/logging"
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type rpcHarness struct {
	t      *testing.T
	w      io.Writer
	mu     sync.Mutex
	nextID int
	msgs   chan rpcMessage
	events chan rpcMessage
}

func newRPCHarness(t *testing.T, r io.Reader, w io.Writer) *rpcHarness {
	t.Helper()
	h := &rpcHarness{t: t, w: w, msgs: make(chan rpcMessage, 64), events: make(chan rpcMessage, 64)}
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 4<<20)
		for sc.Scan() {
			var m rpcMessage
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				h.t.Errorf("invalid IPC line %q: %v", sc.Text(), err)
				continue
			}
			if m.Method != "" {
				select {
				case h.events <- m:
				default:
				}
				continue
			}
			h.msgs <- m
		}
	}()
	return h
}

func (h *rpcHarness) call(method string, params any) (json.RawMessage, *rpcMessage) {
	h.t.Helper()
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.mu.Unlock()
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.w.Write(append(b, '\n')); err != nil {
		h.t.Fatalf("write request: %v", err)
	}
	want := fmt.Sprintf("%d", id)
	for {
		select {
		case m := <-h.msgs:
			if string(m.ID) != want {
				continue
			}
			if m.Error != nil {
				return nil, &m
			}
			return m.Result, nil
		case <-time.After(5 * time.Second):
			h.t.Fatalf("timeout waiting for %s", method)
		}
	}
}

func (h *rpcHarness) callOK(method string, params any, out any) {
	h.t.Helper()
	raw, errMsg := h.call(method, params)
	if errMsg != nil {
		h.t.Fatalf("%s failed: code=%d %s", method, errMsg.Error.Code, errMsg.Error.Message)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			h.t.Fatalf("decode %s result: %v", method, err)
		}
	}
}

func (h *rpcHarness) callFail(method string, params any) *rpcMessage {
	h.t.Helper()
	_, errMsg := h.call(method, params)
	if errMsg == nil {
		h.t.Fatalf("%s unexpectedly succeeded", method)
	}
	return errMsg
}

func (h *rpcHarness) waitEvent(method string) rpcMessage {
	h.t.Helper()
	deadline := time.After(6 * time.Second)
	for {
		select {
		case m := <-h.events:
			if m.Method == method {
				return m
			}
		case <-deadline:
			h.t.Fatalf("timeout waiting for event %s", method)
		}
	}
}

func TestIPCStdioService(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ipc"))
	}))
	defer target.Close()

	f := startServer(t, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{{Name: "web", Target: trimHTTP(target.URL), Access: "public"}}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	ring := logging.NewRing(200)
	logger := logging.NewWithRing(cfgB.Log, "client", ring)
	b := clientcore.New(cfgB, logger)
	if err := b.Start(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.cores = append(f.cores, b)
	waitReady(t, b)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	svc := ipcservice.New(b, cfgB, "/tmp/client-b.yaml", inR, outW, logger, ring)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- svc.Serve(ctx) }()

	rpc := newRPCHarness(t, outR, inW)
	rpc.waitEvent("event.state")

	var status clientcore.Status
	rpc.callOK("status", nil, &status)
	if !status.Online || status.DeviceID != devB.ID {
		t.Fatalf("unexpected status: %+v", status)
	}

	var cfg struct {
		Device struct {
			ID    string `json:"id"`
			Token string `json:"token"`
		} `json:"device"`
		ConfigPath string `json:"config_path"`
	}
	rpc.callOK("config.get", nil, &cfg)
	if cfg.Device.Token != "***" {
		t.Fatalf("token not redacted: %q", cfg.Device.Token)
	}
	if cfg.ConfigPath != "/tmp/client-b.yaml" {
		t.Fatalf("unexpected config path: %q", cfg.ConfigPath)
	}

	var services struct {
		Services []struct {
			Name string `json:"name"`
		} `json:"services"`
	}
	rpc.callOK("services.list", nil, &services)
	if len(services.Services) == 0 || services.Services[0].Name != "web" {
		t.Fatalf("unexpected services: %+v", services)
	}

	var added struct {
		Mapping struct {
			ID   string `json:"id"`
			Addr string `json:"addr"`
		} `json:"mapping"`
	}
	rpc.callOK("mappings.add", map[string]any{
		"id":      "ipc-map",
		"listen":  "127.0.0.1:0",
		"device":  devA.ID,
		"service": "web",
	}, &added)
	if added.Mapping.Addr == "" {
		t.Fatal("mapping addr is empty")
	}
	if body, err := get(t, added.Mapping.Addr, "/"); err != nil || body != "ipc" {
		t.Fatalf("mapping request: %q %v", body, err)
	}

	var updated struct {
		Mapping struct {
			Enabled bool `json:"enabled"`
		} `json:"mapping"`
	}
	rpc.callOK("mappings.update", map[string]any{"id": "ipc-map", "enabled": false}, &updated)
	if updated.Mapping.Enabled {
		t.Fatal("mapping should be disabled")
	}

	var removed struct {
		Mappings []clientcore.MappingInfo `json:"mappings"`
	}
	rpc.callOK("mappings.remove", map[string]any{"id": "ipc-map"}, &removed)
	if len(removed.Mappings) != 0 {
		t.Fatalf("mapping not removed: %+v", removed.Mappings)
	}

	var logs struct {
		Logs []json.RawMessage `json:"logs"`
	}
	rpc.callOK("logs.query", map[string]any{"level": "info", "limit": 50}, &logs)
	if len(logs.Logs) == 0 {
		t.Fatal("logs ring returned no entries")
	}

	if errMsg := rpc.callFail("mappings.add", map[string]any{"id": "broken"}); errMsg.Error.Code == 0 {
		t.Fatal("expected non-zero error code")
	}
	if errMsg := rpc.callFail("no.such.method", nil); errMsg.Error.Code != -32601 {
		t.Fatalf("expected method not found, got %+v", errMsg.Error)
	}

	var shutdown struct {
		OK bool `json:"ok"`
	}
	rpc.callOK("core.shutdown", nil, &shutdown)
	if !shutdown.OK {
		t.Fatal("shutdown not acknowledged")
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("ipc serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ipc service did not stop after core.shutdown")
	}
	_ = inW.Close()
	_ = outW.Close()
}
