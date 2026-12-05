package integration

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
)

func statusTarget(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
}

func TestRuntimeMappingCRUD(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	target := statusTarget(t, "dyn")
	defer target.Close()

	f := startServer(t, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{{Name: "dyn", Target: trimHTTP(target.URL), Access: "public"}}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	b := f.addClient(t, cfgB)
	waitReady(t, b)

	info, err := b.AddMapping(config.Mapping{
		ID:      "dyn-map",
		Listen:  "127.0.0.1:0",
		Device:  devA.ID,
		Service: "dyn",
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.Addr == "" || !info.Enabled {
		t.Fatalf("unexpected mapping info: %+v", info)
	}
	if body, err := get(t, info.Addr, "/"); err != nil || body != "dyn" {
		t.Fatalf("mapping request: %q %v", body, err)
	}

	if _, err := b.AddMapping(config.Mapping{ID: "dyn-map", Listen: "127.0.0.1:0", Device: devA.ID, Service: "dyn"}); err == nil {
		t.Fatal("duplicate mapping id should fail")
	}

	off, err := b.SetMappingEnabled("dyn-map", false)
	if err != nil {
		t.Fatal(err)
	}
	if off.Enabled || off.Addr != "" {
		t.Fatalf("mapping should be disabled: %+v", off)
	}
	if c, err := net.DialTimeout("tcp", info.Addr, 500*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("disabled mapping still accepts connections")
	}

	on, err := b.SetMappingEnabled("dyn-map", true)
	if err != nil {
		t.Fatal(err)
	}
	if !on.Enabled || on.Addr == "" {
		t.Fatalf("mapping should be enabled: %+v", on)
	}
	if body, err := get(t, on.Addr, "/"); err != nil || body != "dyn" {
		t.Fatalf("re-enabled mapping request: %q %v", body, err)
	}

	if err := b.RemoveMapping("dyn-map"); err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveMapping("dyn-map"); err != clientcore.ErrMappingNotFound {
		t.Fatalf("expected ErrMappingNotFound, got %v", err)
	}
	if len(b.Mappings()) != 0 {
		t.Fatalf("mapping not removed: %+v", b.Mappings())
	}
}

func TestRuntimePublishUnpublish(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	target := statusTarget(t, "runtime")
	defer target.Close()

	f := startServer(t, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{{ID: "rt", Listen: "127.0.0.1:0", Device: devA.ID, Service: "rt"}}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	addr := b.MappingAddr("rt")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Publish(ctx, config.Publish{Name: "rt", Target: trimHTTP(target.URL), Access: "public"}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		body, err := get(t, addr, "/")
		if err == nil && body == "runtime" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime published service not reachable: %q %v", body, err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	if err := a.Unpublish(ctx, "rt"); err != nil {
		t.Fatal(err)
	}
	if body, err := get(t, addr, "/"); err == nil && body == "runtime" {
		t.Fatalf("unpublished service still reachable: %q", body)
	}
	if err := a.Unpublish(ctx, "rt"); err == nil {
		t.Fatal("second unpublish should fail")
	}

	st := a.Status()
	if !st.Online || st.DeviceID != devA.ID || st.SessionID == "" {
		t.Fatalf("unexpected status: %+v", st)
	}
	if st.Published != 0 {
		t.Fatalf("unexpected counts: %+v", st)
	}
	if st.StreamsTotal == 0 || st.BytesIn <= 0 || st.BytesOut <= 0 {
		t.Fatalf("unexpected stream stats: %+v", st)
	}
	if len(a.Devices()) == 0 {
		t.Fatal("device list should not be empty")
	}
}
