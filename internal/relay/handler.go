// Package relay 实现服务端的服务目录控制与逻辑流配对。
package relay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/registry"
	"github.com/zhuyuqinlan/netrelay/internal/session"
)

// Handler 处理服务端控制消息与入站流。
type Handler struct {
	reg       *registry.Registry
	log       *slog.Logger
	maxOpen   int64
	openCount atomic.Int64
	openTotal atomic.Uint64
	rejected  atomic.Uint64
}

// New 创建 Handler。
func New(reg *registry.Registry, maxOpen int64, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	if maxOpen <= 0 {
		maxOpen = 1024
	}
	return &Handler{reg: reg, log: log, maxOpen: maxOpen}
}

// HandleControl 实现 session.ControlHandler。
func (h *Handler) HandleControl(s *session.Session, t protocol.Type, payload []byte) {
	switch t {
	case protocol.TypeServicePublish:
		h.publish(s, payload)
	case protocol.TypeServiceRemove:
		h.unpublish(s, payload)
	case protocol.TypeServiceList:
		h.services(s, payload)
	case protocol.TypeDeviceList:
		h.devices(s, payload)
	case protocol.TypeStats:
		h.stats(s, payload)
	default:
		h.log.Debug("control frame ignored", "type", t, "device", s.DeviceID())
	}
}

func (h *Handler) publish(s *session.Session, payload []byte) {
	var p protocol.ServicePublish
	if err := protocol.DecodePayload(payload, &p); err != nil {
		h.error(s, p.ReqID, protocol.CodeBadRequest, "invalid publish payload")
		return
	}
	svc, state, err := h.reg.Publish(s.DeviceID(), p)
	if err != nil {
		h.error(s, p.ReqID, registry.CodeOf(err), err.Error())
		return
	}
	_ = s.SendControl(protocol.TypePublishOK, protocol.ServicePublishOK{
		ReqID:     p.ReqID,
		ServiceID: svc.ID,
		Name:      svc.Name,
		State:     state,
		UpdatedAt: svc.UpdatedAt.Unix(),
	})
}

func (h *Handler) unpublish(s *session.Session, payload []byte) {
	var p protocol.ServiceUnpublish
	if err := protocol.DecodePayload(payload, &p); err != nil {
		h.error(s, 0, protocol.CodeBadRequest, "invalid unpublish payload")
		return
	}
	if err := h.reg.Unpublish(s.DeviceID(), p.ServiceID); err != nil {
		h.error(s, p.ReqID, registry.CodeOf(err), err.Error())
		return
	}
	_ = s.SendControl(protocol.TypeRemoveOK, protocol.ServiceUnpublishOK{
		ReqID:     p.ReqID,
		ServiceID: p.ServiceID,
		State:     "unpublished",
	})
}

func (h *Handler) services(s *session.Session, payload []byte) {
	var p protocol.ServiceList
	if err := protocol.DecodePayload(payload, &p); err != nil {
		h.error(s, 0, protocol.CodeBadRequest, "invalid service list payload")
		return
	}
	limit := p.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	all := h.reg.ListServices(s.DeviceID(), p.IncludeSelf)
	start := p.Offset
	if start < 0 {
		start = 0
	}
	if start > len(all) {
		start = len(all)
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	var next *int
	if end < len(all) {
		n := end
		next = &n
	}
	_ = s.SendControl(protocol.TypeServiceListRes, protocol.ServiceListResult{
		ReqID:      p.ReqID,
		Services:   all[start:end],
		NextOffset: next,
	})
}

func (h *Handler) devices(s *session.Session, payload []byte) {
	var p protocol.DeviceList
	_ = protocol.DecodePayload(payload, &p)
	limit := p.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	all := h.reg.Devices()
	start := p.Offset
	if start < 0 {
		start = 0
	}
	if start > len(all) {
		start = len(all)
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	var next *int
	if end < len(all) {
		n := end
		next = &n
	}
	_ = s.SendControl(protocol.TypeDeviceListRes, protocol.DeviceListResult{
		ReqID:      p.ReqID,
		Devices:    all[start:end],
		NextOffset: next,
	})
}

func (h *Handler) stats(s *session.Session, payload []byte) {
	var p protocol.Stats
	_ = protocol.DecodePayload(payload, &p)
	st := s.Stats()
	_ = s.SendControl(protocol.TypeStatsResult, protocol.StatsResult{
		ReqID:         p.ReqID,
		DeviceID:      s.DeviceID(),
		UptimeMS:      st.UptimeMS,
		StreamsOpen:   int(st.StreamsOpen),
		StreamsTotal:  st.StreamsTotal,
		BytesUp:       uint64(st.BytesIn),
		BytesDown:     uint64(st.BytesOut),
		StreamRejects: st.Rejects,
	})
}

func (h *Handler) error(s *session.Session, reqID uint64, code protocol.ErrorCode, msg string) {
	_ = s.SendControl(protocol.TypeError, protocol.Error{
		ReqID:   reqID,
		Code:    int(code),
		Message: msg,
	})
}

// HandleOpen 实现 session.OpenHandler。
func (h *Handler) HandleOpen(s *session.Session, inbound *session.Stream, open protocol.OpenStream) {
	if open.ServiceID == "" {
		h.reject(inbound, protocol.CodeBadRequest, "service_id is required")
		return
	}
	svc, ok := h.reg.Service(open.ServiceID)
	if !ok {
		h.reject(inbound, protocol.CodeNotFound, "service not found")
		return
	}
	if !h.reg.CanAccess(s.DeviceID(), svc) {
		h.reject(inbound, protocol.CodeForbidden, "access denied")
		return
	}
	target, ok := h.reg.Session(svc.DeviceID)
	if !ok {
		h.reject(inbound, protocol.CodeOffline, "service owner is offline")
		return
	}
	if h.openCount.Add(1) > h.maxOpen {
		h.openCount.Add(-1)
		h.reject(inbound, protocol.CodeLimitExceeded, "server stream limit reached")
		return
	}

	payload := protocol.OpenStream{
		ServiceID:        svc.ID,
		ServiceName:      svc.Name,
		MappingID:        open.MappingID,
		OriginDeviceID:   s.DeviceID(),
		OriginDeviceName: h.reg.Name(s.DeviceID()),
		OriginStreamID:   inbound.ID(),
		OpenedAt:         time.Now().Unix(),
	}
	timeout := time.Duration(s.Limits().OpenTimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	outbound, err := target.OpenStream(ctx, payload)
	if err != nil {
		h.openCount.Add(-1)
		code := protocol.CodeInternal
		var rej *session.RejectError
		switch {
		case errors.As(err, &rej):
			code = rej.Code
		case errors.Is(err, session.ErrTimeout):
			code = protocol.CodeTimeout
		case errors.Is(err, session.ErrClosed):
			code = protocol.CodeOffline
		case errors.Is(err, session.ErrLimit):
			code = protocol.CodeLimitExceeded
		}
		h.reject(inbound, code, err.Error())
		return
	}
	if err := inbound.Accept(); err != nil {
		_ = outbound.Close()
		h.openCount.Add(-1)
		return
	}
	h.openTotal.Add(1)
	h.log.Info("relay: stream paired", "service", svc.ID, "from", s.DeviceID(), "to", svc.DeviceID, "stream", inbound.ID())
	go func() {
		Pipe(inbound, outbound)
		h.openCount.Add(-1)
	}()
}

func (h *Handler) reject(st *session.Stream, code protocol.ErrorCode, msg string) {
	h.rejected.Add(1)
	_ = st.Reject(code, msg)
}

// Pipe 双向转发两个流，并在每个方向结束时半关闭目标。
func Pipe(a, b io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	go copyOneWay(a, b, done)
	go copyOneWay(b, a, done)
	<-done
	<-done
	_ = a.Close()
	_ = b.Close()
}

func copyOneWay(dst, src io.ReadWriter, done chan<- struct{}) {
	_, err := io.Copy(dst, src)
	closeWrite(dst, err)
	done <- struct{}{}
}

func closeWrite(w io.Writer, copyErr error) {
	if copyErr != nil {
		if c, ok := w.(io.Closer); ok {
			_ = c.Close()
		}
		return
	}
	if hc, ok := w.(interface{ CloseWrite() error }); ok {
		_ = hc.CloseWrite()
		return
	}
	if c, ok := w.(io.Closer); ok {
		_ = c.Close()
	}
}
