// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"math"
	"time"

	"thingfabric.dev/go-fabric/contract"

	"github.com/SukramJ/openccu-loom/internal/observability"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// matterTracer feeds go-fabric's spans (Interaction Model requests, the
// cluster call under an invoke or a write, PASE / CASE, MRP sends,
// subscription reports, commissioning) into the daemon's own tracer, so
// they reach the same OTLP export as every other span and a CCU write a
// Matter command causes is a child of that command's span.
//
// Each span is also stamped on the request context (trace_id, span_id,
// parent_span_id), which the log handler prints: a Matter log record and
// the CCU write it leads to carry the span they ran under whether or not
// an exporter is installed.
type matterTracer struct{}

var _ contract.Tracer = matterTracer{}

// StartSpan begins a span as the child of the daemon span ctx carries.
func (matterTracer) StartSpan(ctx context.Context, name string, start contract.SpanStart) (context.Context, contract.Span) {
	if ctx == nil {
		ctx = context.Background()
	}
	sp, ctx := observability.StartSpan(ctx, name, nil)
	sp.SetKind(matterSpanKind(start.Kind))
	for _, l := range start.Links {
		if l == nil {
			continue
		}
		if cause, ok := observability.GetCurrentSpan(l); ok {
			sp.AddLink(observability.SpanLink{TraceID: cause.TraceID, SpanID: cause.SpanID})
		}
	}
	rc, _ := hmreqctx.FromContext(ctx)
	rc.TraceID, rc.SpanID, rc.ParentSpanID = sp.TraceID, sp.SpanID, sp.ParentSpanID
	return hmreqctx.WithRequestContext(ctx, rc), matterSpan{sp: sp}
}

// matterSpanKind maps go-fabric's span role onto the daemon's.
func matterSpanKind(k contract.SpanKind) observability.SpanKind {
	switch k {
	case contract.SpanServer:
		return observability.SpanKindServer
	case contract.SpanClient:
		return observability.SpanKindClient
	default:
		return observability.SpanKindInternal
	}
}

// matterSpan is one go-fabric span carried by a daemon span.
type matterSpan struct{ sp *observability.Span }

// Recording is true while an exporter is installed: without one nobody
// receives the attributes, so go-fabric may skip building them.
func (s matterSpan) Recording() bool { return observability.Exporting() }

func (s matterSpan) SetAttributes(attrs ...slog.Attr) {
	for _, a := range attrs {
		flattenSpanAttr("", a, s.sp.SetAttribute)
	}
}

func (s matterSpan) AddEvent(name string, attrs ...slog.Attr) {
	m := make(map[string]any, len(attrs))
	for _, a := range attrs {
		flattenSpanAttr("", a, func(k string, v any) { m[k] = v })
	}
	s.sp.AddEvent(name, m)
}

// Fail records err's text, which go-fabric has already stripped of
// network addresses, as the span's status message.
func (s matterSpan) Fail(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	s.sp.Fail(msg)
}

func (s matterSpan) End() { s.sp.End() }

// flattenSpanAttr hands each leaf of a to set as a value the exporter
// can encode: a group's members become dotted keys.
func flattenSpanAttr(prefix string, a slog.Attr, set func(string, any)) {
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindGroup:
		for _, m := range v.Group() {
			flattenSpanAttr(key, m, set)
		}
	case slog.KindString:
		set(key, v.String())
	case slog.KindInt64:
		set(key, v.Int64())
	case slog.KindUint64:
		if u := v.Uint64(); u <= math.MaxInt64 {
			set(key, int64(u))
		} else {
			set(key, v.String())
		}
	case slog.KindFloat64:
		set(key, v.Float64())
	case slog.KindBool:
		set(key, v.Bool())
	case slog.KindDuration:
		set(key, v.Duration().String())
	case slog.KindTime:
		set(key, v.Time().Format(time.RFC3339Nano))
	default:
		set(key, v.String())
	}
}
