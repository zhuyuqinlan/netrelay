package logging

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Entry 是一条被缓冲的日志记录。
type Entry struct {
	Time    time.Time      `json:"time"`
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// 默认容量与查询上限。
const (
	defaultRingCapacity = 2000
	defaultQueryLimit   = 200
	maxQueryLimit       = 2000
)

// Ring 是固定容量的日志环形缓冲，实现为 slog.Handler 的旁路记录器。
//
// Ring 本身不进行任何 I/O，只保存最近写入的记录；满后覆盖最旧记录。
// 所有方法均可并发调用。
type Ring struct {
	mu       sync.RWMutex
	capacity int
	buf      []Entry // 长度不超过 capacity
	next     int     // 下一次写入位置（仅在 buf 已满时有意义）
}

// NewRing 创建指定容量的环形缓冲。
// capacity <= 0 时使用默认容量 2000；容量最小为 1。
func NewRing(capacity int) *Ring {
	if capacity <= 0 {
		capacity = defaultRingCapacity
	}
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{
		capacity: capacity,
		buf:      make([]Entry, 0, capacity),
	}
}

// add 写入一条记录，满后覆盖最旧记录。调用方无需持有锁。
func (r *Ring) add(e Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.buf) < r.capacity {
		r.buf = append(r.buf, e)
		if len(r.buf) == r.capacity {
			r.next = 0
		}
		return
	}
	// 已满：覆盖最旧位置，并前移写入位置。
	r.buf[r.next] = e
	r.next = (r.next + 1) % r.capacity
}

// Query 返回不早于 minLevel 的最近 limit 条，按时间从旧到新。
// minLevel 为空时不过滤；limit <= 0 时默认 200，最大 2000。
func (r *Ring) Query(minLevel string, limit int) []Entry {
	if r == nil {
		return []Entry{}
	}
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}

	min := parseLevel(minLevel)
	filter := minLevel != ""

	r.mu.RLock()
	defer r.mu.RUnlock()

	total := len(r.buf)
	if total == 0 {
		// 返回非 nil 空切片，保证 JSON 编码为 [] 而不是 null。
		return []Entry{}
	}

	// 按从旧到新的顺序遍历：未满时从 0 开始，已满时从 next 开始。
	start := 0
	if total == r.capacity {
		start = r.next
	}

	out := make([]Entry, 0, limit)
	for i := 0; i < total; i++ {
		e := r.buf[(start+i)%r.capacity]
		if filter {
			if lvl := parseLevel(e.Level); lvl < min {
				continue
			}
		}
		out = append(out, e)
	}

	// 只保留最近 limit 条。
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// Wrap 用 Ring 包装真实 handler：日志既写入 next，也旁路记录到 Ring。
// next 为 nil 时仅记录到 Ring。
func (r *Ring) Wrap(next slog.Handler) slog.Handler {
	if r == nil {
		return next
	}
	return &ringHandler{ring: r, next: next}
}

// ringHandler 是 Ring 的 slog.Handler 包装，保留 WithAttrs/WithGroup 语义。
type ringHandler struct {
	ring   *Ring
	next   slog.Handler
	attrs  []slog.Attr // 已经按 groups 包装过的附加属性
	groups []string
}

// Enabled 委托给 next；没有 next 时全部启用。
func (h *ringHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.next == nil {
		return true
	}
	return h.next.Enabled(ctx, level)
}

// Handle 先把记录写入 Ring（无 I/O），再交给 next。
func (h *ringHandler) Handle(ctx context.Context, rec slog.Record) error {
	recAttrs := make([]slog.Attr, 0, rec.NumAttrs())
	rec.Attrs(func(a slog.Attr) bool {
		recAttrs = append(recAttrs, a)
		return true
	})

	all := make([]slog.Attr, 0, len(h.attrs)+len(recAttrs))
	all = append(all, h.attrs...)
	all = append(all, wrapGroups(h.groups, recAttrs)...)

	h.ring.add(Entry{
		Time:    rec.Time,
		Level:   levelString(rec.Level),
		Message: rec.Message,
		Attrs:   attrsToMap(all),
	})

	if h.next == nil {
		return nil
	}
	return h.next.Handle(ctx, rec)
}

// WithAttrs 保留属性，并同步给 next。
func (h *ringHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	nh := &ringHandler{
		ring:   h.ring,
		next:   h.next,
		attrs:  make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs)),
		groups: h.groups,
	}
	copy(nh.attrs, h.attrs)
	nh.attrs = append(nh.attrs, wrapGroups(h.groups, attrs)...)
	if nh.next != nil {
		nh.next = nh.next.WithAttrs(attrs)
	}
	return nh
}

// WithGroup 记录分组名，并同步给 next。
func (h *ringHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	nh := &ringHandler{
		ring:   h.ring,
		next:   h.next,
		attrs:  h.attrs,
		groups: append(append([]string(nil), h.groups...), name),
	}
	if nh.next != nil {
		nh.next = nh.next.WithGroup(name)
	}
	return nh
}

// wrapGroups 把属性依次包进嵌套的 slog.Group。
func wrapGroups(groups []string, attrs []slog.Attr) []slog.Attr {
	if len(groups) == 0 || len(attrs) == 0 {
		return attrs
	}
	for i := len(groups) - 1; i >= 0; i-- {
		args := make([]any, len(attrs))
		for j, a := range attrs {
			args[j] = a
		}
		attrs = []slog.Attr{slog.Group(groups[i], args...)}
	}
	return attrs
}

// attrsToMap 把属性转换为 map，Group 递归展平为嵌套 map。
func attrsToMap(attrs []slog.Attr) map[string]any {
	m := make(map[string]any, len(attrs))
	for _, a := range attrs {
		addAttr(m, a)
	}
	return m
}

func addAttr(m map[string]any, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Key == "" {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		sub := attrsToMap(a.Value.Group())
		if existing, ok := m[a.Key].(map[string]any); ok {
			for k, v := range sub {
				existing[k] = v
			}
			return
		}
		m[a.Key] = sub
		return
	}
	m[a.Key] = a.Value.Any()
}

// levelString 把 slog 级别转换为小写字符串。
func levelString(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "error"
	case l >= slog.LevelWarn:
		return "warn"
	case l >= slog.LevelInfo:
		return "info"
	default:
		return "debug"
	}
}

// parseLevel 把级别字符串转换为 slog.Level；无法识别时返回 LevelDebug。
func parseLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelDebug
	}
}
