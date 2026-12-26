// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"testing"

	"thingfabric.dev/go-fabric/contract"

	"github.com/SukramJ/openccu-loom/internal/observability"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// startMatterSpan starts a span through the tracer and returns the daemon
// span behind it.
func startMatterSpan(ctx context.Context, t *testing.T, name string, start contract.SpanStart) (spanCtx context.Context, span contract.Span, daemonSpan *observability.Span) {
	t.Helper()
	ctx, span = matterTracer{}.StartSpan(ctx, name, start)
	sp, ok := observability.GetCurrentSpan(ctx)
	if !ok {
		t.Fatal("the returned context carries no daemon span")
	}
	return ctx, span, sp
}

func TestMatterTracerMapsSpanKinds(t *testing.T) {
	for _, tc := range []struct {
		in   contract.SpanKind
		want observability.SpanKind
	}{
		{contract.SpanInternal, observability.SpanKindInternal},
		{contract.SpanServer, observability.SpanKindServer},
		{contract.SpanClient, observability.SpanKindClient},
	} {
		_, _, sp := startMatterSpan(context.Background(), t, "k", contract.SpanStart{Kind: tc.in})
		if got := sp.Kind(); got != tc.want {
			t.Errorf("contract kind %v: daemon kind %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMatterTracerLinks(t *testing.T) {
	_, _, cause := startMatterSpan(context.Background(), t, "cause", contract.SpanStart{})
	causeCtx := observability.SetCurrentSpan(context.Background(), cause)

	_, _, sp := startMatterSpan(context.Background(), t, "effect", contract.SpanStart{
		Links: []context.Context{causeCtx, nil, context.Background()},
	})
	links := sp.Links()
	if len(links) != 1 {
		t.Fatalf("links: got %d, want exactly the one with a span", len(links))
	}
	if links[0].TraceID != cause.TraceID || links[0].SpanID != cause.SpanID {
		t.Errorf("link %+v does not name the cause span %s/%s", links[0], cause.TraceID, cause.SpanID)
	}
}

func TestMatterSpanFailRecordsStatus(t *testing.T) {
	_, span, sp := startMatterSpan(context.Background(), t, "f", contract.SpanStart{})
	if failed, _ := sp.Status(); failed {
		t.Fatal("a fresh span reports failure")
	}
	span.Fail(errors.New("session closed"))
	if failed, msg := sp.Status(); !failed || msg != "session closed" {
		t.Errorf("Status() = (%v, %q), want (true, %q)", failed, msg, "session closed")
	}
}

func TestMatterSpanFlattensAttributes(t *testing.T) {
	_, span, sp := startMatterSpan(context.Background(), t, "a", contract.SpanStart{})
	span.SetAttributes(
		slog.Group("g", slog.Int("a", 1)),
		slog.Uint64("big", math.MaxUint64),
		slog.Uint64("small", 7),
	)
	attrs := sp.Attributes()
	if got := attrs["g.a"]; got != int64(1) {
		t.Errorf("g.a = %v (%T), want int64 1", got, got)
	}
	if got := attrs["big"]; got != "18446744073709551615" {
		t.Errorf("big = %v (%T), want the decimal string", got, got)
	}
	if got := attrs["small"]; got != int64(7) {
		t.Errorf("small = %v (%T), want int64 7", got, got)
	}
}

func TestMatterTracerStampsRequestContext(t *testing.T) {
	parentCtx := hmreqctx.WithSurface(context.Background(), hmenum.SurfaceMatter)
	ctx, _, sp := startMatterSpan(parentCtx, t, "root", contract.SpanStart{})

	rc, ok := hmreqctx.FromContext(ctx)
	if !ok {
		t.Fatal("the returned context carries no request context")
	}
	if rc.TraceID != sp.TraceID || rc.SpanID != sp.SpanID {
		t.Errorf("request context trace/span = %s/%s, want %s/%s", rc.TraceID, rc.SpanID, sp.TraceID, sp.SpanID)
	}
	if rc.Surface != hmenum.SurfaceMatter {
		t.Errorf("surface = %q, want the pre-stamped %q kept", rc.Surface, hmenum.SurfaceMatter)
	}

	childCtx, _, child := startMatterSpan(ctx, t, "child", contract.SpanStart{})
	if child.TraceID != sp.TraceID || child.ParentSpanID != sp.SpanID {
		t.Errorf("child trace/parent = %s/%s, want %s/%s", child.TraceID, child.ParentSpanID, sp.TraceID, sp.SpanID)
	}
	crc, _ := hmreqctx.FromContext(childCtx)
	if crc.ParentSpanID != sp.SpanID || crc.SpanID != child.SpanID {
		t.Errorf("child request context span/parent = %s/%s, want %s/%s", crc.SpanID, crc.ParentSpanID, child.SpanID, sp.SpanID)
	}
}

func TestMatterSpanRecordingFollowsTheExporter(t *testing.T) {
	prev := observability.SetSpanExporter(nil)
	defer observability.SetSpanExporter(prev)
	_, span, _ := startMatterSpan(context.Background(), t, "r", contract.SpanStart{})
	if span.Recording() {
		t.Error("Recording() true without an installed exporter")
	}
}
