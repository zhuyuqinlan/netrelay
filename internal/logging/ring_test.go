package logging

import (
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/zhuyuqinlan/netrelay/internal/config"
)

// testLogger 返回一个丢弃输出、级别为 debug 的日志器。
func testLogger(r *Ring) *slog.Logger {
	return slog.New(r.Wrap(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	})))
}

func TestQueryEmptyReturnsNonNil(t *testing.T) {
	r := NewRing(4)
	got := r.Query("", 0)
	if got == nil {
		t.Fatal("空 Ring 的 Query 必须返回非 nil 切片，否则 JSON 会编码为 null")
	}
	if len(got) != 0 {
		t.Fatalf("expected empty, got %d", len(got))
	}
	if b, err := json.Marshal(got); err != nil || string(b) != "[]" {
		t.Fatalf("空结果 JSON 应为 []，得到 %s (err=%v)", b, err)
	}
}

// TestQueryBasicOrder 覆盖基本写入与 Query 顺序。
func TestQueryBasicOrder(t *testing.T) {
	r := NewRing(10)
	log := testLogger(r)

	log.Info("one")
	log.Warn("two")
	log.Error("three")

	got := r.Query("", 0)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	wantMsgs := []string{"one", "two", "three"}
	wantLevels := []string{"info", "warn", "error"}
	for i, e := range got {
		if e.Message != wantMsgs[i] {
			t.Errorf("entry %d message = %q, want %q", i, e.Message, wantMsgs[i])
		}
		if e.Level != wantLevels[i] {
			t.Errorf("entry %d level = %q, want %q", i, e.Level, wantLevels[i])
		}
		if e.Time.IsZero() {
			t.Errorf("entry %d time is zero", i)
		}
	}
}

// TestCapacityOverwritesOldest 覆盖容量满后覆盖最旧记录。
func TestCapacityOverwritesOldest(t *testing.T) {
	r := NewRing(2)
	log := testLogger(r)

	log.Info("a")
	log.Info("b")
	log.Info("c")

	got := r.Query("", 0)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Message != "b" || got[1].Message != "c" {
		t.Fatalf("messages = %q,%q, want b,c", got[0].Message, got[1].Message)
	}

	// 继续覆盖，验证环形索引正确回绕。
	log.Info("d")
	got = r.Query("", 0)
	if len(got) != 2 || got[0].Message != "c" || got[1].Message != "d" {
		t.Fatalf("messages after wrap = %v, want c,d", []string{got[0].Message, got[1].Message})
	}
}

// TestLevelFilter 覆盖级别过滤：warn 只返回 warn/error。
func TestLevelFilter(t *testing.T) {
	r := NewRing(10)
	log := testLogger(r)

	log.Debug("d")
	log.Info("i")
	log.Warn("w")
	log.Error("e")

	got := r.Query("warn", 0)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Level != "warn" || got[1].Level != "error" {
		t.Fatalf("levels = %q,%q, want warn,error", got[0].Level, got[1].Level)
	}

	// 空 minLevel 不过滤。
	if all := r.Query("", 0); len(all) != 4 {
		t.Fatalf("unfiltered len = %d, want 4", len(all))
	}
}

// TestWithAttrsPreserved 覆盖 With 附加属性与 Group 展平。
func TestWithAttrsPreserved(t *testing.T) {
	r := NewRing(10)
	log := testLogger(r)

	log.With("session", "s1").Info("hello", "k", "v")

	got := r.Query("", 0)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if got[0].Attrs["session"] != "s1" {
		t.Errorf("session = %v, want s1", got[0].Attrs["session"])
	}
	if got[0].Attrs["k"] != "v" {
		t.Errorf("k = %v, want v", got[0].Attrs["k"])
	}

	// Group 应展平为嵌套 map。
	log.WithGroup("g").With("a", 1).Info("grouped", "b", 2)
	got = r.Query("", 0)
	last := got[len(got)-1]
	g, ok := last.Attrs["g"].(map[string]any)
	if !ok {
		t.Fatalf("g = %T, want map[string]any", last.Attrs["g"])
	}
	if g["a"] != int64(1) || g["b"] != int64(2) {
		t.Errorf("group attrs = %v, want a=1 b=2", g)
	}
}

// TestLimitBoundaries 覆盖 limit 边界。
func TestLimitBoundaries(t *testing.T) {
	r := NewRing(10)
	log := testLogger(r)
	for i := 0; i < 10; i++ {
		log.Info("m", "i", i)
	}

	// limit<=0 使用默认 200，返回全部 10 条。
	if got := r.Query("", 0); len(got) != 10 {
		t.Fatalf("limit 0 len = %d, want 10", len(got))
	}
	if got := r.Query("", -5); len(got) != 10 {
		t.Fatalf("limit -5 len = %d, want 10", len(got))
	}

	// 只保留最近 3 条。
	got := r.Query("", 3)
	if len(got) != 3 {
		t.Fatalf("limit 3 len = %d, want 3", len(got))
	}
	if got[0].Attrs["i"] != int64(7) || got[2].Attrs["i"] != int64(9) {
		t.Fatalf("limit 3 i = %v..%v, want 7..9", got[0].Attrs["i"], got[2].Attrs["i"])
	}

	// 超过上限时最多返回 2000 条。
	big := NewRing(2500)
	bigLog := testLogger(big)
	for i := 0; i < 2100; i++ {
		bigLog.Info("x")
	}
	if got := big.Query("", 5000); len(got) != 2000 {
		t.Fatalf("max limit len = %d, want 2000", len(got))
	}
}

// TestNewWithRingComponent 覆盖 NewWithRing 注入的 component 属性。
func TestNewWithRingComponent(t *testing.T) {
	r := NewRing(10)
	log := NewWithRing(config.LogConfig{Level: "error"}, "client", r)
	log.Error("boom")

	got := r.Query("", 0)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if got[0].Attrs["component"] != "client" {
		t.Fatalf("component = %v, want client", got[0].Attrs["component"])
	}
}

// TestConcurrentWriteAndQuery 在 -race 下验证并发安全。
func TestConcurrentWriteAndQuery(t *testing.T) {
	r := NewRing(128)
	log := testLogger(r)

	var wg sync.WaitGroup
	const writers = 8
	const perWriter = 200

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				log.With("writer", id).Info("concurrent", "i", i)
			}
		}(w)
	}

	for q := 0; q < 4; q++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_ = r.Query("", 50)
				_ = r.Query("warn", 0)
			}
		}()
	}

	wg.Wait()

	got := r.Query("", 0)
	if len(got) != 128 {
		t.Fatalf("len = %d, want 128", len(got))
	}
}
