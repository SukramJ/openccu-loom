// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package observability

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// SpanExporter receives finished spans. Implementations MUST NOT block —
// Span.End is on the hot path; buffer and return immediately.
type SpanExporter interface {
	ExportSpan(*Span)
	Shutdown(ctx context.Context) error
}

// spanExporter holds the process-wide exporter. nil means export is
// disabled (the default). Stored as *SpanExporter so atomic.Pointer
// can distinguish "unset" (nil pointer) from "exporter is nil interface".
var spanExporter atomic.Pointer[SpanExporter]

// SetSpanExporter installs (or, when nil, removes) the process-wide span
// exporter. Returns the previous exporter. Default is nil (export disabled).
// The call is safe for concurrent use; the swap is atomic.
func SetSpanExporter(e SpanExporter) SpanExporter {
	var p *SpanExporter
	if e != nil {
		p = &e
	}
	prev := spanExporter.Swap(p)
	if prev == nil {
		return nil
	}
	return *prev
}

// Span represents a single unit of work in a distributed trace. Spans
// form a tree: each span carries the trace_id of its root and, when
// nested, the span_id of its parent.
type Span struct {
	// Name is a human-readable label for the operation.
	Name string
	// TraceID is shared by every span in the same trace tree.
	TraceID string
	// SpanID is the unique identifier of this span.
	SpanID string
	// ParentSpanID is the SpanID of the parent, or "" for root spans.
	ParentSpanID string
	// StartedAt records when the span was created.
	StartedAt time.Time
	// EndedAt holds the time the span was ended, or zero if still active.
	EndedAt time.Time

	mu         sync.Mutex
	attributes map[string]any
	events     []spanEvent
	kind       SpanKind
	links      []SpanLink
	failed     bool
	statusMsg  string
}

// SpanKind is a span's role in an exchange with a peer, as OTLP names it.
type SpanKind uint8

// Span kinds. The zero value is internal work.
const (
	// SpanKindInternal is work inside the daemon.
	SpanKindInternal SpanKind = iota
	// SpanKindServer is work a peer asked for.
	SpanKindServer
	// SpanKindClient is work the daemon asks a peer for.
	SpanKindClient
)

// SpanLink names a span that caused this one without being its parent.
type SpanLink struct {
	TraceID string
	SpanID  string
}

// Exporting reports whether a span exporter is installed, so a producer
// can skip building attributes nobody will receive.
func Exporting() bool { return spanExporter.Load() != nil }

// SetKind sets the span's role. Thread-safe.
func (s *Span) SetKind(k SpanKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kind = k
}

// Kind returns the span's role.
func (s *Span) Kind() SpanKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kind
}

// AddLink records a span that caused this one. Thread-safe.
func (s *Span) AddLink(l SpanLink) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links = append(s.links, l)
}

// Links returns a copy of the span's links.
func (s *Span) Links() []SpanLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SpanLink(nil), s.links...)
}

// Fail marks the span as failed with msg as its status message.
// Thread-safe.
func (s *Span) Fail(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed, s.statusMsg = true, msg
}

// Status reports whether the span failed and with which message.
func (s *Span) Status() (failed bool, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed, s.statusMsg
}

type spanEvent struct {
	At         time.Time
	Name       string
	Attributes map[string]any
}

// IsRoot reports whether this is a root span (no parent).
func (s *Span) IsRoot() bool { return s.ParentSpanID == "" }

// DurationMS returns the span duration in milliseconds, or -1 when the
// span has not yet ended.
func (s *Span) DurationMS() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.EndedAt.IsZero() {
		return -1
	}
	return float64(s.EndedAt.Sub(s.StartedAt).Milliseconds())
}

// SetAttribute sets a key-value attribute on the span. Thread-safe.
func (s *Span) SetAttribute(key string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attributes == nil {
		s.attributes = make(map[string]any)
	}
	s.attributes[key] = value
}

// Attributes returns a copy of the current attribute map.
func (s *Span) Attributes() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any, len(s.attributes))
	maps.Copy(out, s.attributes)
	return out
}

// SpanEvent is a single timestamped event recorded on a span.
type SpanEvent struct {
	At         time.Time
	Name       string
	Attributes map[string]any
}

// Events returns a copy of all events recorded on the span. The
// returned slice and each entry's Attributes map are independent copies
// so callers may hold them past the span's lifetime.
func (s *Span) Events() []SpanEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return nil
	}
	out := make([]SpanEvent, len(s.events))
	for i, e := range s.events {
		attrs := make(map[string]any, len(e.Attributes))
		maps.Copy(attrs, e.Attributes)
		out[i] = SpanEvent{At: e.At, Name: e.Name, Attributes: attrs}
	}
	return out
}

// AddEvent records a timestamped event within the span.
func (s *Span) AddEvent(name string, attrs map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, spanEvent{At: time.Now(), Name: name, Attributes: attrs})
}

// End marks the span as finished; a second call does nothing. If a SpanExporter is registered via
// SetSpanExporter, the finished span is handed to it after the lock is
// released. The exporter call is non-blocking by contract (implementations
// buffer and return immediately), so End remains safe on the hot path.
func (s *Span) End() {
	s.mu.Lock()
	if !s.EndedAt.IsZero() {
		s.mu.Unlock()
		return
	}
	s.EndedAt = time.Now()
	s.mu.Unlock()

	if p := spanExporter.Load(); p != nil {
		(*p).ExportSpan(s)
	}
}

// String returns a short human-readable representation.
func (s *Span) String() string {
	return fmt.Sprintf("Span(%s trace=%s id=%s parent=%s)", s.Name, s.TraceID[:min(8, len(s.TraceID))], s.SpanID, s.ParentSpanID)
}

// --------------------------------------------------------------------------
// context key
// --------------------------------------------------------------------------

type spanCtxKey struct{}

// --------------------------------------------------------------------------
// Public functions
// --------------------------------------------------------------------------

// StartSpan creates a new Span, optionally inheriting the trace from a
// parent span stored in ctx. The span is stored in the returned context
// so that nested calls to [StartSpan] automatically become children.
//
// The caller is responsible for calling [Span.End] (typically via defer).
// Use the returned context for all downstream work so that child spans
// inherit the trace.
func StartSpan(ctx context.Context, name string, attrs map[string]any) (*Span, context.Context) {
	parent, _ := GetCurrentSpan(ctx)
	var traceID, parentID string
	if parent != nil {
		traceID = parent.TraceID
		parentID = parent.SpanID
	} else {
		// 128-bit random ID (W3C Trace Context shape, [hmreqctx.NewTraceID])
		// rather than a UUID: a UUID's version/variant nibbles carry no
		// entropy, and truncating one (as SpanID used to) shrinks the
		// collision-resistant space further still.
		traceID = hmreqctx.NewTraceID()
	}
	sp := &Span{
		Name:    name,
		TraceID: traceID,
		// 64-bit random ID, matching [hmreqctx.NewSpanID] — a truncated-UUID
		// span id only carried 32 bits of entropy, making birthday-bound
		// collisions likely after tens of thousands of spans.
		SpanID:       hmreqctx.NewSpanID(),
		ParentSpanID: parentID,
		StartedAt:    time.Now(),
	}
	for k, v := range attrs {
		sp.SetAttribute(k, v)
	}
	return sp, SetCurrentSpan(ctx, sp)
}

// GetCurrentSpan returns the active [Span] stored in ctx, or nil when
// no span is present.
func GetCurrentSpan(ctx context.Context) (*Span, bool) {
	sp, ok := ctx.Value(spanCtxKey{}).(*Span)
	return sp, ok && sp != nil
}

// GetCurrentTraceID returns the trace ID of the active span in ctx, or
// "" when none is present.
func GetCurrentTraceID(ctx context.Context) string {
	if sp, ok := GetCurrentSpan(ctx); ok {
		return sp.TraceID
	}
	return ""
}

// SetCurrentSpan stores sp in ctx and returns the enriched context.
func SetCurrentSpan(ctx context.Context, sp *Span) context.Context {
	return context.WithValue(ctx, spanCtxKey{}, sp)
}

// ResetCurrentSpan removes the active span from ctx.
func ResetCurrentSpan(ctx context.Context) context.Context {
	return context.WithValue(ctx, spanCtxKey{}, (*Span)(nil))
}
