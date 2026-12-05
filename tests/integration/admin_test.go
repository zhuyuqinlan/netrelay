package integration

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/admin"
	"github.com/zhuyuqinlan/netrelay/internal/config"
)

func adminClient(sock string) *http.Client {
	return &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sock)
			},
		},
	}
}

func TestAdminUnixSocket(t *testing.T) {
	devA, cliA := newDevice(t)
	sock := filepath.Join(t.TempDir(), "admin.sock")

	f := startServerWith(t, func(c *config.Server) {
		c.Server.Admin.Enabled = true
		c.Server.Admin.UnixSocket = sock
	}, devA)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	client := adminClient(sock)
	deadline := time.Now().Add(5 * time.Second)
	var snap admin.Snapshot
	for {
		resp, err := client.Get("http://unix/stats")
		if err == nil {
			if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
				resp.Body.Close()
				t.Fatal(err)
			}
			resp.Body.Close()
			if snap.Status == "ok" && snap.Sessions >= 1 && snap.Devices == 1 && snap.OnlineDevices == 1 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("admin stats not ready: %+v err=%v", snap, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
