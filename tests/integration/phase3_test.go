package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/admin"
	"github.com/zhuyuqinlan/netrelay/internal/config"
)

func labelServer(label string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(label))
	}))
}

func TestBidirectionalPublishAndMultiServiceAccess(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)

	ta1 := labelServer("A1")
	defer ta1.Close()
	ta2 := labelServer("A2")
	defer ta2.Close()
	tb := labelServer("B")
	defer tb.Close()

	f := startServer(t, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{
		{Name: "one", Target: trimHTTP(ta1.URL), Access: "public"},
		{Name: "two", Target: trimHTTP(ta2.URL), Access: "public"},
	}
	cfgA.Mappings = []config.Mapping{
		{ID: "to-b", Listen: "127.0.0.1:0", Device: devB.ID, Service: "svcb"},
	}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Publish = []config.Publish{
		{Name: "svcb", Target: trimHTTP(tb.URL), Access: "public"},
	}
	cfgB.Mappings = []config.Mapping{
		{ID: "to-one", Listen: "127.0.0.1:0", Device: devA.ID, Service: "one"},
		{ID: "to-two", Listen: "127.0.0.1:0", Device: devA.ID, Service: "two"},
	}
	b := f.addClient(t, cfgB)
	waitReady(t, b)

	checks := []struct {
		addr string
		want string
	}{
		{b.MappingAddr("to-one"), "A1"},
		{b.MappingAddr("to-two"), "A2"},
		{a.MappingAddr("to-b"), "B"},
	}
	for _, c := range checks {
		if c.addr == "" {
			t.Fatalf("missing mapping address for %q", c.want)
		}
		got, err := get(t, c.addr, "/")
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("got %q want %q", got, c.want)
		}
	}
}

func trimHTTP(u string) string {
	if len(u) > 7 && u[:7] == "http://" {
		return u[7:]
	}
	return u
}

func TestOfflineCleanup(t *testing.T) {
	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	target := labelServer("A")
	defer target.Close()
	sock := filepath.Join(t.TempDir(), "admin.sock")

	f := startServerWith(t, func(c *config.Server) {
		c.Server.Admin.Enabled = true
		c.Server.Admin.UnixSocket = sock
	}, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{{Name: "web", Target: trimHTTP(target.URL), Access: "public"}}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{{ID: "web", Listen: "127.0.0.1:0", Device: devA.ID, Service: "web"}}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	addr := b.MappingAddr("web")
	if body, err := get(t, addr, "/"); err != nil || body != "A" {
		t.Fatalf("initial request: %q %v", body, err)
	}

	_ = a.Close()
	a.Wait()

	client := adminClient(sock)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get("http://unix/stats")
		if err == nil {
			var snap admin.Snapshot
			_ = json.NewDecoder(resp.Body).Decode(&snap)
			resp.Body.Close()
			if snap.Services == 0 && snap.OnlineDevices == 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not clean up offline device: %+v", snapFor(client))
		}
		time.Sleep(50 * time.Millisecond)
	}

	if body, err := get(t, addr, "/"); err == nil && body != "" {
		t.Fatalf("mapping should fail after publisher offline, got %q", body)
	}
	_ = b
}

func snapFor(client *http.Client) admin.Snapshot {
	resp, err := client.Get("http://unix/stats")
	if err != nil {
		return admin.Snapshot{}
	}
	defer resp.Body.Close()
	var snap admin.Snapshot
	_ = json.NewDecoder(resp.Body).Decode(&snap)
	return snap
}
