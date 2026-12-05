package integration

import (
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net"
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/config"
)

func TestStress100Streams1MiB(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test skipped in -short mode")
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
	if addr == "" {
		t.Fatal("missing mapping address")
	}

	const streams = 100
	const size = 1 << 20
	payload := make([]byte, size)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(payload)

	errc := make(chan error, streams)
	for i := 0; i < streams; i++ {
		go func() {
			conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
			if err != nil {
				errc <- err
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
			if _, err := conn.Write(payload); err != nil {
				errc <- err
				return
			}
			h := sha256.New()
			if _, err := io.CopyN(h, conn, size); err != nil {
				errc <- err
				return
			}
			got := h.Sum(nil)
			for j := range got {
				if got[j] != want[j] {
					errc <- errPayloadMismatch
					return
				}
			}
			errc <- nil
		}()
	}
	for i := 0; i < streams; i++ {
		if err := <-errc; err != nil {
			t.Fatal(err)
		}
	}
}

var errPayloadMismatch = &payloadMismatchError{}

type payloadMismatchError struct{}

func (*payloadMismatchError) Error() string { return "payload mismatch" }
