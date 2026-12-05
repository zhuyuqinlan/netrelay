package registry

import (
	"testing"

	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
)

func testDevice(id, token string, owners ...string) config.ServerDevice {
	return config.ServerDevice{
		ID:    id,
		Name:  id,
		Token: token,
		Permissions: config.Permissions{
			AllowedOwners: owners,
		},
	}
}

func TestApplyDevicesUpdatesPermissionsAndServices(t *testing.T) {
	a := testDevice("dev_a", "tok-a", "*")
	b := testDevice("dev_b", "tok-b", "dev_other")

	reg := New([]config.ServerDevice{a, b}, 4)
	svc, _, err := reg.Publish(a.ID, protocol.ServicePublish{
		Name:           "web",
		Target:         "127.0.0.1:8080",
		Access:         "public",
		AllowedDevices: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reg.CanAccess(b.ID, svc) {
		t.Fatal("B should not access before ACL update")
	}

	// 把 B 的设备级 allowed_owners 改为 *。
	removed := reg.ApplyDevices([]config.ServerDevice{a, testDevice("dev_b", "tok-b2", "*")}, 4)
	if len(removed) != 0 {
		t.Fatalf("unexpected removed sessions: %d", len(removed))
	}
	if !reg.CanAccess(b.ID, svc) {
		t.Fatal("B should access after ACL update")
	}
	info, ok := reg.Lookup(b.ID)
	if !ok || info.Token != "tok-b2" {
		t.Fatalf("token not updated: %+v", info)
	}

	// 删除 A 后，其服务应从注册表消失。
	reg.ApplyDevices([]config.ServerDevice{testDevice("dev_b", "tok-b2", "*")}, 4)
	if _, ok := reg.Service(svc.ID); ok {
		t.Fatal("service of removed device should be deleted")
	}
	if c := reg.Counts(); c.Devices != 1 || c.Services != 0 {
		t.Fatalf("unexpected counts: %+v", c)
	}
}
