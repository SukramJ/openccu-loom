// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// The rolling record's bounds. A report is the record's content at the
// cut; the bounds keep a long outage from growing the record without
// limit, the newest entries win.
const (
	maxTimeline = 256
	maxCalls    = 512
	maxLog      = 1024
)

// ring keeps the newest n entries.
type ring[T any] struct {
	buf  []T
	next int
	full bool
}

func newRing[T any](n int) *ring[T] { return &ring[T]{buf: make([]T, n)} }

func (r *ring[T]) add(v T) {
	r.buf[r.next] = v
	r.next = (r.next + 1) % len(r.buf)
	if r.next == 0 {
		r.full = true
	}
}

// items returns the entries oldest first.
func (r *ring[T]) items() []T {
	if !r.full {
		return append([]T(nil), r.buf[:r.next]...)
	}
	out := make([]T, 0, len(r.buf))
	out = append(out, r.buf[r.next:]...)
	return append(out, r.buf[:r.next]...)
}

// timelineEntry is one step of the record: a transition the recorder
// observed. Interface is the central-scoped interface id, "" for the
// central.
type timelineEntry struct {
	at        time.Time
	iface     string
	name      string
	result    string
	err       string
	durationM int64
}

// callEntry is one RPC call; Interface is the central-scoped id, "" for
// a call of the web side (JSON-RPC, ReGa).
type callEntry struct {
	call  hmapi.ReportCall
	iface string
}

// capture is the central's rolling record. It has its own lock, so the
// call observer and the log handler, which run on every call and every
// log line, never wait on the classifier.
type capture struct {
	mu       sync.Mutex
	timeline *ring[timelineEntry]
	calls    *ring[callEntry]
	log      *ring[hmapi.ReportLogRecord]
	// lastPong is the newest keep-alive round trip per interface.
	lastPong map[string]time.Duration
	// callOK counts the successful calls per interface since the
	// generation started: the passive proof that the CCU accepts the
	// central's account.
	callOK map[string]int
}

func newCapture() *capture {
	return &capture{
		timeline: newRing[timelineEntry](maxTimeline),
		calls:    newRing[callEntry](maxCalls),
		log:      newRing[hmapi.ReportLogRecord](maxLog),
		lastPong: map[string]time.Duration{},
		callOK:   map[string]int{},
	}
}

func (c *capture) step(e timelineEntry) {
	c.mu.Lock()
	c.timeline.add(e)
	c.mu.Unlock()
}

func (c *capture) pong(iface string, rtt time.Duration) {
	c.mu.Lock()
	c.lastPong[iface] = rtt
	c.mu.Unlock()
}

// CallObserver returns the observer that files every call of the central's
// connection on the record. ifaceID maps the interface process name a call
// carries onto the central-scoped interface id.
func (r *Recorder) CallObserver(ifaceID func(iface string) string) hmrpc.Observer {
	if r == nil {
		return hmrpc.NopObserver{}
	}
	return callObserver{r: r, c: r.capture, id: ifaceID, now: r.now}
}

type callObserver struct {
	r   *Recorder
	c   *capture
	id  func(string) string
	now func() time.Time
}

type callSpan struct {
	at    time.Time
	call  hmrpc.Context
	iface string
}

// Start implements [hmrpc.Observer].
func (o callObserver) Start(_ context.Context, call hmrpc.Context) hmrpc.Span {
	s := callSpan{at: o.now(), call: call}
	if call.Interface != "" && o.id != nil {
		s.iface = o.id(call.Interface)
	}
	return s
}

// End implements [hmrpc.Observer]. The call's parameters never reach the
// record: only its method, interface, duration and outcome.
func (o callObserver) End(span hmrpc.Span, res hmrpc.Result) {
	s, ok := span.(callSpan)
	if !ok || s.call.LongPoll {
		return
	}
	rc := hmapi.ReportCall{
		At:         s.at,
		Method:     s.call.Method,
		Interface:  s.call.Interface,
		DurationMS: res.Duration.Milliseconds(),
		Outcome:    "ok",
	}
	var fault *hmrpc.Fault
	switch {
	case res.Err == nil:
	case errors.As(res.Err, &fault):
		rc.Outcome = "fault"
		code := int(fault.Code)
		rc.FaultCode = &code
		rc.Error = fault.Message
	default:
		rc.Outcome = "error"
		rc.Error = res.Err.Error()
	}
	o.c.mu.Lock()
	o.c.calls.add(callEntry{call: rc, iface: s.iface})
	if res.Err == nil {
		o.c.callOK[s.iface]++
	}
	o.c.mu.Unlock()
	if res.Err == nil {
		o.r.observeCallOK(s.iface, s.call.Method)
	}
}

// LogHandler wraps inner so the record captures every record of the
// central's logger at debug level, whatever level inner passes on: a
// report carries the debug view of its window even on a host that logs
// at info.
func (r *Recorder) LogHandler(inner slog.Handler) slog.Handler {
	if r == nil {
		return inner
	}
	return &logHandler{inner: inner, c: r.capture}
}

type logHandler struct {
	inner slog.Handler
	c     *capture
	attrs []slog.Attr
	group string
}

// Enabled implements [slog.Handler]: the record wants debug.
func (h *logHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle implements [slog.Handler].
func (h *logHandler) Handle(ctx context.Context, rec slog.Record) error {
	lr := hmapi.ReportLogRecord{At: rec.Time, Level: rec.Level.String(), Message: rec.Message}
	attrs := map[string]string{}
	for _, a := range h.attrs {
		putAttr(attrs, "", a)
	}
	rec.Attrs(func(a slog.Attr) bool {
		putAttr(attrs, h.group, a)
		return true
	})
	if len(attrs) > 0 {
		lr.Attrs = attrs
	}
	h.c.mu.Lock()
	h.c.log.add(lr)
	h.c.mu.Unlock()
	if h.inner.Enabled(ctx, rec.Level) {
		return h.inner.Handle(ctx, rec)
	}
	return nil
}

// putAttr flattens a into m under its dotted key.
func putAttr(m map[string]string, prefix string, a slog.Attr) {
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			putAttr(m, key, g)
		}
		return
	}
	m[key] = v.String()
}

// WithAttrs implements [slog.Handler].
func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	nh := *h
	nh.inner = h.inner.WithAttrs(attrs)
	nh.attrs = make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	nh.attrs = append(nh.attrs, h.attrs...)
	for _, a := range attrs {
		if h.group != "" {
			a.Key = h.group + "." + a.Key
		}
		nh.attrs = append(nh.attrs, a)
	}
	return &nh
}

// WithGroup implements [slog.Handler].
func (h *logHandler) WithGroup(name string) slog.Handler {
	nh := *h
	nh.inner = h.inner.WithGroup(name)
	nh.group = strings.TrimPrefix(h.group+"."+name, ".")
	return &nh
}
