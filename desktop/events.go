package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
)

// eventLoop 周期刷新并向前端推送状态、服务、设备与映射事件。
func (s *Service) eventLoop(ctx context.Context, core *clientcore.Core) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	statsTicker := time.NewTicker(2 * time.Second)
	defer statsTicker.Stop()
	tick := 0

	lastState := ""
	lastServices := ""
	lastDevices := ""
	lastMappings := ""

	// 等待 Wails 运行时启动后再推送事件，避免事件早于前端订阅。
	select {
	case <-s.appReady:
	case <-ctx.Done():
		return
	}

	emit := func(name string, payload any) {
		if s.app == nil {
			return
		}
		s.app.Event.Emit(name, payload)
	}
	emitState := func() {
		st := core.Status()
		key := fmt.Sprintf("%t|%s", st.Online, st.SessionID)
		if key == lastState {
			return
		}
		lastState = key
		emit("event.state", st)
	}
	emitLists := func() {
		if core.Online() {
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := core.RefreshServices(rctx); err == nil {
				_ = core.RefreshDevices(rctx)
			}
			cancel()
		}
		if key := fingerprint(core.Services()); key != lastServices {
			lastServices = key
			emit("event.services", map[string]any{"services": core.Services()})
		}
		if key := fingerprint(core.Devices()); key != lastDevices {
			lastDevices = key
			emit("event.devices", map[string]any{"devices": core.Devices()})
		}
		if key := fingerprint(core.Mappings()); key != lastMappings {
			lastMappings = key
			emit("event.mappings", map[string]any{"mappings": core.Mappings()})
		}
	}

	emitState()
	emitLists()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick++
			emitState()
			if tick%5 == 0 {
				emitLists()
			}
		case <-statsTicker.C:
			emit("event.stats", core.Status())
		}
	}
}

func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
