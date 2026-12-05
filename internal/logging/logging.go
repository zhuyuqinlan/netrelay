// Package logging 统一 slog 配置。
package logging

import (
	"log/slog"
	"os"
	"strings"

	"github.com/zhuyuqinlan/netrelay/internal/config"
)

// New 根据配置创建日志器。
func New(cfg config.LogConfig, component string) *slog.Logger {
	return slog.New(newHandler(cfg)).With("component", component)
}

// NewWithRing 与 New 相同，但额外把日志写入 ring（ring 可为 nil）。
func NewWithRing(cfg config.LogConfig, component string, ring *Ring) *slog.Logger {
	h := newHandler(cfg)
	if ring != nil {
		h = ring.Wrap(h)
	}
	return slog.New(h).With("component", component)
}

// newHandler 根据配置构造底层 handler。
func newHandler(cfg config.LogConfig) slog.Handler {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if strings.EqualFold(cfg.Format, "json") {
		return slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.NewTextHandler(os.Stderr, opts)
}
