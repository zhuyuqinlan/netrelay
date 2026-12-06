package registry

import (
	"testing"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/session"
)

func TestRegisterBindTakeoverAndUnbind(t *testing.T) {
	reg := New()
	s1 := &session.Session{}
	s2 := &session.Session{}

	if _, err := reg.Register("dev_a", "A", s1, 4, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.IDByName("A"); !ok {
		t.Fatal("A should be registered by name")
	}
	if id, ok := reg.IDByName("A"); !ok || id != "dev_a" {
		t.Fatalf("IDByName = %q, %v", id, ok)
	}

	// 同名连接默认接管，返回旧会话。
	old, err := reg.Register("dev_a2", "A", s2, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	if old != s1 {
		t.Fatal("expected old session to be returned for takeover")
	}
	if id, _ := reg.IDByName("A"); id != "dev_a2" {
		t.Fatalf("A should now map to dev_a2, got %q", id)
	}

	// 关闭接管开关时拒绝同名连接。
	if _, err := reg.Register("dev_a3", "A", &session.Session{}, 4, false); err != ErrTakeover {
		t.Fatalf("expected ErrTakeover, got %v", err)
	}

	if !reg.Unbind("dev_a2", s2) {
		t.Fatal("unbind should succeed")
	}
	if _, ok := reg.IDByName("A"); ok {
		t.Fatal("A should be removed after unbind")
	}
	if c := reg.Counts(); c.Devices != 0 {
		t.Fatalf("unexpected counts: %+v", c)
	}
}

func TestPublishAndListServices(t *testing.T) {
	reg := New()
	s := &session.Session{}
	if _, err := reg.Register("dev_a", "A", s, 2, true); err != nil {
		t.Fatal(err)
	}

	svc, state, err := reg.Publish("dev_a", protocol.ServicePublish{
		Name:   "web",
		Target: "127.0.0.1:8080",
	})
	if err != nil {
		t.Fatal(err)
	}
	if state != "published" {
		t.Fatalf("state = %q", state)
	}

	list := reg.ListServices("dev_a", true)
	if len(list) != 1 || list[0].ServiceID != svc.ID || list[0].DeviceName != "A" {
		t.Fatalf("unexpected services: %+v", list)
	}

	// 超出 max_services 应失败。
	if _, _, err := reg.Publish("dev_a", protocol.ServicePublish{Name: "web2", Target: "127.0.0.1:8081"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reg.Publish("dev_a", protocol.ServicePublish{Name: "web3", Target: "127.0.0.1:8082"}); err == nil {
		t.Fatal("expected too many services error")
	}

	if err := reg.Unpublish("dev_a", svc.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Service(svc.ID); ok {
		t.Fatal("service should be gone")
	}

	if !reg.Unbind("dev_a", s) {
		t.Fatal("unbind should succeed")
	}
	if len(reg.ListServices("dev_a", true)) != 0 {
		t.Fatal("services of unbound device should be removed")
	}
}
