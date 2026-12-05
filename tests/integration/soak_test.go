package integration

import (
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/config"
)

// TestSoak 需要显式开启，例如 NETRELAY_SOAK=10m go test ./tests/integration -run TestSoak
func TestSoak(t *testing.T) {
	raw := os.Getenv("NETRELAY_SOAK")
	if raw == "" {
		t.Skip("set NETRELAY_SOAK=<duration> to run the soak test")
	}
	dur, err := time.ParseDuration(raw)
	if err != nil || dur <= 0 {
		t.Fatalf("invalid NETRELAY_SOAK=%q", raw)
	}

	devA, cliA := newDevice(t)
	devB, cliB := newDevice(t)
	ln := echoServer(t)
	defer ln.Close()

	f := startServerWith(t, func(c *config.Server) {
		c.Server.Limits.MaxStreamsPerDevice = 256
		c.Server.Limits.MaxStreamsGlobal = 1024
	}, devA, devB)
	defer f.close(t)

	cfgA := clientConfig(cliA, f.url)
	cfgA.Publish = []config.Publish{{Name: "raw", Target: ln.Addr().String(), Access: "public"}}
	a := f.addClient(t, cfgA)
	waitReady(t, a)

	cfgB := clientConfig(cliB, f.url)
	cfgB.Mappings = []config.Mapping{{ID: "raw", Listen: "127.0.0.1:0", Device: devA.ID, Service: "raw"}}
	b := f.addClient(t, cfgB)
	waitReady(t, b)
	addr := b.MappingAddr("raw")

	payload := make([]byte, 8*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(payload)

	baseline := runtime.NumGoroutine()
	deadline := time.Now().Add(dur)
	var iterations atomic.Int64
	var failures atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
				if err != nil {
					failures.Add(1)
					continue
				}
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				if _, err := conn.Write(payload); err != nil {
					failures.Add(1)
					conn.Close()
					continue
				}
				h := sha256.New()
				if _, err := io.CopyN(h, conn, int64(len(payload))); err != nil {
					failures.Add(1)
					conn.Close()
					continue
				}
				if string(h.Sum(nil)) != string(want[:]) {
					failures.Add(1)
				}
				conn.Close()
				iterations.Add(1)
			}
		}()
	}
	wg.Wait()

	time.Sleep(200 * time.Millisecond)
	final := runtime.NumGoroutine()
	t.Logf("soak: %s, iterations=%d failures=%d goroutines=%d->%d", dur, iterations.Load(), failures.Load(), baseline, final)
	if failures.Load() != 0 {
		t.Fatalf("soak failures: %d", failures.Load())
	}
	if final > baseline+32 {
		t.Fatalf("possible goroutine leak: baseline=%d final=%d", baseline, final)
	}
}
