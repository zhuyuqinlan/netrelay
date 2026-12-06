package registry

import (
	"testing"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/session"
)

func TestRegisterBindTakeoverAndUnbind(t *testing.T) {
	reg := New()
	s1 := &session.Session{}
	s2 := &session.Session{}

	if _, err := reg.Register("dev_a", "A", s1, 4, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.IDByName("A"); !ok {
		t.Fatal("A should be registered by name")
	}
	if id, ok := reg.IDByName("A"); !ok || id != "dev_a" {
		t.Fatalf("IDByName = %q, %v", id, ok)
	}

	// 同名连接默认接管，返回旧会话。
	old, err := reg.Register("dev_a2", "A", s2, 4, 0, true)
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
	if _, err := reg.Register("dev_a3", "A", &session.Session{}, 4, 0, false); err != ErrTakeover {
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

func TestRegisterDeviceLimit(t *testing.T) {
	reg := New()
	if _, err := reg.Register("dev_a", "A", &session.Session{}, 4, 2, true); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register("dev_b", "B", &session.Session{}, 4, 2, true); err != nil {
		t.Fatal(err)
	}
	// 达到上限后新设备被拒绝。
	if _, err := reg.Register("dev_c", "C", &session.Session{}, 4, 2, true); err != ErrDeviceLimit {
		t.Fatalf("expected ErrDeviceLimit, got %v", err)
	}
	// 同名接管不占用新名额。
	if _, err := reg.Register("dev_a2", "A", &session.Session{}, 4, 2, true); err != nil {
		t.Fatalf("takeover should still succeed at limit: %v", err)
	}
}

func TestTouchUpdatesLastSeen(t *testing.T) {
	reg := New()
	if _, err := reg.Register("dev_a", "A", &session.Session{}, 4, 0, true); err != nil {
		t.Fatal(err)
	}
	_, before := reg.DeviceStatus("dev_a")
	time.Sleep(2 * time.Millisecond)
	reg.Touch("dev_a")
	_, after := reg.DeviceStatus("dev_a")
	if !after.After(before) {
		t.Fatalf("Touch 未更新 LastSeen: before=%v after=%v", before, after)
	}
}

func TestPublishAndListServices(t *testing.T) {
	reg := New()
	s := &session.Session{}
	if _, err := reg.Register("dev_a", "A", s, 2, 0, true); err != nil {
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
